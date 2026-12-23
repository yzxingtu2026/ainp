package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	osexec "os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	p "github.com/yzxingtu2026/ainp/platform/framework/sandboxrunner"
	"github.com/yzxingtu2026/ainp/runner/internal/client"
	"github.com/yzxingtu2026/ainp/runner/internal/exec"
	"github.com/yzxingtu2026/ainp/runner/internal/jail"
	"github.com/yzxingtu2026/ainp/runner/internal/workdir"
)

// The executor re-execs /proc/self/exe; under go test that is the test binary.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == jail.ChildArg {
		jail.ChildMain()
		return
	}
	os.Exit(m.Run())
}

func requireJail(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		t.Skip("jail 集成测试需要 Linux amd64/arm64")
	}
	if err := jail.Probe(); err != nil {
		t.Skip("无特权用户命名空间不可用，跳过 jail 集成验收：" + err.Error())
	}
}

func copyJailFile(t *testing.T, src, dst string, mode os.FileMode) {
	t.Helper()
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Skipf("宿主夹具文件不可读：%s: %v", src, err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, raw, mode); err != nil {
		t.Fatal(err)
	}
}

// copyJailTool stages a host binary plus its shared libraries into the fixture
// rootfs, preserving absolute library paths under the merged-usr layout.
func copyJailTool(t *testing.T, rootfs, name string) {
	t.Helper()
	path, err := osexec.LookPath(name)
	if err != nil {
		t.Skipf("宿主缺少夹具工具 %s", name)
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	copyJailFile(t, resolved, filepath.Join(rootfs, "bin", name), 0755)
	out, err := osexec.Command("ldd", resolved).Output()
	if err != nil {
		t.Skipf("ldd 不可用，无法构造 %s 夹具", name)
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		var lib string
		if len(fields) >= 3 && fields[1] == "=>" && strings.HasPrefix(fields[2], "/") {
			lib = fields[2]
		} else if len(fields) >= 1 && strings.HasPrefix(fields[0], "/") {
			lib = fields[0]
		}
		if lib != "" {
			copyJailFile(t, lib, filepath.Join(rootfs, lib), 0755)
		}
	}
}

func jailFixture(t *testing.T) (jail.Executor, string) {
	t.Helper()
	base := t.TempDir()
	rootfs := filepath.Join(base, "rootfs")
	state := filepath.Join(base, "state")
	if err := os.MkdirAll(filepath.Join(rootfs, "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(state, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"sh", "dd", "mount", "sleep", "ls", "cat", "wc"} {
		copyJailTool(t, rootfs, name)
	}
	return jail.Executor{Rootfs: rootfs, StateDir: state}, state
}

func jailLimits() exec.Limits {
	return exec.Limits{CPUSeconds: 10, MemoryBytes: 512 << 20, PIDs: 32, DiskBytes: 64 << 20}
}

func runJail(t *testing.T, e jail.Executor, req exec.Request) (int, string, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), req.Timeout)
	defer cancel()
	var stdout, stderr bytes.Buffer
	code, err := e.Run(ctx, req, &stdout, &stderr)
	if err != nil {
		t.Fatalf("jail 执行失败：%v（stderr=%q）", err, stderr.String())
	}
	return code, stdout.String(), stderr.String()
}

