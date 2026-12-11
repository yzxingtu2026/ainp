package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/config"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	protocol "github.com/yzxingtu2026/ainp/platform/framework/sandboxrunner"
	"github.com/yzxingtu2026/ainp/platform/framework/state"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/host"
	"github.com/yzxingtu2026/ainp/platform/modules/system/access/model"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

// A test extension exercises the public worker dispatch contract ahead of the
// script editor/executor. The jail calls the real API using only the injected env.
func registerRunProbe(a *app.App) error {
	const probe = `python3 - <<'PY'
import json, os, urllib.request
url = os.environ["AINP_API_BASE_URL"] + "actions/system.role_list"
request = urllib.request.Request(url, b"{}", {"Authorization": "Bearer " + os.environ["AINP_TOKEN"], "Content-Type": "application/json"})
with urllib.request.urlopen(request, timeout=8) as response:
    assert json.load(response)["code"] == 0
print("run-api-ok")
PY`
	return a.WorkflowNodes.RegisterExtension("probe", workflow.NodeType{ID: "probe.sandbox", Title: "沙箱测试", ConfigSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: json.RawMessage(`{"type":"object"}`)}, workflow.Extension{Execute: func(ctx context.Context, _ workflow.Node, _ json.RawMessage, _ workflow.InvokeAction) (json.RawMessage, error) {
		ac := auth.MustFromContext(ctx)
		nodes, err := a.RunnerDirectory.OnlineRunners(ctx, ac.TenantID)
		if err != nil {
			return nil, err
		}
		for _, node := range nodes {
			if node.Name != "workflow-jail" {
				continue
			}
			row, err := a.SandboxJobs.Create(ctx, protocol.Submit{RunnerID: node.ID, WorkflowRunID: ac.WorkflowRunID, NodeRunID: ac.WorkflowNodeRunID, Command: probe, Timeout: 40 * time.Second})
			if err != nil {
				return nil, err
			}
			done, err := a.SandboxJobs.Wait(ctx, row.ID)
			if err != nil {
				return nil, err
			}
			if done.Status != protocol.Completed || done.Stdout != "run-api-ok\n" {
				return nil, fmt.Errorf("jail job status %s, category %s", done.Status, done.FailureCategory)
			}
			return json.Marshal(map[string]string{"job_id": row.ID})
		}
		return nil, fmt.Errorf("jail runner unavailable")
	}})
}

