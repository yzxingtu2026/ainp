//go:build linux && (amd64 || arm64)

package jail

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/yzxingtu2026/ainp/runner/internal/exec"
)

// ChildMain is the re-exec entry point. It never returns on success: the final
// execve replaces this process with the tenant shell command.
func ChildMain() {
	if err := childRun(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(125)
	}
	os.Exit(125)
}

func childRun() error {
	pipe := os.NewFile(3, "spec")
	spec, err := readSpec(pipe)
	if err != nil {
		return err
	}
	if err := buildJail(spec); err != nil {
		return err
	}
	if err := applyLimits(spec.Limits); err != nil {
		return errors.New("jail 资源限额设置失败")
	}
	if err := applySeccomp(); err != nil {
		return errors.New("jail seccomp 过滤器安装失败")
	}
	// Wait for the node's go byte: cgroup placement happens before this point.
	var goByte [1]byte
	if _, err := io.ReadFull(pipe, goByte[:]); err != nil {
		return errors.New("jail 未获得执行许可")
	}
	if err := watchNode(); err != nil {
		return err
	}
	null, err := os.OpenFile("/dev/null", os.O_RDONLY, 0)
	if err != nil {
		return errors.New("jail 无法打开标准输入")
	}
	if err := syscall.Dup3(int(null.Fd()), 0, 0); err != nil {
		return errors.New("jail 标准输入重定向失败")
	}
	null.Close()
	env := []string{"PATH=/usr/bin:/bin", "HOME=/work", "TMPDIR=/tmp", "LANG=C.UTF-8"}
	// Keep a single search path per interpreter even when the job specifies
	// extra module directories. The read-only helper directory comes first.
	for _, key := range []string{"PYTHONPATH", "NODE_PATH"} {
		path := "/usr/lib/ainp"
		if extra := spec.Env[key]; extra != "" {
			path += ":" + extra
		}
		env = append(env, key+"="+path)
	}
	for key, value := range spec.Env {
		if key == "PYTHONPATH" || key == "NODE_PATH" {
			continue
		}
		env = append(env, key+"="+value)
	}
	sort.Strings(env)
	// execve injects the tenant environment exactly; nothing is shell-interpolated.
	err = syscall.Exec("/bin/sh", []string{"sh", "-c", spec.Command}, env)
	// The pipe must stay open for the monitor until execve replaces this process.
	runtime.KeepAlive(pipe)
	return err
}

func readSpec(pipe *os.File) (jobSpec, error) {
	var header [8]byte
	if _, err := io.ReadFull(pipe, header[:]); err != nil {
		return jobSpec{}, errors.New("jail 作业参数读取失败")
	}
	size := binary.BigEndian.Uint64(header[:])
	if size == 0 || size > 1<<20 {
		return jobSpec{}, errors.New("jail 作业参数大小无效")
	}
	payload := make([]byte, size)
	if _, err := io.ReadFull(pipe, payload); err != nil {
		return jobSpec{}, errors.New("jail 作业参数读取失败")
	}
	var spec jobSpec
	if err := json.Unmarshal(payload, &spec); err != nil {
		return jobSpec{}, errors.New("jail 作业参数格式无效")
	}
	if spec.Command == "" || !filepath.IsAbs(spec.Workdir) || !filepath.IsAbs(spec.Rootfs) || !filepath.IsAbs(spec.Staging) {
		return jobSpec{}, errors.New("jail 作业参数不完整")
	}
	return spec, nil
}

func mount(source, target, fstype string, flags uintptr, data string) error {
	return syscall.Mount(source, target, fstype, flags, data)
}

func bind(source, target string, readonly bool) error {
	if err := mount(source, target, "", syscall.MS_BIND|syscall.MS_REC, ""); err != nil {
		return err
	}
	if readonly {
		return mount("", target, "", syscall.MS_BIND|syscall.MS_REC|syscall.MS_REMOUNT|syscall.MS_RDONLY, "")
	}
	return mount("", target, "", syscall.MS_BIND|syscall.MS_REC|syscall.MS_REMOUNT|syscall.MS_NOSUID|syscall.MS_NODEV, "")
}

