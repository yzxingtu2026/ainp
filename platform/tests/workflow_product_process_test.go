package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/host"
	agentpkg "github.com/yzxingtu2026/ainp/platform/modules/ai/agent"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/workflowmedia"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/modelruntime"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

// Keep the installed attachment store, authorizers, settings and workflow handler.
func installProductProvider(t *testing.T, a *app.App) *productProvider {
	t.Helper()
	_, fixture, p := productService(t)
	svc := a.WorkflowMedia.(*workflowmedia.Service)
	svc.Models, svc.Image, svc.Video = fixture.Models, fixture.Image, fixture.Video
	return p
}

func TestWorkflowProductAcrossProcesses(t *testing.T) {
	testProductAcrossProcesses(t, false)
}

func TestWorkflowProductAgentAcrossProcesses(t *testing.T) {
	testProductAcrossProcesses(t, true)
}

func configureProductAgents(t *testing.T, f *sandboxExecFixture) *productChat {
	t.Helper()
	model := serveProductChat(t)
	seedWorkflowChatCapabilities(t, f, true, true)
	if err := f.fresh().Model(&modelruntime.Provider{}).Where("code=?", "test-provider").Update("base_url", model.server.URL).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.fresh().Model(&agentpkg.Agent{}).Where("id=?", "agent-exec").Updates(map[string]any{"code": "product-copy", "contract_key": "", "contract_version": ""}).Error; err != nil {
		t.Fatal(err)
	}
	return model
}

func saveProductPhoto(t *testing.T, f *sandboxExecFixture, name string) workflow.MediaRef {
	t.Helper()
	id, revision, err := f.platform.App.CreateGeneratedImage(f.ownerCtx, uuid.NewString(), name, "image/png", productFile(t, name))
	if err != nil {
		t.Fatal(err)
	}
	return workflow.MediaRef{AttachmentID: id, Revision: revision, MediaType: "image", MIME: "image/png"}
}

func testProductAcrossProcesses(t *testing.T, agents bool) {
	f := workflowModelFixture(t)
	token := workflowOwnerToken(t, f)
	grantWorkflowChat(t, f)
	a := f.platform.App
	p := installProductProvider(t, a)
	photo := saveProductPhoto(t, f, "product.png")
	var input any
	graphFile := "graph.json"
	debugNode := "loop"
	var model *productChat
	if agents {
		input = map[string]any{"photos": []workflow.MediaRef{photo}, "brief": productBrief}
		graphFile, debugNode = "agent-graph.json", "analysis"
		model = configureProductAgents(t, f)
	} else {
		input = productStory(t, photo, saveProductPhoto(t, f, "detail.png"))
	}
	const code = "product-story"
	graph := json.RawMessage(productFile(t, graphFile))
	f.expect(f.post(videoAPI+"create", videoAdmin, map[string]any{"code": code, "name": "商品分镜", "enabled": true, "graph_json": graph}), "")
	for _, mode := range []string{"draft", "run", "publish"} {
		reply := f.post(videoAPI+"validate", videoAdmin, map[string]any{"code": code, "revision": 1, "mode": mode})
		f.expect(reply, "")
		var report studio.ValidationResult
		if json.Unmarshal(reply.Data, &report) != nil || !report.Valid || report.Revision != 1 || len(report.Deferred) == 0 {
			t.Fatalf("product preflight %s: %+v", mode, report)
		}
	}
	p.checkCalls(t, 0)
	if model != nil && model.calls.Load() != 0 {
		t.Fatal("preflight invoked chat model")
	}
	var ids []string
	for _, verb := range []string{"draft_run", "node_debug", "run"} {
		body := map[string]any{"code": code, "input": input}
		if verb == "run" {
			f.expect(f.post(videoAPI+"publish", videoAdmin, map[string]any{"code": code, "revision": 1}), "")
		} else {
			body["revision"] = 1
		}
		if verb == "node_debug" {
			body["node_id"] = debugNode
		}
		reply := f.post(videoAPI+verb, token, body)
		f.expect(reply, "")
		var run studio.WorkflowRun
		if json.Unmarshal(reply.Data, &run) != nil || run.ID == "" {
			t.Fatal("missing run", verb)
		}
		ids = append(ids, run.ID)
	}
	p.checkCalls(t, 0)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWorkflowProductWorkerProcess$")
	cmd.Env = append(os.Environ(), "WORKFLOW_PRODUCT_SCHEMA="+f.schema, "WORKFLOW_PRODUCT_ROOT="+a.Config.Storage.Local.RootDir, "WORKFLOW_PRODUCT_RUNS="+strings.Join(ids, ","))
	if agents {
		cmd.Env = append(cmd.Env, "WORKFLOW_PRODUCT_MODE=agent")
	}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatal("isolated product worker", err)
	}
	if agents && model.calls.Load() != 10 {
		t.Fatalf("model calls %d, want 4+2+4", model.calls.Load())
	}
	for i, id := range ids {
		reply := f.post(videoAPI+"run_get", videoAdmin, studio.RunRequest{RunID: id})
		f.expect(reply, "")
		var run studio.WorkflowRun
		if json.Unmarshal(reply.Data, &run) != nil || run.Status != studio.Succeeded || workflow.CheckMediaSnapshot(reply.Data) != nil || bytes.Contains(reply.Data, []byte("provider_task_id")) {
			t.Fatal("incomplete or unsafe run history", i, run.Status)
		}
		if agents {
			checkProductAgentHistory(t, f, id, run.TriggerSource == studio.NodeDebug)
			if run.TriggerSource == studio.NodeDebug {
				if len(run.VideoTasks) != 0 {
					t.Fatal("debug started downstream media")
				}
				continue
			}
		}
		if len(run.VideoTasks) != 3 {
			t.Fatal("missing video tasks", len(run.VideoTasks))
		}
		result := run.OutputJSON
		if run.TriggerSource == studio.NodeDebug {
			var debug struct{ Loop json.RawMessage }
			if json.Unmarshal(result, &debug) != nil {
				t.Fatal("invalid debug result")
			}
			result = debug.Loop
		}
		out := p.checkResult(t, result)
		seen := map[int]bool{}
		for _, task := range run.VideoTasks {
			if task.NodeID != "clip" || task.ParentRunID == nil || task.ItemIndex == nil || task.Stage != "completed" || len(task.History) < 5 {
				t.Fatal("missing iteration history")
			}
			index := *task.ItemIndex
			if index < 0 || index >= 3 || seen[index] || out.Clips[index].AttachmentID != aimodelruntime.VideoAttachmentID(task.NodeRunID) {
				t.Fatal("wrong task association")
			}
			seen[index] = true
			checkProductDownload(t, f, out.Clips[index], p.clips[index])
		}
	}
}