func TestWorkflowSandboxJailAcrossProcesses(t *testing.T) {
	bin, redis := os.Getenv("AINP_TEST_SANDBOX_RUNNER_BIN_DIR"), os.Getenv("AINP_TEST_REDIS_ADDR")
	if bin == "" || redis == "" {
		t.Skip("requires sandbox runner binary and Redis")
	}
	enabled := true
	f := newSandboxExecFixture(t, func(c *config.Config) {
		c.Redis.Addr = redis
		c.Jobs.Enabled = &enabled
		c.Outbox.Enabled = &enabled
		c.SandboxRunner.LeaseTTL = 30 * time.Second
	})
	rootfs := os.Getenv("AINP_TEST_ROOTFS")
	if rootfs == "" {
		rootfs = filepath.Join(t.TempDir(), "rootfs")
		build := exec.Command("sh", "../../scripts/deployment/build-sandbox-rootfs.sh", rootfs)
		if err := build.Run(); err != nil {
			t.Fatalf("provision jail rootfs: %v", err)
		}
	}
	seedRunOwner(t, f)
	if err := registerRunProbe(f.platform.App); err != nil {
		t.Fatal(err)
	}
	w := publishSandboxWorkflow(t, f, "script", "probe.sandbox")
	runner := exec.Command(filepath.Join(bin, "ainp-sandbox-runner"), "-backend", "jail", "-name", "workflow-jail")
	runner.Env = []string{"PATH=" + os.Getenv("PATH"), "AINP_SANDBOX_API_BASE=" + f.server.URL, "AINP_SANDBOX_RUNNER_TOKEN=" + f.secret, "AINP_SANDBOX_ROOTFS_DIR=" + rootfs, "AINP_SANDBOX_STATE_DIR=" + filepath.Join(t.TempDir(), "runner")}
	if err := runner.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { runner.Process.Kill(); runner.Wait() })
	waitSandboxStub(t, func() bool {
		nodes, err := f.platform.App.RunnerDirectory.OnlineRunners(f.ownerCtx, "tenant-a")
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range nodes {
			if n.Name == "workflow-jail" {
				return true
			}
		}
		return false
	})
	statePath := filepath.Join(t.TempDir(), "state.yaml")
	if err := state.Save(statePath, &state.State{Installed: true, Redis: state.Redis{Addr: redis}, Jobs: state.Jobs{Enabled: &enabled}}); err != nil {
		t.Fatal(err)
	}
	worker := exec.Command(os.Args[0], "-test.run=^TestWorkflowSandboxWorkerProcess$")
	worker.Env = append(os.Environ(), "WORKFLOW_SANDBOX_STATE="+statePath, "WORKFLOW_SANDBOX_SCHEMA="+f.schema, "WORKFLOW_SANDBOX_API="+f.server.URL)
	stdin, err := worker.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = worker.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stdin.Close()
		timer := time.AfterFunc(10*time.Second, func() { worker.Process.Kill() })
		defer timer.Stop()
		if err := worker.Wait(); err != nil {
			t.Errorf("worker: %v", err)
		}
	})
	if r := f.post("/api/v1/workflows/run", "dev:tenant-a:limited:workflow.run", map[string]string{"code": w.Code}); r.Code != errs.CodeForbidden {
		t.Fatalf("manual trigger without script grant: %s", r.Key)
	}
	now := time.Now()
	id := "user-a"
	session := model.AuthSession{ID: "run-owner-session", TenantID: "tenant-a", PrincipalKind: string(auth.PrincipalKindAccount), PrincipalID: id, AccountID: &id, Realm: "tenant", ClientSurface: auth.TenantConsoleSurface, Audience: auth.TenantAudience, AuthVersion: 1, LastSeenAt: now, ExpiresAt: now.Add(time.Hour)}
	if err := f.fresh().Create(&session).Error; err != nil {
		t.Fatal(err)
	}
	token, _, err := f.platform.App.Tokens.Issue("tenant-a", id, session.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	r := f.post("/api/v1/workflows/run", token, map[string]string{"code": w.Code})
	var started studio.WorkflowRun
	if r.Code != 0 || json.Unmarshal(r.Data, &started) != nil {
		t.Fatalf("start: %s", r.Key)
	}
	until := time.Now().Add(90 * time.Second)
	for time.Now().Before(until) {
		var run studio.WorkflowRun
		if err := f.fresh().First(&run, "id=?", started.ID).Error; err != nil {
			t.Fatal(err)
		}
		if run.Status == studio.Failed {
			t.Fatalf("workflow failed: %s", run.Error)
		}
		if run.Status == studio.Succeeded {
			var count int64
			err := f.fresh().Raw("SELECT count(*) FROM sandbox_jobs j JOIN workflow_node_runs n ON n.tenant_id=j.tenant_id AND n.id=j.node_run_id AND n.run_id=j.workflow_run_id WHERE j.workflow_run_id=? AND n.node_id='script' AND j.status='completed' AND j.stdout=? AND j.run_id IS NULL AND j.forwarded_sequence=j.event_sequence", run.ID, "run-api-ok\n").Scan(&count).Error
			if err != nil {
				t.Fatal(err)
			}
			if count == 1 {
				return
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("workflow or sandbox event delivery timed out")
}

func TestWorkflowSandboxWorkerProcess(t *testing.T) {
	statePath := os.Getenv("WORKFLOW_SANDBOX_STATE")
	if statePath == "" {
		t.Skip("worker subprocess only")
	}
	cfg := hostTestConfig(os.Getenv("AINP_TEST_DATABASE_DSN")+" search_path="+os.Getenv("WORKFLOW_SANDBOX_SCHEMA"), t.TempDir())
	cfg.StateFile = statePath
	cfg.MCP.BaseURL = os.Getenv("WORKFLOW_SANDBOX_API")
	enabled, disabled := true, false
	cfg.Outbox.Enabled = &enabled
	cfg.Outbox.PollInterval = "100ms"
	cfg.Database.AutoMigrate = &disabled
	cfg.Jobs.ShutdownTimeout = "1s"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w, err := host.OpenWorker(ctx, cfg, job.WorkerProfile{Concurrency: 2, Queues: map[string]int{job.QueueDefault: 1, job.QueueAI: 1}})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if err := registerRunProbe(w.Platform.App); err != nil {
		t.Fatal(err)
	}
	go func() { io.Copy(io.Discard, os.Stdin); cancel() }()
	if err := w.Run(ctx); err != nil {
		t.Fatal(err)
	}
}
