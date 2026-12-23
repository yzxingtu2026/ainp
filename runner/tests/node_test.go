package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	p "github.com/yzxingtu2026/ainp/platform/framework/sandboxrunner"
	"github.com/yzxingtu2026/ainp/runner/internal/client"
	"github.com/yzxingtu2026/ainp/runner/internal/exec"
	"github.com/yzxingtu2026/ainp/runner/internal/workdir"
)

func TestOwnerAndStub(t *testing.T) {
	store := workdir.Store{Root: filepath.Join(t.TempDir(), "spaces"), Quota: 1 << 20}
	n := client.Node{Dirs: store}
	job := p.ClaimedJob{TenantID: "tenant-a", UserID: "user", Workdir: "a/./b", Env: map[string]string{"KEY": "fixture-value"}, Command: "fixture-command", Deadline: time.Now().Add(time.Minute)}
	req, err := n.Request(job)
	if err != nil || req.Workdir != filepath.Join(store.Root, "tenant-a/user/a/b") || req.Env["KEY"] != "fixture-value" || req.Command != job.Command {
		t.Fatal("claim was not mapped to request", err)
	}
	var stdout, stderr bytes.Buffer
	if code, err := (exec.Stub{}).Run(context.Background(), req, &stdout, &stderr); err != nil || code != 0 || stdout.String() != exec.Marker || stderr.Len() != 0 {
		t.Fatal("unexpected stub result")
	}
	info, err := os.Stat(req.Workdir)
	if err != nil {
		t.Fatal(err)
	}
	repeated, err := store.Prepare(job.TenantID, job.UserID, job.Workdir)
	if err != nil {
		t.Fatal(err)
	}
	again, err := os.Stat(repeated)
	if err != nil || !os.SameFile(info, again) {
		t.Fatal("directory was replaced")
	}
	foreign, err := store.Prepare("tenant-b", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	owner := filepath.Join(store.Root, "tenant-a/user")
	if err = os.Symlink(foreign, filepath.Join(owner, "link")); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][3]string{{"tenant-a", "user", "link/x"}, {"tenant-a", "user", "../other"}, {"tenant-a", "user", "/abs"}, {"../a", "user", ""}, {"tenant-a", "", ""}, {"tenant-a", "u/other", ""}} {
		if _, err := store.Prepare(bad[0], bad[1], bad[2]); err == nil {
			t.Fatalf("accepted invalid owner/path %v", bad)
		}
	}
	store.Quota = 1
	if _, err := store.Prepare("tenant-a", "user", ""); err == nil {
		t.Fatal("quota ignored")
	}
	prev := time.Now().Add(-72 * time.Hour)
	if err = os.Chtimes(owner, prev, prev); err != nil {
		t.Fatal(err)
	}
	if err = store.Prune(time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(owner); err != nil {
		t.Fatal("default retention lost owner")
	}
	store.Retention = 24 * time.Hour
	if err = store.Prune(time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(owner); !os.IsNotExist(err) {
		t.Fatal("expired owner still exists")
	}
	if _, err = os.Stat(foreign); err != nil {
		t.Fatal("removed another owner")
	}
}

func TestRunnerLabels(t *testing.T) {
	if labels, err := client.ParseLabels(""); err != nil || len(labels) != 0 {
		t.Fatalf("default labels: %v %v", labels, err)
	}
	full := []string{strings.Repeat("字", 64)}
	for i := 1; i < 32; i++ {
		full = append(full, strconv.Itoa(i))
	}
	csv := strings.Join(full, ",")
	if labels, err := client.ParseLabels(csv + ", 1 "); err != nil || !slices.Equal(labels, full) {
		t.Fatalf("boundary and duplicate: %v %v", labels, err)
	}
	for _, raw := range []string{csv + ",extra", strings.Repeat("字", 65), " ", ",gpu", "a, ,b", "a,", "\xff"} {
		if _, err := client.ParseLabels(raw); err == nil {
			t.Fatalf("accepted invalid labels %q", raw)
		}
	}
}

func TestDrainReconnect(t *testing.T) {
	var claims, frames, terminals, heartbeats, polls atomic.Int32
	streaming := make(chan struct{})
	release := make(chan struct{})
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	limit, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	job := p.ClaimedJob{JobID: "job", LeaseID: "lease", TenantID: "tenant", UserID: "user", Deadline: time.Now().Add(time.Minute), LeaseExpiresAt: time.Now().Add(time.Minute)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing node credential")
		}
		ok := func(v any) { json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": v}) }
		switch r.URL.Path {
		case p.DeclarePath:
			var declare p.Declare
			if err := json.NewDecoder(r.Body).Decode(&declare); err != nil || !slices.Equal(declare.Labels, []string{"a", "b", "A"}) || declare.ProtocolVersion != p.ProtocolVersion {
				t.Error("invalid label declaration")
			}
			ok(p.Acknowledgement{ProtocolVersion: p.ProtocolVersion, RunnerID: "node"})
		case p.HeartbeatPath:
			if heartbeats.Add(1) == 1 {
				http.Error(w, "offline", 503)
				return
			}
			ok(p.Acknowledgement{ProtocolVersion: p.ProtocolVersion, RunnerID: "node"})
		case p.PollPath:
			if polls.Add(1) == 1 {
				http.Error(w, "offline", 503)
				return
			}
			ok(p.PollResult{JobIDs: []string{"job"}})
		case p.ClaimPath:
			claims.Add(1)
			ok(job)
		case p.StreamPath:
			var frame p.Chunk
			if err := json.NewDecoder(r.Body).Decode(&frame); err != nil || frame.Sequence != 1 || frame.Data != exec.Marker || frame.Stream != "stdout" || !strings.Contains(strings.Join(r.TransferEncoding, ","), "chunked") {
				t.Error("invalid chunk")
			}
			if frames.Add(1) == 1 {
				close(streaming)
				select {
				case <-release:
				case <-limit.Done():
				}
				// Response lost after durable acceptance.
				http.Error(w, "network unavailable", 503)
			} else {
				w.WriteHeader(http.StatusConflict)
				json.NewEncoder(w).Encode(map[string]any{"code": 1, "message_key": p.InvalidSequence})
			}
		case p.TerminalPath:
			var frame p.Terminal
			if err := json.NewDecoder(r.Body).Decode(&frame); err != nil || frame.Sequence != 2 || frame.ExitCode != 0 || frame.LeaseID != "lease" {
				t.Error("invalid terminal")
			}
			if terminals.Add(1) == 1 {
				http.Error(w, "offline", 503)
				return
			}
			ok(p.StreamAck{Sequence: 2})
		default:
			t.Error("unexpected protocol path")
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	c, err := client.New(srv.URL, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	labels, err := client.ParseLabels(" a ,b,a,A ")
	if err != nil {
		t.Fatal(err)
	}
	n := client.Node{Client: c, Name: "test", Labels: labels, Heartbeat: 10 * time.Millisecond, Dirs: workdir.Store{Root: filepath.Join(t.TempDir(), "work")}, Executor: exec.Stub{}}
	done := make(chan error, 1)
	go func() { done <- n.Run(ctx) }()
	select {
	case <-streaming:
	case <-limit.Done():
		t.Fatal("no output frame")
	}
	stop()
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-limit.Done():
		t.Fatal("drain timed out")
	}
	if claims.Load() != 1 || frames.Load() != 2 || terminals.Load() != 2 || heartbeats.Load() < 2 {
		t.Fatal("claim replayed, heartbeat did not recover or terminal lost")
	}
}

func TestVersionMismatch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
		io.WriteString(w, `{"code":1,"message_key":"runner.version_mismatch"}`)
	}))
	defer server.Close()
	c, err := client.New(server.URL, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err = (client.Node{Client: c}).Run(ctx)
	if err == nil || errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "协议不匹配") {
		t.Fatal("missing upgrade guidance")
	}
}
