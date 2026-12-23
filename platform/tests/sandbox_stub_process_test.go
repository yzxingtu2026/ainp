package tests

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// Exercise the release installer and binary in a third process alongside the HTTP API
// and ai-worker. The archive contains inert fixture bytes; no tools are invoked.
type sandboxStubProcess struct {
	name, state string
	cmd         *exec.Cmd
	log         bytes.Buffer
	downloads   atomic.Int32
}

func waitSandboxStub(t *testing.T, condition func() bool) {
	t.Helper()
	until := time.Now().Add(15 * time.Second)
	for time.Now().Before(until) {
		if condition() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("stub runner condition timed out")
}

func installSandboxStub(t *testing.T, bin, base, token string) *sandboxStubProcess {
	t.Helper()
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tw := tar.NewWriter(gz)
	for _, name := range []string{"bin/python3", "bin/pip", "bin/node", "bin/npm", "bin/pnpm", "bin/git", "bin/curl", "lib/ainp/ainp_io.py", "lib/ainp/ainp_io.js"} {
		if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0700, Size: 1}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte{0}); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	node := &sandboxStubProcess{name: host, state: filepath.Join(t.TempDir(), "state")}
	oss := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { node.downloads.Add(1); w.Write(archive.Bytes()) }))
	t.Cleanup(oss.Close)
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "AINP_SANDBOX_STATE_DIR=" + node.state,
		"AINP_SANDBOX_BIN_DIR=" + t.TempDir(), "AINP_SANDBOX_API_BASE=" + base, "AINP_SANDBOX_RUNNER_TOKEN=" + token,
		"AINP_SANDBOX_ROOTFS_URL=" + oss.URL + "/fixture.tar.gz", fmt.Sprintf("AINP_SANDBOX_ROOTFS_SHA256=%x", sha256.Sum256(archive.Bytes()))}
	script := filepath.Join(bin, "install-sandbox-runner.sh")
	install := exec.Command("sh", script)
	install.Env = env
	if err = install.Run(); err != nil {
		t.Fatal(err)
	}
	node.cmd = exec.Command("sh", script, "--start", "-backend", "stub")
	node.cmd.Env = env
	node.cmd.Stdout = &node.log
	node.cmd.Stderr = &node.log
	if err = node.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if node.cmd.ProcessState == nil {
			node.cmd.Process.Kill()
			node.cmd.Wait()
		}
	})
	return node
}

func (n *sandboxStubProcess) verify(t *testing.T, dir, secret string) {
	t.Helper()
	if err := n.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	timer := time.AfterFunc(5*time.Second, func() { n.cmd.Process.Kill() })
	defer timer.Stop()
	if err := n.cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	if n.downloads.Load() != 1 || strings.Contains(n.log.String(), secret) {
		t.Fatal("unexpected downloads or leaked job env")
	}
	owner := filepath.Join(n.state, "workspaces", "tenant-a", "user-a")
	for _, path := range []string{dir, "skills"} {
		info, err := os.Stat(filepath.Join(owner, path))
		if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
			t.Fatal("missing private owner directory")
		}
	}
	err := filepath.WalkDir(n.state, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		raw, err := os.ReadFile(path)
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatal("job env persisted on node")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
