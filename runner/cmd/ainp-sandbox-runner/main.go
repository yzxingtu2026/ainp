package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/buildinfo"
	"github.com/yzxingtu2026/ainp/platform/framework/logging"
	"github.com/yzxingtu2026/ainp/runner/internal/client"
	"github.com/yzxingtu2026/ainp/runner/internal/exec"
	"github.com/yzxingtu2026/ainp/runner/internal/jail"
	"github.com/yzxingtu2026/ainp/runner/internal/provision"
	"github.com/yzxingtu2026/ainp/runner/internal/workdir"
)

func token() (string, error) {
	value := os.Getenv("AINP_SANDBOX_RUNNER_TOKEN")
	if path := os.Getenv("AINP_SANDBOX_RUNNER_TOKEN_FILE"); path != "" {
		info, err := os.Lstat(path)
		if value != "" || err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 256 {
			return "", errors.New("节点凭据文件需为专用私有文件，请只选一种凭据来源")
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return "", errors.New("节点凭据文件读取失败")
		}
		value = strings.TrimSpace(string(raw))
	}
	if len(value) != 46 || !strings.HasPrefix(value, "sr_") || strings.ContainsAny(value, " \t\r\n") {
		return "", errors.New("请配置有效的租户节点凭据")
	}
	return value, nil
}

func run(ctx context.Context) error {
	root := os.Getenv("AINP_SANDBOX_STATE_DIR")
	if root == "" {
		root = "/var/lib/ainp-sandbox"
	}
	hostname, _ := os.Hostname()
	rawLabels := flag.String("labels", "", "逗号分隔的环境标签，最多 32 个，每个最多 64 个字符")
	name := flag.String("name", hostname, "节点名称")
	heartbeat := flag.Duration("heartbeat", 30*time.Second, "心跳间隔")
	retain := flag.Duration("retention", 0, "启动时清理闲置超过此期限的用户目录，零为永久保留")
	limits := exec.Limits{}
	flag.IntVar(&limits.CPUSeconds, "cpu-seconds", 60, "作业 CPU 秒预算")
	flag.IntVar(&limits.PIDs, "pids", 64, "作业进程数预算")
	flag.Int64Var(&limits.MemoryBytes, "memory-bytes", 512<<20, "作业内存预算（字节），仅配置 -cgroup-root 时由 memory.max 硬限制")
	flag.Int64Var(&limits.DiskBytes, "disk-bytes", 1<<30, "每用户磁盘预算")
	backend := flag.String("backend", exec.Backend, "执行后端：jail 真实隔离执行，stub 固定输出不执行")
	cgroupRoot := flag.String("cgroup-root", "", "可选的已委派 cgroup v2 目录，启用精确 pids/内存/CPU 限额")
	version := flag.Bool("version", false, "显示构建身份")
	flag.Parse()
	if *version {
		v := buildinfo.Current()
		fmt.Println(v.Version, v.Commit, v.BuildTime)
		return nil
	}
	if exec.Backend == "docker" {
		return errors.New("Docker 后端尚不可用")
	}
	if *backend != "jail" && *backend != "stub" {
		return errors.New("未知执行后端，可选 jail 或 stub")
	}
	if !filepath.IsAbs(root) || *heartbeat <= 0 || *retain < 0 || limits.CPUSeconds <= 0 || limits.PIDs <= 0 || limits.MemoryBytes <= 0 || limits.DiskBytes <= 0 || *name == "" || len(*name) > 128 || flag.NArg() != 0 || (*cgroupRoot != "" && !filepath.IsAbs(*cgroupRoot)) {
		return errors.New("节点配置无效，请检查名称、路径、心跳和资源预算")
	}
	labels, err := client.ParseLabels(*rawLabels)
	if err != nil {
		return err
	}
	secret, err := token()
	if err != nil {
		return err
	}
	c, err := client.New(os.Getenv("AINP_SANDBOX_API_BASE"), secret)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return errors.New("请为节点服务账户准备私有数据目录")
	}
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 || int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return errors.New("节点数据目录须归当前服务账户且权限为 0700")
	}
	// Lock the directory inode for the entire process, including cleanup and drain.
	lock, err := os.Open(root)
	if err != nil {
		return errors.New("无法打开节点数据目录")
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.New("此数据目录已有节点进程或不支持文件锁")
	}
	rootfs := os.Getenv("AINP_SANDBOX_ROOTFS_DIR")
	if rootfs != "" {
		if !filepath.IsAbs(rootfs) {
			return errors.New("AINP_SANDBOX_ROOTFS_DIR 须为绝对路径")
		}
		resolvedRootfs, rootfsErr := filepath.EvalSymlinks(rootfs)
		resolvedState, stateErr := filepath.EvalSymlinks(root)
		if rootfsErr != nil || stateErr != nil {
			return errors.New("无法解析 rootfs 或节点数据目录")
		}
		rel, err := filepath.Rel(resolvedRootfs, resolvedState)
		if err != nil || rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return errors.New("AINP_SANDBOX_ROOTFS_DIR 不得为节点数据目录或其祖先目录")
		}
	} else {
		var err error
		rootfs, err = provision.Ensure(ctx, filepath.Join(root, "rootfs"), os.Getenv("AINP_SANDBOX_ROOTFS_URL"), os.Getenv("AINP_SANDBOX_ROOTFS_SHA256"))
		if err != nil {
			return err
		}
	}
	var executor exec.Executor = exec.Stub{}
	if *backend == "jail" {
		if err := provision.CheckTools(rootfs); err != nil {
			return err
		}
		if err := jail.Probe(); err != nil {
			return err
		}
		if err := jail.CheckRootfs(rootfs); err != nil {
			return err
		}
		executor = jail.Executor{Rootfs: rootfs, StateDir: root, CgroupRoot: *cgroupRoot}
	}
	dirs := workdir.Store{Root: filepath.Join(root, "workspaces"), Quota: limits.DiskBytes, Retention: *retain}
	if err := dirs.Prune(time.Now()); err != nil {
		return err
	}
	return (client.Node{Client: c, Name: *name, Labels: labels, Dirs: dirs, Limits: limits, Heartbeat: *heartbeat, Executor: executor}).Run(ctx)
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == jail.ChildArg {
		jail.ChildMain()
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		logging.Error(ctx, "节点已停止", err)
		os.Exit(1)
	}
}
