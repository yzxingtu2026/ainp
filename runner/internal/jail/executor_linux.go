//go:build linux && (amd64 || arm64)

package jail

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	osexec "os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/yzxingtu2026/ainp/runner/internal/exec"
)

// jobSpec travels over an anonymous pipe only: command and tenant env never
// appear in argv, the child's initial environment, disk files or logs.
type jobSpec struct {
	Command string
	Env     map[string]string
	Workdir string
	Rootfs  string
	Staging string
	Limits  exec.Limits
}

func CheckRootfs(rootfs string) error {
	info, err := os.Lstat(filepath.Join(rootfs, "bin", "sh"))
	if err != nil || !info.Mode().IsRegular() || info.Mode()&0100 == 0 {
		return errors.New("工具链缺少可执行的 bin/sh，请在 rootfs 包中提供 shell 后重启；无特权环境可显式使用 -backend stub")
	}
	return nil
}

// Probe verifies that unprivileged user namespaces are usable before serving.
func Probe() error {
	cmd := osexec.Command("/bin/true")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:                 syscall.CLONE_NEWUSER,
		UidMappings:                []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Geteuid(), Size: 1}},
		GidMappings:                []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getegid(), Size: 1}},
		GidMappingsEnableSetgroups: false,
	}
	if err := cmd.Run(); err != nil {
		return errors.New("当前内核或安全策略不允许非特权用户命名空间，jail 后端不可用；请调整主机策略或显式使用 -backend stub")
	}
	return nil
}

func (e Executor) Run(ctx context.Context, req exec.Request, stdout, stderr io.Writer) (int, error) {
	if req.Workdir == "" || !filepath.IsAbs(req.Workdir) {
		return 1, errors.New("jail 需要已解析的绝对工作目录")
	}
	if err := CheckRootfs(e.Rootfs); err != nil {
		return 1, err
	}
	staging, err := os.MkdirTemp(e.StateDir, ".jail-")
	if err != nil {
		return 1, errors.New("无法创建隔离临时目录")
	}
	defer os.RemoveAll(staging)
	specR, specW, err := os.Pipe()
	if err != nil {
		return 1, errors.New("无法创建隔离通信管道")
	}
	cmd := osexec.Command("/proc/self/exe", ChildArg)
	// The initial child environment carries no tenant values and no node token.
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.ExtraFiles = []*os.File{specR}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:                 syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS | syscall.CLONE_NEWPID | syscall.CLONE_NEWIPC | syscall.CLONE_NEWUTS,
		UidMappings:                []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Geteuid(), Size: 1}},
		GidMappings:                []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getegid(), Size: 1}},
		GidMappingsEnableSetgroups: false,
		Setpgid:                    true,
	}
	if err := cmd.Start(); err != nil {
		specR.Close()
		specW.Close()
		return 1, errors.New("无法创建隔离进程，请确认内核允许非特权用户命名空间")
	}
	specR.Close()
	defer specW.Close()
	abort := func(cause error) (int, error) {
		cmd.Process.Kill()
		cmd.Wait()
		return 1, cause
	}
	// If the child died before release, reap its actual status. Closing the
	// pipe also unblocks a live child still waiting for the spec or go byte.
	earlyExit := func() (int, error) {
		specW.Close()
		return failedExitCode(cmd.Wait()), nil
	}
	payload, err := json.Marshal(jobSpec{Command: req.Command, Env: req.Env, Workdir: req.Workdir, Rootfs: e.Rootfs, Staging: staging, Limits: req.Limits})
	if err != nil {
		return abort(errors.New("无法序列化隔离作业参数"))
	}
	var header [8]byte
	binary.BigEndian.PutUint64(header[:], uint64(len(payload)))
	if _, err := specW.Write(append(header[:], payload...)); err != nil {
		return earlyExit()
	}
	var cgroup string
	if e.CgroupRoot != "" {
		cgroup, err = attachCgroup(e.CgroupRoot, cmd.Process.Pid, req.Limits)
		if errors.Is(err, syscall.ESRCH) {
			return earlyExit()
		}
		if err != nil {
			return abort(err)
		}
		defer removeCgroup(cgroup)
	}
	// The go byte releases the child into execve only after cgroup placement.
	if _, err := specW.Write([]byte{1}); err != nil {
		return earlyExit()
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var waitErr error
	select {
	case waitErr = <-done:
	case <-ctx.Done():
		// Killing the pid-namespace init reaps every process in the jail.
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		cmd.Process.Kill()
		<-done
		return 137, nil
	}
	if waitErr == nil {
		return 0, nil
	}
	return failedExitCode(waitErr), nil
}

// Wait can also fail without an ExitError (for example, copying output).
// Never report success or stop the node for a failed child. The client
// independently tracks protocol errors from its output writers.
func failedExitCode(waitErr error) int {
	var exit *osexec.ExitError
	if errors.As(waitErr, &exit) {
		if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return 128 + int(status.Signal())
		}
		if code := exit.ExitCode(); code > 0 {
			return code
		}
	}
	return 1
}

func removeCgroup(dir string) {
	for range 20 {
		if os.Remove(dir) == nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}
