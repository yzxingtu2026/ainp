package tests

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/workflowgraph"
	"github.com/yzxingtu2026/ainp/platform/framework/idempotency"
	wf "github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/conversation"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/navigation"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

// Read the embedded example through the same authorization and result budget as the assistant.
func workflowHelpExample(t *testing.T, a *app.App) json.RawMessage {
	t.Helper()
	if err := workflow.Register(a); err != nil {
		t.Fatal(err)
	}
	if err := a.PageHelp.ValidateMenus(a.Menus); err != nil {
		t.Fatal(err)
	}
	slot := navigation.NewHelp(a.Menus, a.PageHelp)
	result, err := slot.Execute(workflowActor("tenant-a", "workflow.list"), aitool.LoadedTool{}, json.RawMessage(`{"menu_id":"ai.workflows","use_case":"创建与编辑工作流草稿"}`))
	if err != nil || result.Status != "completed" {
		t.Fatalf("help unavailable: %+v %v", result, err)
	}
	aitool.SanitizeResult(result, aitool.DefaultResultBudgetBytes)
	if result.Truncated {
		t.Fatalf("help truncated: %+v", result.Truncation)
	}
	rendered, err := aitool.RenderResult(result)
	if err != nil {
		t.Fatal(err)
	}
	for _, term := range []string{"sandbox.nodes", "sandbox.actions", "workflow.script_execute", "在线运行器", "from ainp_io import arguments", "require('ainp_io')", "8 KiB", "output_schema"} {
		if !strings.Contains(rendered, term) {
			t.Fatalf("missing sandbox guidance in model projection: %s", term)
		}
	}
	_, block, found := strings.Cut(rendered, "```json")
	example, _, closed := strings.Cut(block, "```")
	if !found || !closed || !json.Valid([]byte(example)) {
		t.Fatal("missing or invalid apply example in model projection")
	}
	apply, err := (&aitool.ActionProvider{Actions: a.Actions}).Get(t.Context(), "action:workflow.apply")
	if err != nil {
		t.Fatal(err)
	}
	if err := aitool.ValidateArguments(apply.InputSchema, json.RawMessage(example)); err != nil {
		t.Fatal(err)
	}
	_, _, a.WorkflowMedia = generationFixture(t)
	models := workflowChatFixture{"chat": workflowChatModel(aimodel.ProtocolOpenAI)}
	a.WorkflowAgent = conversation.NewAgentRuntimeService(nil, nil, nil, nil, conversation.NewContextCompactionService(nil, nil, models), nil, nil, nil)
	return json.RawMessage(example)
}