func buildJail(spec jobSpec) error {
	if err := mount("", "/", "", syscall.MS_REC|syscall.MS_PRIVATE, ""); err != nil {
		return errors.New("jail 挂载私有化失败")
	}
	root := spec.Staging
	if err := mount("tmpfs", root, "tmpfs", syscall.MS_NOSUID, "mode=0755,size=4m"); err != nil {
		return errors.New("jail 根文件系统挂载失败")
	}
	for _, dir := range []string{"usr", "work", "tmp", "dev", "proc"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0755); err != nil {
			return errors.New("jail 目录创建失败")
		}
	}
	// The immutable toolchain is the only system tree; merged-usr links keep
	// absolute interpreter and shebang paths working inside the jail.
	if err := bind(spec.Rootfs, filepath.Join(root, "usr"), true); err != nil {
		return errors.New("jail 工具链挂载失败")
	}
	for _, link := range [][2]string{{"bin", "usr/bin"}, {"sbin", "usr/sbin"}, {"lib", "usr/lib"}, {"lib64", "usr/lib64"}} {
		if err := os.Symlink(link[1], filepath.Join(root, link[0])); err != nil {
			return errors.New("jail 目录链接创建失败")
		}
	}
	// CA bundle / resolver config live in the rootfs etc tree when present.
	if _, err := os.Stat(filepath.Join(spec.Rootfs, "etc")); err == nil {
		if err := os.MkdirAll(filepath.Join(root, "etc"), 0755); err != nil {
			return errors.New("jail 目录创建失败")
		}
		if err := bind(filepath.Join(spec.Rootfs, "etc"), filepath.Join(root, "etc"), true); err != nil {
			return errors.New("jail 配置挂载失败")
		}
	}
	if err := bind(spec.Workdir, filepath.Join(root, "work"), false); err != nil {
		return errors.New("jail 工作目录挂载失败")
	}
	tmpSize := spec.Limits.DiskBytes
	if tmpSize <= 0 {
		tmpSize = 64 << 20
	}
	if err := mount("tmpfs", filepath.Join(root, "tmp"), "tmpfs", syscall.MS_NOSUID|syscall.MS_NODEV, fmt.Sprintf("mode=1777,size=%d", tmpSize)); err != nil {
		return errors.New("jail 临时目录挂载失败")
	}
	if err := mount("tmpfs", filepath.Join(root, "dev"), "tmpfs", syscall.MS_NOSUID|syscall.MS_NOEXEC, "mode=0755,size=1m"); err != nil {
		return errors.New("jail 设备目录挂载失败")
	}
	if err := os.Mkdir(filepath.Join(root, "dev", "shm"), 0755); err != nil {
		return errors.New("jail 共享内存目录创建失败")
	}
	for _, device := range []string{"null", "zero", "full", "random", "urandom", "tty"} {
		target := filepath.Join(root, "dev", device)
		file, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY, 0600)
		if err != nil {
			return errors.New("jail 设备节点创建失败")
		}
		file.Close()
		if err := mount("/dev/"+device, target, "", syscall.MS_BIND, ""); err != nil {
			return errors.New("jail 设备节点挂载失败")
		}
	}
	if err := mount("tmpfs", filepath.Join(root, "dev", "shm"), "tmpfs", syscall.MS_NOSUID|syscall.MS_NODEV, "mode=1777,size=64m"); err != nil {
		return errors.New("jail 共享内存挂载失败")
	}
	if err := mount("proc", filepath.Join(root, "proc"), "proc", syscall.MS_NOSUID|syscall.MS_NODEV|syscall.MS_NOEXEC, ""); err != nil {
		return errors.New("jail 进程视图挂载失败")
	}
	if err := syscall.Chdir(root); err != nil {
		return errors.New("jail 根目录切换失败")
	}
	if err := syscall.PivotRoot(".", "."); err != nil {
		return errors.New("jail 根切换失败")
	}
	if err := syscall.Unmount(".", syscall.MNT_DETACH); err != nil {
		return errors.New("jail 宿主文件系统分离失败")
	}
	if err := syscall.Chdir("/work"); err != nil {
		return errors.New("jail 工作目录切换失败")
	}
	return nil
}

func applyLimits(limits exec.Limits) error {
	set := func(resource int, value uint64) error {
		if value == 0 {
			return nil
		}
		return syscall.Setrlimit(resource, &syscall.Rlimit{Cur: value, Max: value})
	}
	if err := set(syscall.RLIMIT_CPU, uint64(limits.CPUSeconds)); err != nil {
		return err
	}
	// V8 reserves virtual ranges much larger than its resident memory.
	// Enforce MemoryBytes only through the delegated cgroup's memory.max.
	if err := set(syscall.RLIMIT_FSIZE, uint64(limits.DiskBytes)); err != nil {
		return err
	}
	// RLIMIT_NPROC counts host-wide processes of the service UID; keep headroom
	// for the node itself. Exact per-job pids control uses the delegated cgroup.
	if limits.PIDs > 0 {
		if err := set(unix.RLIMIT_NPROC, uint64(limits.PIDs)+64); err != nil {
			return err
		}
	}
	return syscall.Setrlimit(syscall.RLIMIT_CORE, &syscall.Rlimit{Cur: 0, Max: 0})
}

// watchNode forks a raw monitor that kills the jail init when the node process
// dies (the spec pipe reaches EOF). Only raw syscalls run in the forked child.
func watchNode() error {
	// clone(SIGCHLD) is the portable fork: arm64 has no legacy fork syscall.
	pid, _, errno := syscall.RawSyscall6(unix.SYS_CLONE, uintptr(syscall.SIGCHLD), 0, 0, 0, 0, 0)
	if errno != 0 {
		return errors.New("jail 监护进程创建失败")
	}
	if pid == 0 {
		var buf [1]byte
		for {
			n, _, err := syscall.RawSyscall6(syscall.SYS_READ, 3, uintptr(unsafe.Pointer(&buf[0])), 1, 0, 0, 0)
			if n != 1 || err != 0 {
				break
			}
		}
		syscall.RawSyscall(syscall.SYS_KILL, 1, uintptr(syscall.SIGKILL), 0)
		syscall.RawSyscall(syscall.SYS_EXIT_GROUP, 0, 0, 0)
	}
	return nil
}
