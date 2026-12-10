package tests

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/state"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/host"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/system/access/model"
)

// API, AI queue worker and jail runner use separate processes. The model
// fixture records the terminal result as seen by the follow-up model.
func TestSandboxExecDetachedJailAcrossProcesses(t *testing.T) {
	rootfs, bin := os.Getenv("AINP_TEST_ROOTFS"), os.Getenv("AINP_TEST_SANDBOX_RUNNER_BIN_DIR")
	redis := os.Getenv("AINP_TEST_REDIS_ADDR")
	if rootfs == "" || bin == "" || redis == "" {
		t.Skip("requires a jail rootfs, runner binary directory and Redis")
	}
	f := newSandboxExecFixture(t)
	// The production worker revalidates the actor independently of the source
	// run fixture's model and authorization providers.
	user := model.TenantAccount{ID: "user-a", TenantID: "tenant-a", Username: "exec-owner", AuthVersion: 1}
	if err := f.fresh().Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	session := model.AuthSession{ID: "sess-owner", TenantID: user.TenantID, PrincipalKind: string(auth.PrincipalKindAccount), PrincipalID: user.ID, AccountID: &user.ID, Realm: "tenant", ClientSurface: auth.TenantConsoleSurface, Audience: auth.TenantAudience, AuthVersion: 1, LastSeenAt: now, ExpiresAt: now.Add(time.Hour)}
	if err := f.fresh().Create(&session).Error; err != nil {
		t.Fatal(err)
	}
	runner := exec.Command(filepath.Join(bin, "ainp-sandbox-runner"), "-backend", "jail", "-name", "detached-jail")
	runner.Env = []string{"PATH=" + os.Getenv("PATH"), "AINP_SANDBOX_STATE_DIR=" + filepath.Join(t.TempDir(), "runner"), "AINP_SANDBOX_ROOTFS_DIR=" + rootfs, "AINP_SANDBOX_API_BASE=" + f.server.URL, "AINP_SANDBOX_RUNNER_TOKEN=" + f.secret}
	if err := runner.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { runner.Process.Kill(); runner.Wait() })
	waitSandboxStub(t, func() bool {
		nodes, err := f.platform.App.RunnerDirectory.OnlineRunners(f.ownerCtx, "tenant-a")
		return err == nil && len(nodes) == 1 && nodes[0].Name == "detached-jail"
	})

	_, task := f.startDetached(t, aitool.PermissionAuto, "printf 'jail-%s' stdout; printf 'jail-%s' stderr >&2")
	catalog := f.platform.App.ModelResolver.(*ai.Service)
	provider, err := catalog.CreateProvider(f.ownerCtx, ai.ProviderCreateRequest{Code: "exec-test", Name: "exec-test", Protocol: aimodel.ProtocolOpenAICompatible, Credential: "fixture", Status: "enabled"})
	if err != nil {
		t.Fatal(err)
	}
	deployment, err := catalog.CreateDeployment(f.ownerCtx, ai.DeploymentCreateRequest{
		ProviderID: provider.(ai.Provider).ID, Code: "chat", DisplayName: "chat", RemoteModelID: "chat", ModelType: aimodel.ModelTypeChat,
		Capabilities: aimodel.Capabilities{
			InputModalities: []aimodel.Modality{aimodel.ModalityText}, OutputModalities: []aimodel.Modality{aimodel.ModalityText},
			Features: []aimodel.Feature{aimodel.FeatureToolCalling, aimodel.FeatureStreaming},
		},
		Limits: aimodel.Limits{ContextWindow: 65536, MaxOutputTokens: 4096}, Status: "enabled",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.UpsertAlias(f.ownerCtx, ai.AliasUpsertRequest{Code: "fake-chat", DeploymentID: deployment.(ai.Deployment).ID}); err != nil {
		t.Fatal(err)
	}

	enabled := true
	stateFile := filepath.Join(t.TempDir(), "state.yaml")
	if err := state.Save(stateFile, &state.State{Installed: true, Redis: state.Redis{Addr: redis}, Jobs: state.Jobs{Enabled: &enabled}}); err != nil {
		t.Fatal(err)
	}
	worker := exec.Command(os.Args[0], "-test.run=^TestSandboxExecDetachedWorkerProcess$")
	worker.Env = append(os.Environ(), "SANDBOX_JOB_TEST_STATE="+stateFile, "SANDBOX_JOB_TEST_SCHEMA="+f.schema, "AINP_TASK_TEST_ID="+task.ID)
	var workerLog bytes.Buffer
	worker.Stdout = &workerLog
	worker.Stderr = &workerLog
	input, err := worker.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		input.Close()
		timer := time.AfterFunc(10*time.Second, func() { worker.Process.Kill() })
		defer timer.Stop()
		if err := worker.Wait(); err != nil {
			t.Errorf("ai-worker: %v\n%s", err, workerLog.String())
		}
	})
	until := time.Now().Add(90 * time.Second)
	for time.Now().Before(until) {
		var followup ai.AgentRun
		if err := f.fresh().Where("idempotency_key=?", "background-task-followup:"+task.ID).Find(&followup).Error; err != nil {
			t.Fatal(err)
		}
		if followup.Status == "completed" {
			var stored ai.BackgroundTask
			if err := f.fresh().Where("id=?", task.ID).First(&stored).Error; err != nil || stored.Status != "completed" {
				t.Fatalf("task=%s followup=%s err=%v", stored.Status, followup.Status, err)
			}
			t.Logf("task=%s source_run=%s followup_run=%s exit_code=0", task.ID, *task.RunID, followup.ID)
			return
		}
		if followup.Status == "failed" {
			t.Fatalf("follow-up %s failed", followup.ID)
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for detached task %s", task.ID)
}

func TestSandboxExecDetachedWorkerProcess(t *testing.T) {
	stateFile := os.Getenv("SANDBOX_JOB_TEST_STATE")
	if stateFile == "" {
		t.Skip("worker subprocess only")
	}
	cfg := hostTestConfig(os.Getenv("AINP_TEST_DATABASE_DSN")+" search_path="+os.Getenv("SANDBOX_JOB_TEST_SCHEMA"), t.TempDir())
	cfg.StateFile = stateFile
	enabled := true
	disabled := false
	cfg.Outbox.Enabled = &enabled
	cfg.Database.AutoMigrate = &disabled
	cfg.Outbox.PollInterval = "100ms"
	cfg.Jobs.ShutdownTimeout = "1s"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	worker, err := host.OpenWorker(ctx, cfg, job.WorkerProfile{Concurrency: 2, Queues: map[string]int{job.QueueAI: 1}})
	if err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	adapter := &scriptedStreamAdapter{responses: [][]aimodelruntime.StreamEvent{execFinalEvents("命令已完成。")}}
	worker.Platform.App.SandboxRunEvents.(*ai.AgentRuntimeService).SetModelRuntime(migratedRuntimeModelFactory{source: adapter})
	go func() { io.Copy(io.Discard, os.Stdin); cancel() }()
	if err := worker.Run(ctx); err != nil {
		t.Fatal(err)
	}
	var task ai.BackgroundTask
	db, err := tenant.MigrationDB(worker.Platform.DB)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Where("id=?", os.Getenv("AINP_TASK_TEST_ID")).First(&task).Error; err != nil {
		t.Fatal(err)
	}
	if len(adapter.requests) != 1 {
		t.Fatalf("follow-up model calls=%d", len(adapter.requests))
	}
	result := detachedExecResult(t, adapter.requests[0], task)
	data, ok := result.Data.(map[string]any)
	if !ok || data["stdout"] != "jail-stdout" || data["stderr"] != "jail-stderr" || data["exit_code"] != float64(0) {
		t.Fatalf("incomplete jail output: %#v", result)
	}
}
