package tests

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/workflowmedia"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/modelruntime"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

// Only the HTTP transport is replaced. Reopen the installed Host in the
// product worker fixture to exercise the persisted target and invocation.
func TestWorkflowImageSizeAcrossProcesses(t *testing.T) {
	f := workflowModelFixture(t)
	token := workflowOwnerToken(t, f)
	grantWorkflowChat(t, f)
	a := f.platform.App
	models := a.ModelResolver.(*modelruntime.Service)
	provider, err := models.CreateProvider(f.ownerCtx, modelruntime.ProviderCreateRequest{
		Code: "pixels", Name: "Pixels", Protocols: []string{aimodel.ProtocolOpenAICompatible}, BaseURL: "https://example.com", Credential: "fixture-only", Status: "enabled"})
	if err != nil {
		t.Fatal(err)
	}
	_, fixtures, _ := generationFixture(t)
	deployment, err := models.CreateDeployment(f.ownerCtx, modelruntime.DeploymentCreateRequest{
		ProviderID: provider.(modelruntime.Provider).ID, Code: "pixels", DisplayName: "Pixels", ModelType: aimodel.ModelTypeImage, RemoteModelID: "doubao-seedream-5-5-261028", Status: "enabled", Capabilities: fixtures["image-b"].Capabilities, Config: map[string]any{"image_profile": "ark"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = models.UpsertAlias(f.ownerCtx, modelruntime.AliasUpsertRequest{Code: "pixels", DeploymentID: deployment.(modelruntime.Deployment).ID}); err != nil {
		t.Fatal(err)
	}
	create := func(code string, args map[string]any) {
		cfg := map[string]any{"waive_confirmation": true, "arguments": args}
		f.expect(f.post(videoAPI+"create", videoAdmin, map[string]any{"code": code, "name": code, "enabled": true, "graph_json": workflowModelGraph("image.generate", cfg)}), "")
	}
	create("bad-pixels", map[string]any{"model_alias": "pixels", "prompt": "sample", "size": "900x900"})
	for _, verb := range []string{"publish", "draft_run", "node_debug"} {
		req := map[string]any{"code": "bad-pixels", "revision": 1}
		if verb == "node_debug" {
			req["node_id"] = "generate"
		}
		f.expect(f.post(videoAPI+verb, videoAdmin, req), "workflow.invalid_graph")
	}
	create("pixels", map[string]any{"model_alias": "pixels", "prompt": "sample", "size": "${$input/size}"})
	var ids []string
	for _, verb := range []string{"draft_run", "node_debug", "run"} {
		if verb == "run" {
			f.expect(f.post(videoAPI+"publish", videoAdmin, map[string]any{"code": "pixels", "revision": 1}), "")
		}
		for _, size := range []string{"1024x1024", "900x900", "1200x1600"} {
			body := map[string]any{"code": "pixels", "input": map[string]any{"size": size}}
			if verb != "run" {
				body["revision"] = 1
			}
			if verb == "node_debug" {
				body["node_id"] = "generate"
			}
			reply := f.post(videoAPI+verb, token, body)
			f.expect(reply, "")
			var run studio.WorkflowRun
			if json.Unmarshal(reply.Data, &run) != nil || run.ID == "" {
				t.Fatal("missing run", verb)
			}
			ids = append(ids, run.ID)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWorkflowProductWorkerProcess$")
	cmd.Env = append(os.Environ(), "WORKFLOW_PRODUCT_SCHEMA="+f.schema, "WORKFLOW_PRODUCT_ROOT="+a.Config.Storage.Local.RootDir, "WORKFLOW_PRODUCT_RUNS="+strings.Join(ids, ","), "WORKFLOW_PRODUCT_MODE=pixels")
	log, err := cmd.CombinedOutput()
	if bytes.Contains(log, []byte("SECRET_MARKER")) {
		t.Fatal("unsafe worker log")
	}
	if err != nil {
		t.Fatalf("worker: %v %s", err, log)
	}
	for i, id := range ids {
		reply := f.post(videoAPI+"node_run_list", videoAdmin, studio.RunRequest{RunID: id})
		f.expect(reply, "")
		if bytes.Contains(reply.Data, []byte("SECRET_MARKER")) {
			t.Fatal("unsafe node snapshot")
		}
		var page struct {
			Items []studio.WorkflowNodeRun `json:"items"`
		}
		if json.Unmarshal(reply.Data, &page) != nil {
			t.Fatal("invalid node page")
		}
		found := false
		for _, row := range page.Items {
			if row.NodeID != "generate" {
				continue
			}
			found = true
			if i%3 == 0 {
				if row.Status != studio.Succeeded || !bytes.Contains(row.OutputJSON, []byte("attachment_id")) {
					t.Fatal("missing output")
				}
				continue
			}
			failure := row.MediaFailure
			if row.Status != studio.Failed || failure == nil || failure.Parameter != "size" || i%3 == 1 && failure.Recommended != "1024x1024" || i%3 == 2 && failure.HTTPStatus != 400 {
				t.Fatal("missing safe cause", i)
			}
		}
		if !found {
			t.Fatal("missing node")
		}
	}
	var ledger []modelruntime.ModelInvocation
	if err := tenant.GuardedDB(a.DB).WithContext(f.ownerCtx).Where("model_alias=?", "pixels").Find(&ledger).Error; err != nil || len(ledger) != 6 {
		t.Fatal("wrong invocation count", len(ledger), err)
	}
	for _, row := range ledger {
		data, _ := json.Marshal(row)
		if bytes.Contains(data, []byte("SECRET_MARKER")) || row.Status == "failed" && !bytes.Contains(row.MediaFailure, []byte("InvalidParameter")) {
			t.Fatal("unsafe or incomplete invocation")
		}
	}
}

func runImageSizeWorker(t *testing.T, ctx context.Context, a *app.App, ids []string) {
	calls := 0
	client := imageHTTPClient(func(r *http.Request) (*http.Response, error) {
		calls++
		var wire map[string]any
		if json.NewDecoder(r.Body).Decode(&wire) != nil || wire["quality"] != nil || wire["aspect_ratio"] != nil {
			t.Fatal("invalid image wire request")
		}
		switch wire["size"] {
		case "1024x1024":
			return videoJSONResponse(r, `{"data":[{"b64_json":"`+base64.StdEncoding.EncodeToString(batchPNG(t, 1))+`"}]}`), nil
		case "1200x1600":
			resp := videoJSONResponse(r, `{"error":{"code":"InvalidParameter","param":"size","message":"SECRET_MARKER"}}`)
			resp.StatusCode = 400
			return resp, nil
		default:
			t.Fatal("invalid size reached provider")
			return nil, nil
		}
	})
	adapters := aimodelruntime.NewImageAdapterRegistry()
	if err := adapters.Register(aimodel.ProtocolOpenAICompatible, aimodelruntime.NewOpenAICompatibleImageAdapter(client)); err != nil {
		t.Fatal(err)
	}
	svc := modelruntime.NewInvocationService(a.DB, a.ModelResolver, a.Outbox.Writer)
	svc.SetImageAdapters(adapters)
	a.WorkflowMedia.(*workflowmedia.Service).Image = modelruntime.ImageRuntime{Invocations: svc}
	for i, id := range ids {
		before := calls
		err := deliverWorkflowVideo(ctx, a, id, 1)
		if (err == nil) != (i%3 == 0) {
			t.Fatal("unexpected generation status", i, err)
		}
		want := 1
		if i%3 == 1 {
			want = 0
		}
		if calls-before != want {
			t.Fatal("incorrect paid call count")
		}
	}
}