func TestJailProvidedRootfs(t *testing.T) {
	root := os.Getenv("AINP_TEST_ROOTFS")
	if root == "" {
		t.Skip("set AINP_TEST_ROOTFS to a provisioned rootfs to validate toolchain and CA in jail")
	}
	requireJail(t)
	e := jail.Executor{Rootfs: root, StateDir: t.TempDir()}
	req := exec.Request{
		Command: `export AINP_INPUT_JSON='{"n":12}' && python3 -c "from ainp_io import arguments, emit; assert arguments['n']==12; emit('py-ok')" && node -e "const {arguments: args, emit} = require('ainp_io'); if(args.n!==12) process.exit(1); emit('node-ok')" && npm --version && pnpm --version && git --version && curl -4 -s -o /dev/null -w "%{http_code}" https://mirrors.aliyun.com/ubuntu/dists/noble/Release`,
		Workdir: t.TempDir(),
		Timeout: 60 * time.Second,
		Limits:  jailLimits(),
	}
	code, stdout, stderr := runJail(t, e, req)
	if code != 0 || !strings.Contains(stdout, "py-ok") || !strings.Contains(stdout, "node-ok") || !strings.Contains(stdout, "git version") || !strings.Contains(stdout, "200") {
		t.Fatalf("provided rootfs toolchain/CA failed code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestBuiltRootfsInJail(t *testing.T) {
	if os.Getenv("AINP_TEST_BUILD_ROOTFS") != "1" {
		t.Skip("set AINP_TEST_BUILD_ROOTFS=1 to build rootfs from mirrors and verify it in jail")
	}
	requireJail(t)
	root := filepath.Join(t.TempDir(), "rootfs")
	cmd := osexec.Command("sh", "../../scripts/deployment/build-sandbox-rootfs.sh", root)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("rootfs builder failed: %v: %s", err, output)
	}
	if err := jail.CheckRootfs(root); err != nil {
		t.Fatalf("built rootfs rejected: %v", err)
	}
	t.Setenv("AINP_TEST_ROOTFS", root)
	TestJailProvidedRootfs(t)
}

func TestJailExecIsolationEnv(t *testing.T) {
	requireJail(t)
	e, state := jailFixture(t)
	workdir := t.TempDir()
	secret := "s3cret-jail-value"
	req := exec.Request{
		Command: `pwd; echo "$AINP_JAIL_SECRET"; echo err >&2; echo kept > /work/keep.txt; cat /etc/passwd 2>/dev/null || echo NOHOST; ls /; cat /proc/1/comm; exit 3`,
		Env:     map[string]string{"AINP_JAIL_SECRET": secret},
		Workdir: workdir,
		Timeout: 20 * time.Second,
		Limits:  jailLimits(),
	}
	code, stdout, stderr := runJail(t, e, req)
	if code != 3 || !strings.Contains(stdout, "/work\n") || !strings.Contains(stdout, secret) || !strings.Contains(stdout, "NOHOST") || !strings.Contains(stderr, "err") {
		t.Fatalf("unexpected result code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if !strings.Contains(stdout, "sh\n") || strings.Contains(stdout, "root:") {
		t.Fatalf("pid namespace or host filesystem leaked: %q", stdout)
	}
	// /etc may exist as a curated rootfs tree (CA bundle); host passwd must never leak (NOHOST above).
	for _, entry := range []string{"home", "var", "root"} {
		if strings.Contains(stdout, entry+"\n") {
			t.Fatalf("host directory visible in jail root: %q", stdout)
		}
	}
	if raw, err := os.ReadFile(filepath.Join(workdir, "keep.txt")); err != nil || string(raw) != "kept\n" {
		t.Fatalf("workdir write did not persist: %v", err)
	}
	err := filepath.WalkDir(state, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatalf("tenant env persisted on node disk: %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestJailTimeoutKill(t *testing.T) {
	requireJail(t)
	e, _ := jailFixture(t)
	start := time.Now()
	req := exec.Request{Command: "while :; do :; done", Workdir: t.TempDir(), Timeout: 300 * time.Millisecond, Limits: jailLimits()}
	code, _, _ := runJail(t, e, req)
	if code != 137 || time.Since(start) > 5*time.Second {
		t.Fatalf("timeout did not kill the jail: code=%d elapsed=%s", code, time.Since(start))
	}
}

func TestJailCPULimit(t *testing.T) {
	requireJail(t)
	e, _ := jailFixture(t)
	limits := jailLimits()
	limits.CPUSeconds = 1
	req := exec.Request{Command: "while :; do :; done", Workdir: t.TempDir(), Timeout: 15 * time.Second, Limits: limits}
	start := time.Now()
	code, _, _ := runJail(t, e, req)
	if (code != 128+24 && code != 137) || time.Since(start) > 10*time.Second {
		t.Fatalf("cpu budget not enforced: code=%d elapsed=%s", code, time.Since(start))
	}
}

func TestJailDiskLimit(t *testing.T) {
	requireJail(t)
	e, _ := jailFixture(t)
	limits := jailLimits()
	limits.DiskBytes = 1 << 20
	req := exec.Request{Command: "dd if=/dev/zero of=/work/big bs=65536 count=64", Workdir: t.TempDir(), Timeout: 15 * time.Second, Limits: limits}
	code, _, _ := runJail(t, e, req)
	if code == 0 {
		t.Fatal("file size budget not enforced")
	}
}

func TestJailMemoryLimit(t *testing.T) {
	requireJail(t)
	e, _ := jailFixture(t)
	// A hard limit now requires a delegated memory controller. Touch the
	// allocated pages so a virtual reservation alone cannot satisfy the test.
	e.CgroupRoot = os.Getenv("AINP_TEST_SANDBOX_CGROUP_ROOT")
	if e.CgroupRoot == "" {
		t.Skip("requires delegated cgroup v2 memory controller")
	}
	req := exec.Request{Command: "exec dd if=/dev/zero of=/dev/null bs=1G count=1", Workdir: t.TempDir(), Timeout: 15 * time.Second, Limits: jailLimits()}
	ctx, cancel := context.WithTimeout(t.Context(), req.Timeout)
	defer cancel()
	code, err := e.Run(ctx, req, io.Discard, io.Discard)
	if err != nil || code != 137 || ctx.Err() != nil {
		t.Fatalf("expected cgroup OOM kill, code=%d err=%v ctx=%v", code, err, ctx.Err())
	}
}

func TestJailInheritedAddressSpace(t *testing.T) {
	requireJail(t)
	e, _ := jailFixture(t)
	host, err := os.ReadFile("/proc/self/limits")
	if err != nil {
		t.Fatal(err)
	}
	code, limits, stderr := runJail(t, e, exec.Request{
		Command: "cat /proc/self/limits", Workdir: t.TempDir(), Timeout: 15 * time.Second, Limits: jailLimits(),
	})
	if code != 0 {
		t.Fatalf("cannot read child limits: code=%d stderr=%q", code, stderr)
	}
	for _, line := range strings.Split(string(host), "\n") {
		if strings.HasPrefix(line, "Max address space") {
			if !strings.Contains(limits, line) {
				t.Fatalf("jail changed inherited %q: %s", line, limits)
			}
			return
		}
	}
	t.Fatal("missing host address space limit")
}

func TestJailDefaultScriptLimits(t *testing.T) {
	requireJail(t)
	root := os.Getenv("AINP_TEST_ROOTFS")
	if root == "" {
		t.Skip("requires AINP_TEST_ROOTFS with node and python3")
	}
	e := jail.Executor{Rootfs: root, StateDir: t.TempDir()}
	for _, command := range []string{
		`AINP_INPUT_JSON='{"n":12}' exec node -e 'console.log(JSON.parse(process.env.AINP_INPUT_JSON).n)'`,
		`AINP_INPUT_JSON='{"n":12}' exec python3 -c 'import json, os; print(json.loads(os.environ["AINP_INPUT_JSON"])["n"])'`,
	} {
		code, stdout, stderr := runJail(t, e, exec.Request{
			Command: command, Workdir: t.TempDir(), Timeout: 20 * time.Second,
			Limits: exec.Limits{CPUSeconds: 60, MemoryBytes: 512 << 20, PIDs: 64, DiskBytes: 1 << 30},
		})
		if code != 0 || stdout != "12\n" {
			t.Fatalf("script failed: code=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
	}
}

type failedOutput struct{}

func (failedOutput) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestJailWaitCopyError(t *testing.T) {
	requireJail(t)
	e, _ := jailFixture(t)
	req := exec.Request{Command: "echo data", Workdir: t.TempDir(), Limits: jailLimits()}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	code, err := e.Run(ctx, req, failedOutput{}, io.Discard)
	if code != 1 || err != nil {
		t.Fatalf("output copy failure must fail only the job: code=%d err=%v", code, err)
	}
}

func TestJailCrashThenNextJob(t *testing.T) {
	requireJail(t)
	e, _ := jailFixture(t)
	// Run the signal target as a child of the shell, not namespace PID 1
	// (which ignores externally delivered signals with default disposition).
	checkNodeRecovery(t, e, `echo before; echo crash >&2; sh -c 'kill -TRAP $$'; exit $?`, "echo after")
}

func TestJailSeccompMountDenied(t *testing.T) {
	requireJail(t)
	e, _ := jailFixture(t)
	req := exec.Request{Command: "mkdir -p /tmp/m && mount -t tmpfs none /tmp/m", Workdir: t.TempDir(), Timeout: 15 * time.Second, Limits: jailLimits()}
	code, _, stderr := runJail(t, e, req)
	if code == 0 {
		t.Fatalf("mount syscall was not denied: %q", stderr)
	}
}

// TestJailCgroupMemory requires an administrator-delegated cgroup v2 subtree
// (pids/memory/cpu enabled in the parent's cgroup.subtree_control).
func TestJailCgroupMemory(t *testing.T) {
	requireJail(t)
	root := os.Getenv("AINP_TEST_SANDBOX_CGROUP_ROOT")
	if root == "" {
		t.Skip("未提供 AINP_TEST_SANDBOX_CGROUP_ROOT，跳过委派 cgroup 验收")
	}
	e, _ := jailFixture(t)
	e.CgroupRoot = root
	limits := jailLimits()
	limits.MemoryBytes = 64 << 20
	limits.DiskBytes = 1 << 30
	req := exec.Request{Command: "dd if=/dev/zero of=/tmp/fill bs=1M count=512", Workdir: t.TempDir(), Timeout: 30 * time.Second, Limits: limits}
	code, _, _ := runJail(t, e, req)
	if code != 137 {
		t.Fatalf("cgroup memory limit did not OOM-kill the job: code=%d", code)
	}
}

// TestJailCgroupPids proves exact per-job pids enforcement: 20 concurrent
// children are forked against a tight budget, so fewer marker files appear.
// Counting happens host-side because dash aborts the script when forks fail.
func TestJailCgroupPids(t *testing.T) {
	requireJail(t)
	root := os.Getenv("AINP_TEST_SANDBOX_CGROUP_ROOT")
	if root == "" {
		t.Skip("未提供 AINP_TEST_SANDBOX_CGROUP_ROOT，跳过委派 cgroup 验收")
	}
	e, _ := jailFixture(t)
	e.CgroupRoot = root
	limits := jailLimits()
	limits.PIDs = 16
	workdir := t.TempDir()
	req := exec.Request{
		Command: `for i in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20; do (echo x > /work/f$i; sleep 2) & done; wait`,
		Workdir: workdir, Timeout: 20 * time.Second, Limits: limits,
	}
	ctx, cancel := context.WithTimeout(context.Background(), req.Timeout)
	defer cancel()
	var stdout, stderr bytes.Buffer
	_, _ = e.Run(ctx, req, &stdout, &stderr)
	entries, err := os.ReadDir(workdir)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "f") {
			count++
		}
	}
	if count >= 20 {
		t.Fatalf("pids budget not enforced: %d marker files, stderr=%q", count, stderr.String())
	}
}

func TestJailNodeChain(t *testing.T) {
	requireJail(t)
	e, _ := jailFixture(t)
	var polls, terminals atomic.Int32
	terminal := make(chan struct{})
	var output strings.Builder
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ok := func(v any) { json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": v}) }
		switch r.URL.Path {
		case p.DeclarePath, p.HeartbeatPath:
			ok(p.Acknowledgement{ProtocolVersion: p.ProtocolVersion, RunnerID: "node"})
		case p.PollPath:
			if polls.Add(1) == 1 {
				ok(p.PollResult{JobIDs: []string{"job"}})
			} else {
				ok(p.PollResult{})
			}
		case p.ClaimPath:
			ok(p.ClaimedJob{JobID: "job", LeaseID: "lease", TenantID: "tenant", UserID: "user",
				Command: "echo chain-output", Env: map[string]string{"K": "v"},
				Deadline: time.Now().Add(time.Minute), LeaseExpiresAt: time.Now().Add(time.Minute)})
		case p.StreamPath:
			var frame p.Chunk
			if err := json.NewDecoder(r.Body).Decode(&frame); err != nil {
				t.Error(err)
			}
			output.WriteString(frame.Data)
			ok(p.StreamAck{Sequence: frame.Sequence})
		case p.TerminalPath:
			var frame p.Terminal
			if err := json.NewDecoder(r.Body).Decode(&frame); err != nil || frame.ExitCode != 0 {
				t.Errorf("invalid terminal: %v %+v", err, frame)
			}
			ok(p.StreamAck{Sequence: frame.Sequence})
			if terminals.Add(1) == 1 {
				close(terminal)
			}
		default:
			t.Error("unexpected path " + r.URL.Path)
		}
	}))
	defer srv.Close()
	c, err := client.New(srv.URL, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	n := client.Node{Client: c, Name: "jail-chain", Heartbeat: 10 * time.Millisecond,
		Dirs: workdir.Store{Root: filepath.Join(t.TempDir(), "work")}, Limits: jailLimits(), Executor: e}
	done := make(chan error, 1)
	go func() { done <- n.Run(ctx) }()
	select {
	case <-terminal:
	case <-time.After(30 * time.Second):
		t.Fatal("jail chain produced no terminal")
	}
	cancel()
	if err := <-done; err != nil && err != context.Canceled {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "chain-output") {
		t.Fatalf("stream missing command output: %q", output.String())
	}
}