func TestWorkflowPageHelpRecipe(t *testing.T) {
	a := app.New(nil, nil, nil, nil)
	example := workflowHelpExample(t, a)
	edit, err := draftBatch(t, emptyDraft(), string(example))
	if err != nil {
		t.Fatal(err)
	}
	ctx := workflowActor("tenant-a", "*")
	if _, err := workflowgraph.Compile(ctx, edit.Graph, a.WorkflowNodes, nil, nil); err != nil {
		t.Fatal(err)
	}
	nodes := map[string]wf.Node{}
	for _, n := range edit.Graph.Nodes {
		nodes[n.ID] = n
		if wf.IsMediaNode(n) {
			if err := a.WorkflowMedia.Validate(ctx, n); err != nil {
				t.Fatalf("%s: %v", n.ID, err)
			}
		}
	}
	director, err := wf.ReadAgent(nodes["director"])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.WorkflowAgent.ValidateWorkflowAgent(ctx, director); err != nil {
		t.Fatal(err)
	}
	outputs := wf.Outputs{}
	arguments := func(id string) json.RawMessage {
		t.Helper()
		raw, err := wf.Arguments(nodes[id], json.RawMessage(`{"idea":"coffee"}`), outputs)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	request, err := director.Request(arguments("director"))
	if err != nil || request.Message != "coffee" || director.OutputMode != wf.AgentStructured {
		t.Fatalf("agent input or output mode: %+v %v", request, err)
	}
	script, err := director.ParseOutput(`{"image_prompt":"cup","video_prompt":"zoom out"}`)
	if err != nil {
		t.Fatal(err)
	}
	outputs["director"] = `{"structured":` + string(script) + `}`
	var image, video wf.MediaArguments
	if err := json.Unmarshal(arguments("draw"), &image); err != nil || image.Prompt != "cup" {
		t.Fatalf("image arguments: %+v %v", image, err)
	}
	outputs["draw"] = `{"media":{"attachment_id":"` + mediaID + `","media_type":"image","revision":"` + strings.Repeat("a", 64) + `"}}`
	if err := json.Unmarshal(arguments("promo_video"), &video); err != nil || video.Prompt != "zoom out" ||
		len(video.References) != 1 || video.References[0].Role != "first_frame" || video.References[0].AttachmentID != mediaID {
		t.Fatalf("video arguments: %+v %v", video, err)
	}
	outputs["promo_video"] = `{"media":{"media_type":"video"}}`
	if got := string(arguments("finish")); got != `{"clip":{"media_type":"video"}}` {
		t.Fatalf("unexpected output: %s", got)
	}
}

func TestWorkflowPageHelpEditExisting(t *testing.T) {
	a := app.New(nil, nil, nil, nil)
	var req studio.ApplyRequest
	if err := json.Unmarshal(workflowHelpExample(t, a), &req); err != nil {
		t.Fatal(err)
	}
	original, err := draftBatch(t, emptyDraft(), `{"operations":[
		{"op":"add_node","alias":"start","type":"trigger.manual"},
		{"op":"add_node","alias":"promo_video","type":"video.generate","name":"Existing video",
		 "config":{"waive_confirmation":true,"arguments":{"model_alias":"video-default","prompt":"original","ratio":"16:9"}}},
		{"op":"connect","from":"start","to":"promo_video"}
	]}`)
	if err != nil {
		t.Fatal(err)
	}
	// Reuse both original nodes and remove the text-only ratio before adding a first frame.
	ops := []studio.DraftOperation{
		{Op: "disconnect", From: "start", To: "promo_video"},
		{Op: "update_node", Node: "promo_video", Patch: &studio.DraftPatch{Unset: []string{"/arguments/ratio"}}},
	}
	for _, op := range req.Operations {
		if op.Op == "add_node" && (op.Alias == "start" || op.Alias == "promo_video") {
			continue
		}
		ops = append(ops, op)
	}
	req.Operations = ops
	edited, err := studio.EditDraft(original.Graph, req, a.WorkflowNodes, nil, "zh-CN")
	if err != nil {
		t.Fatal(err)
	}
	video := edited.Graph.Nodes[1]
	if video.ID != "promo_video" || video.Name != "Existing video" || edited.Summary.Added != 3 || edited.Summary.Disconnected != 1 {
		t.Fatalf("original nodes were not preserved: %+v", edited.Summary)
	}
	ctx := workflowActor("tenant-a", "*")
	if err := a.WorkflowMedia.Validate(ctx, video); err != nil {
		t.Fatal(err)
	}
	if _, err := workflowgraph.Compile(ctx, edited.Graph, a.WorkflowNodes, nil, nil); err != nil {
		t.Fatal(err)
	}
}

func TestWorkflowPageHelpApplyStorage(t *testing.T) {
	db := openConversationDocumentTestDB(t)
	if err := db.AutoMigrate(&studio.Workflow{}, &studio.WorkflowVersion{}, &studio.WorkflowTrigger{}); err != nil {
		t.Fatal(err)
	}
	if err := idempotency.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	a := app.New(nil, db, nil, nil)
	example := workflowHelpExample(t, a)
	ctx := workflowActor("tenant-a", "*")
	call := func(id string, body json.RawMessage) any {
		t.Helper()
		auth.MustFromContext(ctx).IdempotencyKey = "help-" + id
		out, err := a.Actions.Invoke(ctx, "workflow."+id, body)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		return out
	}
	auth.MustFromContext(ctx).Client = "agent"
	created := call("create", json.RawMessage(`{"code":"video_test","name":"一句话生成视频"}`)).(studio.DraftCreated)
	if created.Revision != 1 {
		t.Fatalf("unexpected initial revision: %d", created.Revision)
	}
	inspect := func() studio.InspectResult {
		raw, err := json.Marshal(call("inspect", json.RawMessage(`{"code":"video_test","view":"outline"}`)))
		if err != nil {
			t.Fatal(err)
		}
		var result studio.InspectResult
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	before := inspect()
	preview := call("apply", example).(studio.ApplyResult)
	if !preview.DryRun || !preview.Preflight.Valid || preview.Revision != before.Revision || !reflect.DeepEqual(before, inspect()) {
		t.Fatalf("invalid preview or changed draft: %+v", preview)
	}
	var req map[string]json.RawMessage
	if err := json.Unmarshal(example, &req); err != nil {
		t.Fatal(err)
	}
	req["dry_run"] = json.RawMessage("false")
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	saved := call("apply", body).(studio.ApplyResult)
	after := inspect()
	if saved.DryRun || !saved.Preflight.Valid || saved.Revision != before.Revision+1 || after.Revision != saved.Revision || after.NodeCount != 5 || after.EdgeCount != 4 {
		t.Fatalf("invalid saved draft: %+v %+v", saved, after)
	}
	report := call("validate", json.RawMessage(`{"code":"video_test","revision":2,"mode":"draft"}`)).(studio.ValidationResult)
	if !report.Valid || len(report.Warnings) != 0 || len(report.Deferred) == 0 {
		t.Fatalf("draft validation: %+v", report)
	}
}