func checkProductDownload(t *testing.T, f *sandboxExecFixture, clip workflow.GeneratedAttachment, want []byte) {
	t.Helper()
	body := map[string]string{"attachment_id": clip.AttachmentID, "revision": clip.Revision}
	reply := f.post(videoAPI+"media_resolve", videoAdmin, body)
	f.expect(reply, "")
	var delivery workflow.MediaDelivery
	if json.Unmarshal(reply.Data, &delivery) != nil || delivery.OriginalURL != nil || delivery.URLExpiresAt == "" || !strings.HasPrefix(delivery.URL, "/") {
		t.Fatal("invalid original delivery")
	}
	res, err := http.Get(f.server.URL + delivery.URL)
	if err != nil {
		t.Fatal("video transfer failed")
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != http.StatusOK || !bytes.Equal(data, want) {
		t.Fatal("wrong video bytes")
	}
	if f.post(videoAPI+"media_resolve", "dev:tenant-a:user-b:*", body).Code == 0 {
		t.Fatal("another user received a link")
	}
}

func TestWorkflowProductWorkerProcess(t *testing.T) {
	schema := os.Getenv("WORKFLOW_PRODUCT_SCHEMA")
	if schema == "" {
		t.Skip("child of TestWorkflowProductAcrossProcesses")
	}
	cfg := hostTestConfig(os.Getenv("AINP_TEST_DATABASE_DSN")+" search_path="+schema, os.Getenv("WORKFLOW_PRODUCT_ROOT"))
	enabled, disabled := true, false
	cfg.Database.AutoMigrate = &disabled
	cfg.Redis.Addr = os.Getenv("AINP_TEST_REDIS_ADDR")
	cfg.Jobs.Enabled, cfg.Outbox.Enabled = &enabled, &enabled
	ctx := auth.WithContext(t.Context(), &auth.Context{Authenticated: true, TenantID: "tenant-a", PrincipalID: "user-a", Realm: auth.RealmTenant, Client: "job", RequestID: uuid.NewString()})
	server, err := host.OpenInstalled(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	ids := strings.Split(os.Getenv("WORKFLOW_PRODUCT_RUNS"), ",")
	if os.Getenv("WORKFLOW_PRODUCT_MODE") == "pixels" {
		runImageSizeWorker(t, ctx, server.App, ids)
		return
	}
	for index, id := range ids {
		p := installProductProvider(t, server.App)
		want := 3
		if os.Getenv("WORKFLOW_PRODUCT_MODE") == "agent" {
			useDirectorPrompts(p)
			if index == 1 {
				want = 0
			}
		}
		for attempt := 1; attempt <= 2; attempt++ {
			if err := deliverWorkflowVideo(ctx, server.App, id, attempt); err != nil {
				t.Fatal("product workflow delivery", err)
			}
			p.checkCalls(t, want)
		}
	}
}
