package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/host"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/workflowmedia"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/modelruntime"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
	"gorm.io/gorm"
)

const videoAPI = "/api/v1/workflows/"
const videoAdmin = "dev:tenant-a:user-a:*"

func videoWorkflow(t *testing.T) (*sandboxExecFixture, func(bool) string) {
	t.Helper()
	f := workflowModelFixture(t)
	token := workflowOwnerToken(t, f)
	grantWorkflowChat(t, f)
	a := f.platform.App
	models := a.ModelResolver.(*modelruntime.Service)
	provider, err := models.CreateProvider(f.ownerCtx, modelruntime.ProviderCreateRequest{Code: "fixture", Name: "Fixture",
		Protocols: []string{aimodel.ProtocolDashScopeVideo}, BaseURL: "https://dashscope.aliyuncs.com", Credential: "fixture-only", Status: "enabled"})
	if err != nil {
		t.Fatal(err)
	}
	protocol, _ := a.AIProviderTypes.Get(aimodel.ProtocolDashScopeVideo)
	deployment, err := models.CreateDeployment(f.ownerCtx, modelruntime.DeploymentCreateRequest{
		Code: "fixture", DisplayName: "Fixture", ProviderID: provider.(modelruntime.Provider).ID, ModelType: aimodel.ModelTypeVideo,
		RemoteModelID: "wan2.7-t2v", Capabilities: protocol.Capabilities, Status: "enabled"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := models.UpsertAlias(f.ownerCtx, modelruntime.AliasUpsertRequest{Code: "fixture", DeploymentID: deployment.(modelruntime.Deployment).ID}); err != nil {
		t.Fatal(err)
	}
	cfg := map[string]any{"waive_confirmation": true, "arguments": map[string]any{"model_alias": "fixture", "prompt": "fixture-prompt"}}
	graph := workflowModelGraph("video.generate", cfg)
	clip := map[string]any{"id": "clip", "type": "video.generate", "config": cfg, "position": map[string]int{"x": 0, "y": 0}}
	body := map[string]any{"nodes": []any{clip}, "edges": []any{}}
	loop := workflowModelGraph("iteration", map[string]any{"input": "$input/clips", "graph": body, "output": map[string]string{"videos": "$nodes/clip/attachment_id"}})
	for code, g := range map[string]any{"video": graph, "clips": loop} {
		f.expect(f.post(videoAPI+"create", videoAdmin, map[string]any{"code": code, "name": code, "graph_json": g}), "")
	}
	return f, func(iterate bool) string {
		t.Helper()
		code := "video"
		if iterate {
			code = "clips"
		}
		reply := f.post(videoAPI+"draft_run", token, map[string]any{"code": code, "revision": 1, "input": map[string]any{"clips": []int{1, 2}}})
		f.expect(reply, "")
		var run studio.WorkflowRun
		if json.Unmarshal(reply.Data, &run) != nil || run.ID == "" {
			t.Fatal("missing run")
		}
		return run.ID
	}
}

// Only the adapter is fake. Use the installed tenant resolver, Invocation
// ledger, Outbox, attachment service and Workflow Job handler in both processes.
func installWorkflowVideo(t *testing.T, a *app.App, onCall func(string)) *aimodelruntime.FakeVideoAdapter {
	t.Helper()
	data, err := os.ReadFile("testdata/video-fixture.mp4")
	if err != nil {
		t.Fatal(err)
	}
	adapter := &aimodelruntime.FakeVideoAdapter{TaskID: "private-task", Response: &aimodelruntime.VideoGenerateResponse{Data: data, MediaType: "video/mp4"}}
	adapters := aimodelruntime.NewVideoAdapterRegistry()
	if err := adapters.Register(aimodel.ProtocolDashScopeVideo, adapter); err != nil {
		t.Fatal(err)
	}
	svc := modelruntime.NewInvocationService(a.DB, a.ModelResolver, a.Outbox.Writer)
	svc.SetVideoAdapters(adapters)
	media := a.WorkflowMedia.(*workflowmedia.Service)
	media.Video = observedRuntime{modelruntime.VideoRuntime{Invocations: svc}, onCall}
	media.SaveVideo = func(ctx context.Context, id, name, mime string, data []byte) (string, string, error) {
		saved, revision, err := a.CreateGeneratedVideo(ctx, id, name, mime, data)
		if err == nil {
			onCall("saved")
		}
		return saved, revision, err
	}
	return adapter
}

func deliverWorkflowVideo(ctx context.Context, a *app.App, id string, attempt int) error {
	handler, ok := a.Jobs.Registry.Handler(studio.RunJobType)
	if !ok {
		return errors.New("missing workflow handler")
	}
	raw, _ := json.Marshal(studio.RunRequest{RunID: id})
	return handler.Handle(ctx, job.Envelope{ID: id, TenantID: "tenant-a", ActorID: "user-a", Attempt: attempt}, raw, nil)
}

func TestWorkflowVideoWorkerProcess(t *testing.T) {
	schema := os.Getenv("WORKFLOW_VIDEO_SCHEMA")
	if schema == "" {
		t.Skip("isolated worker helper")
	}
	cfg := hostTestConfig(os.Getenv("AINP_TEST_DATABASE_DSN")+" search_path="+schema, os.Getenv("WORKFLOW_VIDEO_ROOT"))
	enabled, disabled := true, false
	cfg.Database.AutoMigrate = &disabled
	cfg.Redis.Addr = os.Getenv("AINP_TEST_REDIS_ADDR")
	cfg.Jobs.Enabled, cfg.Outbox.Enabled = &enabled, &enabled
	ctx := auth.WithContext(t.Context(), &auth.Context{Authenticated: true, TenantID: "tenant-a", PrincipalID: "user-a", Realm: auth.RealmTenant, Client: "job", RequestID: uuid.NewString()})
	p, err := host.OpenInstalled(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	installWorkflowVideo(t, p.App, func(call string) {
		if call == os.Getenv("WORKFLOW_VIDEO_STOP") {
			os.Exit(77)
		}
	})
	t.Fatal("worker did not stop", deliverWorkflowVideo(ctx, p.App, os.Getenv("WORKFLOW_VIDEO_RUN"), 1))
}

func TestWorkflowVideoPostgresAcrossProcesses(t *testing.T) {
	f, start := videoWorkflow(t)
	a := f.platform.App
	db := tenant.GuardedDB(a.DB).WithContext(f.ownerCtx)
	adapter := installWorkflowVideo(t, a, func(string) {})
	for _, tc := range []struct{ stop, before, after string }{
		{"submit", "submitting", "unknown"}, {"poll", "submitted", "unknown"},
		{"fetch", "downloading", "unknown"}, {"saved", "saving", "completed"},
	} {
		t.Run(tc.stop, func(t *testing.T) {
			id := start(false)
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWorkflowVideoWorkerProcess$")
			cmd.Env = append(os.Environ(), "WORKFLOW_VIDEO_SCHEMA="+f.schema, "WORKFLOW_VIDEO_RUN="+id,
				"WORKFLOW_VIDEO_STOP="+tc.stop, "WORKFLOW_VIDEO_ROOT="+a.Config.Storage.Local.RootDir)
			cmd.Stderr = os.Stderr
			var exit *exec.ExitError
			if err := cmd.Run(); !errors.As(err, &exit) || exit.ExitCode() != 77 {
				t.Fatal("worker did not reach target boundary", err)
			}
			read := func() studio.WorkflowNodeRun {
				t.Helper()
				var node studio.WorkflowNodeRun
				if err := db.First(&node, "run_id=? AND node_id=?", id, "generate").Error; err != nil || node.VideoTask == nil {
					t.Fatal("missing task", err)
				}
				return node
			}
			node := read()
			task := node.VideoTask
			var inv modelruntime.ModelInvocation
			if err := db.First(&inv, "id=?", task.InvocationID).Error; err != nil || inv.DeploymentID != task.DeploymentID || inv.ProviderRequestID != "private-task" {
				t.Fatal("invocation link", err)
			}
			if string(task.Stage) != tc.before || task.TaskID != node.ID || tc.stop != "submit" && task.ProviderTaskID != inv.ProviderRequestID {
				t.Fatal("incomplete checkpoint", task.Stage)
			}
			for attempt := 2; attempt <= 3; attempt++ {
				err := deliverWorkflowVideo(f.ownerCtx, a, id, attempt)
				if (err == nil) != (tc.after == "completed") || len(adapter.Submissions) != 0 || adapter.PollCalls != 0 {
					t.Fatal("unexpected replay", err)
				}
			}
			node = read()
			if string(node.VideoTask.Stage) != tc.after || node.FinishedAt == nil || node.VideoTask.InvocationID != inv.ID {
				t.Fatal("missing terminal task")
			}
			periods := node.VideoTask.History
			if len(periods) == 0 || periods[len(periods)-1].FinishedAt == nil || !periods[len(periods)-1].FinishedAt.Equal(*node.FinishedAt) {
				t.Fatal("terminal video period does not end with node")
			}
			if tc.after == "completed" {
				var out workflow.MediaOutput
				if json.Unmarshal(node.OutputJSON, &out) != nil || out.AttachmentID != task.AttachmentID || out.Revision == "" || node.VideoTask.AttachmentRevision != out.Revision {
					t.Fatal("did not recover saved attachment")
				}
			}
			other := *auth.MustFromContext(f.ownerCtx)
			other.TenantID = "tenant-b"
			if err := tenant.GuardedDB(a.DB).WithContext(auth.WithContext(t.Context(), &other)).First(&studio.WorkflowNodeRun{}, "id=?", node.ID).Error; !errors.Is(err, gorm.ErrRecordNotFound) {
				t.Fatal("task visible across tenant boundary", err)
			}
			for _, verb := range []string{"run_get", "node_run_list", "node_run_latest"} {
				var req any = studio.RunRequest{RunID: id}
				if verb == "node_run_latest" {
					req = map[string]string{"code": "video", "node_id": "generate"}
				}
				reply := f.post(videoAPI+verb, videoAdmin, req)
				f.expect(reply, "")
				for _, field := range []string{"provider_task_id", "invocation_id", "private-task", "deployment_id", "video_task\"", "percent", "fixture-only"} {
					if bytes.Contains(reply.Data, []byte(field)) {
						t.Fatal("private field in", verb, field)
					}
				}
				if !bytes.Contains(reply.Data, []byte(tc.after)) || !bytes.Contains(reply.Data, []byte("elapsed_ms")) {
					t.Fatal("missing stage or elapsed time", verb)
				}
				var progress studio.VideoProgress
				switch verb {
				case "run_get":
					var result struct {
						VideoTasks []studio.VideoNodeProgress `json:"video_tasks"`
					}
					if err := json.Unmarshal(reply.Data, &result); err != nil || len(result.VideoTasks) != 1 {
						t.Fatal("run history projection", err)
					}
					progress = result.VideoTasks[0].VideoProgress
				case "node_run_list":
					var result struct {
						Items []studio.WorkflowNodeRun `json:"items"`
					}
					if err := json.Unmarshal(reply.Data, &result); err != nil {
						t.Fatal("node history projection", err)
					}
					found := false
					for i := range result.Items {
						if result.Items[i].NodeID == "generate" && result.Items[i].Video != nil {
							progress, found = *result.Items[i].Video, true
						}
					}
					if !found {
						t.Fatal("node history projection missing")
					}
				case "node_run_latest":
					var result studio.NodeRunLatest
					if err := json.Unmarshal(reply.Data, &result); err != nil || result.Video == nil {
						t.Fatal("latest node history projection", err)
					}
					progress = *result.Video
				}
				if len(progress.History) != len(periods) || tc.after == "completed" && len(progress.History) < 5 {
					t.Fatal("incomplete video history", verb, len(progress.History), len(periods))
				}
				for i, period := range progress.History {
					if period.Stage != periods[i].Stage || !period.StartedAt.Equal(periods[i].StartedAt) ||
						period.FinishedAt == nil || !period.FinishedAt.Equal(*periods[i].FinishedAt) {
						t.Fatal("video history order or times", verb, i)
					}
				}
			}
			if tc.after == "completed" {
				limited := *auth.MustFromContext(f.ownerCtx)
				limited.Permissions = []string{"workflow.run_get"}
				raw, _ := json.Marshal(studio.RunRequest{RunID: id})
				result, err := a.Actions.Invoke(auth.WithContext(t.Context(), &limited), "workflow.run_get", raw)
				if err != nil || len(result.(studio.WorkflowRun).VideoTasks) != 0 {
					t.Fatal("run_get bypassed node history permission", err)
				}
				if err := db.Model(&studio.WorkflowNodeRun{}).Where("id=?", node.ID).Update("video_task", nil).Error; err != nil {
					t.Fatal("clear legacy video task", err)
				}
				for _, verb := range []string{"run_get", "node_run_list", "node_run_latest"} {
					var req any = studio.RunRequest{RunID: id}
					if verb == "node_run_latest" {
						req = map[string]string{"code": "video", "node_id": "generate"}
					}
					reply := f.post(videoAPI+verb, videoAdmin, req)
					f.expect(reply, "")
					if bytes.Contains(reply.Data, []byte(`"video":`)) || bytes.Contains(reply.Data, []byte(`"video_tasks":`)) {
						t.Fatal("legacy row returned video history", verb)
					}
				}
			}
		})
	}
}

func TestWorkflowVideoPostgresAttempts(t *testing.T) {
	f, start := videoWorkflow(t)
	a := f.platform.App
	db := tenant.GuardedDB(a.DB).WithContext(f.ownerCtx)
	id := start(true)
	adapter := installWorkflowVideo(t, a, func(string) {})
	if err := deliverWorkflowVideo(f.ownerCtx, a, id, 1); err != nil {
		t.Fatal(err)
	}
	var nodes []studio.WorkflowNodeRun
	if err := db.Where("run_id=? AND video_task IS NOT NULL", id).Order("item_index").Find(&nodes).Error; err != nil || len(nodes) != 2 || len(adapter.Submissions) != 2 {
		t.Fatal("iteration tasks", err)
	}
	for i, node := range nodes {
		task := node.VideoTask
		if task == nil || node.ItemIndex == nil || *node.ItemIndex != i || node.ParentRunID == nil || task.TaskID != node.ID || task.Stage != "completed" ||
			task.InvocationID != aimodelruntime.VideoInvocationID("tenant-a", node.ID) || task.AttachmentID != aimodelruntime.VideoAttachmentID(node.ID) {
			t.Fatal("wrong iteration association")
		}
		for _, stage := range task.History {
			if stage.FinishedAt == nil || stage.FinishedAt.Before(stage.StartedAt) {
				t.Fatal("invalid stage times")
			}
		}
	}
	for _, cancel := range []bool{false, true} {
		runID := start(false)
		poll, release := make(chan struct{}), make(chan struct{})
		adapter := installWorkflowVideo(t, a, func(call string) {
			if call == "poll" {
				close(poll)
				<-release
			}
		})
		done := make(chan error, 1)
		go func() { done <- deliverWorkflowVideo(f.ownerCtx, a, runID, 1) }()
		select {
		case <-poll:
		case err := <-done:
			t.Fatal("worker stopped before poll", err)
		case <-time.After(10 * time.Second):
			close(release)
			t.Fatal("missing first poll")
		}
		expected := aimodelruntime.StageUnknown
		if cancel {
			expected = aimodelruntime.StageCancelled
			f.expect(f.post(videoAPI+"run_cancel", videoAdmin, studio.RunRequest{RunID: runID}), "")
		} else if err := deliverWorkflowVideo(f.ownerCtx, a, runID, 2); err == nil {
			t.Fatal("replacement must stop for reconciliation")
		}
		close(release)
		<-done
		var node studio.WorkflowNodeRun
		if err := db.First(&node, "run_id=? AND node_id=?", runID, "generate").Error; err != nil || node.VideoTask == nil || node.VideoTask.Stage != expected || len(adapter.Submissions) != 1 || adapter.FetchCalls != 0 {
			t.Fatal("late worker overwrote terminal state", err)
		}
		if node.FinishedAt == nil || len(node.VideoTask.History) == 0 || node.VideoTask.History[len(node.VideoTask.History)-1].FinishedAt == nil ||
			!node.VideoTask.History[len(node.VideoTask.History)-1].FinishedAt.Equal(*node.FinishedAt) {
			t.Fatal("terminal video period does not end with node", cancel)
		}
	}
}
