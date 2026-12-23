//go:build linux && (amd64 || arm64)

package jail

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/yzxingtu2026/ainp/runner/internal/exec"
)

// attachCgroup places the jail init into a fresh cgroup under an administrator
// delegated cgroup v2 subtree, giving exact per-job pids/memory/cpu enforcement.
func attachCgroup(root string, pid int, limits exec.Limits) (string, error) {
	controllers, err := os.ReadFile(filepath.Join(root, "cgroup.controllers"))
	if err != nil {
		return "", errors.New("无法读取委派 cgroup 控制器，请检查 -cgroup-root 配置")
	}
	available := make(map[string]bool)
	for _, name := range strings.Fields(string(controllers)) {
		available[name] = true
	}
	for _, need := range []string{"pids", "memory", "cpu"} {
		if !available[need] {
			return "", errors.New("委派 cgroup 缺少 pids/memory/cpu 控制器，请在父级 cgroup.subtree_control 启用")
		}
	}
	// Idempotent for the delegatee who owns the subtree_control file.
	if err := os.WriteFile(filepath.Join(root, "cgroup.subtree_control"), []byte("+pids +memory +cpu"), 0200); err != nil {
		return "", errors.New("无法在委派 cgroup 启用子级控制器，请检查目录属主与 no-internal-process 约束")
	}
	dir, err := os.MkdirTemp(root, "job-")
	if err != nil {
		return "", errors.New("无法创建作业 cgroup，请检查委派目录写权限")
	}
	write := func(name, value string) error {
		return os.WriteFile(filepath.Join(dir, name), []byte(value), 0200)
	}
	if err := write("pids.max", fmt.Sprint(limits.PIDs)); err != nil {
		os.Remove(dir)
		return "", errors.New("作业 cgroup pids 限额写入失败")
	}
	if err := write("memory.max", fmt.Sprint(limits.MemoryBytes)); err != nil {
		os.Remove(dir)
		return "", errors.New("作业 cgroup 内存限额写入失败")
	}
	// One-core rate cap; the total CPU-seconds budget is enforced by RLIMIT_CPU.
	if err := write("cpu.max", "100000 100000"); err != nil {
		os.Remove(dir)
		return "", errors.New("作业 cgroup CPU 限额写入失败")
	}
	if err := write("memory.swap.max", "0"); err != nil && !os.IsNotExist(err) {
		os.Remove(dir)
		return "", errors.New("作业 cgroup 交换限额写入失败")
	}
	if err := write("cgroup.procs", fmt.Sprint(pid)); err != nil {
		os.Remove(dir)
		if errors.Is(err, syscall.ESRCH) {
			// The child died during placement. Let the caller reap its status.
			return "", syscall.ESRCH
		}
		return "", errors.New("作业进程移入 cgroup 失败")
	}
	return dir, nil
}
