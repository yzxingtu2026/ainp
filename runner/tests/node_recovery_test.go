package tests

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	p "github.com/yzxingtu2026/ainp/platform/framework/sandboxrunner"
	"github.com/yzxingtu2026/ainp/runner/internal/client"
	"github.com/yzxingtu2026/ainp/runner/internal/exec"
	"github.com/yzxingtu2026/ainp/runner/internal/jail"
	"github.com/yzxingtu2026/ainp/runner/internal/workdir"
)

type concurrentOutput struct{}

func (concurrentOutput) Run(_ context.Context, req exec.Request, stdout, stderr io.Writer) (int, error) {
	if req.Command == "next" {
		_, err := io.WriteString(stdout, "after")
		return 0, err
	}
	var wg sync.WaitGroup
	wg.Go(func() { io.WriteString(stdout, "before") })
	wg.Go(func() { io.WriteString(stderr, "crash") })
	wg.Wait()
	return 128 + 5, nil
}

func TestNodeCrashThenNextJob(t *testing.T) {
	checkNodeRecovery(t, concurrentOutput{}, "crash", "next")
}

// The server releases the next job only after a heartbeat following the
// failed terminal. Both jobs must finish on one declaration without replay.
func checkNodeRecovery(t *testing.T, executor exec.Executor, first, next string) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var declared, claims, terminals atomic.Int32
	var online atomic.Bool
	var seq atomic.Int64
	var before, crash, after atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ok := func(data any) { json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": data}) }
		switch r.URL.Path {
		case p.DeclarePath:
			declared.Add(1)
			ok(p.Acknowledgement{ProtocolVersion: p.ProtocolVersion, RunnerID: "node"})
		case p.HeartbeatPath:
			if terminals.Load() == 1 {
				online.Store(true)
			}
			ok(p.Acknowledgement{ProtocolVersion: p.ProtocolVersion, RunnerID: "node"})
		case p.PollPath:
			switch {
			case claims.Load() == 0:
				ok(p.PollResult{JobIDs: []string{"first"}})
			case online.Load() && claims.Load() == 1:
				ok(p.PollResult{JobIDs: []string{"next"}})
			default:
				time.Sleep(time.Millisecond)
				ok(p.PollResult{})
			}
		case p.ClaimPath:
			var req p.Claim
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
			}
			claims.Add(1)
			seq.Store(0)
			cmd := first
			if req.JobID == "next" {
				cmd = next
			}
			ok(p.ClaimedJob{JobID: req.JobID, LeaseID: "lease-" + req.JobID, Command: cmd, TenantID: "tenant", UserID: "user",
				Deadline: time.Now().Add(20 * time.Second), LeaseExpiresAt: time.Now().Add(20 * time.Second)})
		case p.StreamPath:
			var frame p.Chunk
			if err := json.NewDecoder(r.Body).Decode(&frame); err != nil || frame.Sequence != seq.Add(1) {
				t.Errorf("out of order chunk: seq=%d err=%v", frame.Sequence, err)
			}
			if frame.JobID == "first" && frame.Stream == "stdout" && strings.Contains(frame.Data, "before") {
				before.Store(true)
			}
			if frame.JobID == "first" && frame.Stream == "stderr" && strings.Contains(frame.Data, "crash") {
				crash.Store(true)
			}
			if frame.JobID == "next" && frame.Stream == "stdout" && strings.Contains(frame.Data, "after") {
				after.Store(true)
			}
			ok(p.StreamAck{Sequence: frame.Sequence, LeaseExpiresAt: time.Now().Add(20 * time.Second)})
		case p.TerminalPath:
			var frame p.Terminal
			if err := json.NewDecoder(r.Body).Decode(&frame); err != nil || frame.Sequence != seq.Add(1) || frame.LeaseID != "lease-"+frame.JobID {
				t.Errorf("invalid terminal: %+v err=%v", frame, err)
			}
			if terminals.Add(1) == 1 {
				if frame.JobID != "first" || frame.ExitCode != 133 || !before.Load() || !crash.Load() {
					t.Errorf("missing crash output or exit status: %+v", frame)
				}
			} else {
				if frame.JobID != "next" || frame.ExitCode != 0 || !after.Load() {
					t.Errorf("next job failed: %+v", frame)
				}
				cancel()
			}
			ok(p.StreamAck{Sequence: frame.Sequence})
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()
	c, err := client.New(server.URL, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	n := client.Node{Client: c, Name: "recovery", Heartbeat: 10 * time.Millisecond, Executor: executor,
		Limits: jailLimits(), Dirs: workdir.Store{Root: filepath.Join(t.TempDir(), "work")}}
	timer := time.AfterFunc(30*time.Second, cancel)
	defer timer.Stop()
	if err := n.Run(ctx); err != nil || declared.Load() != 1 || claims.Load() != 2 || terminals.Load() != 2 || !online.Load() {
		t.Fatalf("node recovery: err=%v declarations=%d claims=%d terminals=%d online=%t", err, declared.Load(), claims.Load(), terminals.Load(), online.Load())
	}
}

func TestNodeFatalErrors(t *testing.T) {
	for _, tc := range []struct {
		name     string
		executor exec.Executor
		want     string
	}{
		{"invalid_rootfs", jail.Executor{Rootfs: t.TempDir(), StateDir: t.TempDir()}, "bin/sh"},
		{"revoked_during_crash", concurrentOutput{}, "租户凭据"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var claims, streams atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ok := func(data any) { json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": data}) }
				switch r.URL.Path {
				case p.DeclarePath, p.HeartbeatPath:
					ok(p.Acknowledgement{ProtocolVersion: p.ProtocolVersion, RunnerID: "node"})
				case p.PollPath:
					ok(p.PollResult{JobIDs: []string{"first"}})
				case p.ClaimPath:
					claims.Add(1)
					ok(p.ClaimedJob{JobID: "first", LeaseID: "lease", Command: "crash", TenantID: "tenant", UserID: "user",
						Deadline: time.Now().Add(time.Second), LeaseExpiresAt: time.Now().Add(time.Second)})
				case p.StreamPath:
					streams.Add(1)
					json.NewEncoder(w).Encode(map[string]any{"code": 1, "message_key": p.RevokedToken})
				default:
					t.Error("unexpected request after fatal failure", r.URL.Path)
					http.Error(w, "unexpected request", http.StatusBadRequest)
				}
			}))
			defer server.Close()
			c, err := client.New(server.URL, "fixture")
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			n := client.Node{Client: c, Name: "fatal", Heartbeat: time.Second, Executor: tc.executor,
				Dirs: workdir.Store{Root: filepath.Join(t.TempDir(), "work")}}
			if err := n.Run(ctx); err == nil || !strings.Contains(err.Error(), tc.want) || claims.Load() != 1 || streams.Load() > 1 {
				t.Fatalf("fatal node failure lost: %v claims=%d streams=%d", err, claims.Load(), streams.Load())
			}
		})
	}
}
