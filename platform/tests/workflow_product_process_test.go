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
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/workflowmedia"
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
	f := workflowModelFixture(t)
	token := workflowOwnerToken(t, f)
	grantWorkflowChat(t, f)
	a := f.platform.App
	p := installProductProvider(t, a)
	save := func(name string) workflow.MediaRef {
		t.Helper()
		id, revision, err := a.CreateGeneratedImage(f.ownerCtx, uuid.NewString(), name, "image/png", productFile(t, name))
		if err != nil {
			t.Fatal(err)
		}
		return workflow.MediaRef{AttachmentID: id, Revision: revision, MediaType: "image", MIME: "image/png"}
	}
	input := productStory(t, save("product.png"), save("detail.png"))
	const code = "product-story"
	graph := json.RawMessage(productFile(t, "graph.json"))
	f.expect(f.post(videoAPI+"create", videoAdmin, map[string]any{"code": code, "name": "商品分镜", "enabled": true, "graph_json": graph}), "")
	var ids []string
	for _, verb := range []string{"draft_run", "node_debug", "run"} {
		body := map[string]any{"code": code, "input": input}
		if verb == "run" {
			f.expect(f.post(videoAPI+"publish", videoAdmin, map[string]any{"code": code, "revision": 1}), "")
		} else {
			body["revision"] = 1
		}
		if verb == "node_debug" {
			body["node_id"] = "loop"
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
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatal("isolated product worker", err)
	}
	for i, id := range ids {
		reply := f.post(videoAPI+"run_get", videoAdmin, studio.RunRequest{RunID: id})
		f.expect(reply, "")
		var run studio.WorkflowRun
		if json.Unmarshal(reply.Data, &run) != nil || run.Status != studio.Succeeded || len(run.VideoTasks) != 3 || workflow.CheckMediaSnapshot(reply.Data) != nil || bytes.Contains(reply.Data, []byte("provider_task_id")) {
			t.Fatal("incomplete or unsafe run history", i, run.Status)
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
	for _, id := range strings.Split(os.Getenv("WORKFLOW_PRODUCT_RUNS"), ",") {
		p := installProductProvider(t, server.App)
		for attempt := 1; attempt <= 2; attempt++ {
			if err := deliverWorkflowVideo(ctx, server.App, id, attempt); err != nil {
				t.Fatal("product workflow delivery", err)
			}
			p.checkCalls(t, 3)
		}
	}
}
