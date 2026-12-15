package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	einomodel "github.com/yzxingtu2026/ainp/platform/framework/einoadapter/model"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/workflowgraph"
	"github.com/yzxingtu2026/ainp/platform/framework/status"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/conversation"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/modelruntime"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/tooling"
	"github.com/yzxingtu2026/ainp/platform/modules/system/model"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

const productBrief = "为日出纹样咖啡杯创作晨间短片"
const productAnalysis = "浅青杯身与橙色日出纹样，突出晨光和釉色"
const productCopy = "一杯晨光，从杯沿亮起"

func useDirectorPrompts(p *productProvider) {
	p.imagePrompts = [3]string{"晨光中的咖啡杯", "杯口升起热气", "杯身纹理特写"}
	p.videoPrompts = [3]string{"镜头推进", "缓慢环绕", "平稳拉远"}
	for i := range p.story.Shots {
		p.story.Shots[i].Photos = nil
	}
}

type productChat struct {
	server         *httptest.Server
	calls          atomic.Int32
	beforeTool     func() error
	directorAnswer string
	toolID         string
}

// Only the provider is substituted. The installed worker still performs the tool
// authorization, image resolution, Eino turn, invocation recording and checkpoint.
func serveProductChat(t *testing.T) *productChat {
	t.Helper()
	model := &productChat{directorAnswer: directorScenes, toolID: "action:system.attachment_policy_get"}
	model.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		var body struct {
			Messages []struct {
				Role    string
				Content json.RawMessage
			}
			Tools []json.RawMessage
		}
		if err != nil || json.Unmarshal(raw, &body) != nil || len(body.Messages) == 0 || r.URL.Path != "/v1/chat/completions" {
			http.Error(w, "unexpected model request", 400)
			return
		}
		model.calls.Add(1)
		last := body.Messages[len(body.Messages)-1]
		reason := "stop"
		delta := map[string]any{"role": "assistant"}
		switch {
		case len(body.Tools) > 0 && last.Role == "tool":
			delta["content"] = productAnalysis
		case len(body.Tools) > 0 && bytes.Contains(last.Content, []byte(productBrief)) && bytes.Contains(last.Content, []byte("image_url")):
			if model.beforeTool != nil {
				if err := model.beforeTool(); err != nil {
					t.Errorf("fixture intervention: %v", err)
					http.Error(w, "fixture intervention", 500)
					return
				}
			}
			reason = "tool_calls"
			args, _ := json.Marshal(map[string]any{"tool_id": model.toolID, "arguments": map[string]any{}})
			delta["tool_calls"] = []any{map[string]any{"index": 0, "id": "policy", "type": "function",
				"function": map[string]string{"name": tooling.ModelToolName(tooling.ActionCallToolID), "arguments": string(args)}}}
		case bytes.Contains(last.Content, []byte(productAnalysis)):
			delta["content"] = productCopy
		case bytes.Contains(last.Content, []byte(productCopy)):
			delta["content"] = model.directorAnswer
		default:
			http.Error(w, "unexpected turn", 400)
			return
		}
		chunk := map[string]any{"id": "product", "object": "chat.completion.chunk", "choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": reason}}}
		if last.Role == "tool" {
			chunk["usage"] = map[string]int{"prompt_tokens": 19, "completion_tokens": 7, "total_tokens": 26}
		}
		data, _ := json.Marshal(chunk)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", data)
	}))
	t.Cleanup(model.server.Close)
	return model
}

func checkProductAgentHistory(t *testing.T, f *sandboxExecFixture, id string, debug bool) {
	t.Helper()
	load := func(token string) []studio.WorkflowNodeRun {
		reply := f.post(videoAPI+"node_run_list", token, map[string]any{"run_id": id, "page_size": 100})
		f.expect(reply, "")
		var page struct{ Items []studio.WorkflowNodeRun }
		if json.Unmarshal(reply.Data, &page) != nil {
			t.Fatal("invalid node history")
		}
		return page.Items
	}
	for _, row := range load("dev:tenant-a:user-b:*") {
		if row.Agent != nil {
			t.Fatal("foreign agent run exposed")
		}
	}
	count := 0
	reader := f.platform.App.WorkflowAgent.(workflow.AgentHistoryReader)
	for _, row := range load(videoAdmin) {
		if row.Agent == nil {
			continue
		}
		count++
		record := row.Agent
		var output workflow.AgentOutput
		if json.Unmarshal(row.OutputJSON, &output) != nil || output.AgentRunID != record.ID || row.RunID != id || record.Status != "completed" {
			t.Fatal("wrong association")
		}
		if len(output.Usage) != 0 {
			t.Fatal("partial ledger presented as complete")
		}
		actor := *auth.MustFromContext(f.ownerCtx)
		actor.Permissions = nil
		projected, err := reader.WorkflowAgentHistory(auth.WithContext(t.Context(), &actor), id, []string{row.ID})
		if err != nil || projected[row.ID] == nil {
			t.Fatal("missing owner projection", err)
		}
		for _, m := range projected[row.ID].Models {
			if m.Alias != "" {
				t.Fatal("unauthorized alias")
			}
		}
		want := 1
		if row.NodeID == "analysis" {
			want = 2
			if len(record.Steps) != 3 || record.Steps[1].ToolID != "action:system.attachment_policy_get" || record.Steps[1].Status != "completed" {
				t.Fatal("missing authorized tool")
			}
		}
		if len(record.Models) != want {
			t.Fatalf("node %s has %d model records", row.NodeID, len(record.Models))
		}
		for i, call := range record.Models {
			if row.NodeID == "analysis" && i == 1 {
				if call.InputTokens == nil || *call.InputTokens != 19 || call.OutputTokens == nil || *call.OutputTokens != 7 {
					t.Fatal("reported tokens missing")
				}
			} else if call.InputTokens != nil || call.OutputTokens != nil {
				t.Fatal("unreported tokens set")
			}
			if call.Alias != "fake-chat" || call.CostUSD != nil {
				t.Fatal("incorrect model meter")
			}
		}
		raw, _ := json.Marshal(record)
		for _, secret := range []string{"arguments", "input_summary", "provider_id", "data:image", productCopy, productBrief} {
			if bytes.Contains(raw, []byte(secret)) {
				t.Fatal("non-public history field")
			}
		}
	}
	if debug && count != 1 || !debug && count != 3 {
		t.Fatal("missing agent history", count)
	}
}

// Intervene after admission, with the model response still in flight. This
// exercises the worker boundary before it can start the next paid operation.
func TestWorkflowProductAgentStops(t *testing.T) {
	for _, fault := range []string{"invalid-output", "attachment-revoked", "tool-revoked", "model-disabled", "cancel"} {
		t.Run(fault, func(t *testing.T) {
			f := workflowModelFixture(t)
			token := workflowOwnerToken(t, f)
			grantWorkflowChat(t, f)
			chat := configureProductAgents(t, f)
			photo := saveProductPhoto(t, f, "product.png")
			code := "product-stops"
			p := installProductProvider(t, f.platform.App)
			useDirectorPrompts(p)
			graph := productFile(t, "agent-graph.json")
			if fault == "tool-revoked" {
				chat.toolID = "action:system.role_list"
				graph = bytes.ReplaceAll(graph, []byte("action:system.attachment_policy_get"), []byte(chat.toolID))
			}
			f.expect(f.post(videoAPI+"create", videoAdmin, map[string]any{"code": code, "name": code, "graph_json": json.RawMessage(graph)}), "")
			start := f.post(videoAPI+"draft_run", token, map[string]any{"code": code, "revision": 1, "input": map[string]any{"photos": []workflow.MediaRef{photo}, "brief": productBrief}})
			f.expect(start, "")
			var run studio.WorkflowRun
			if json.Unmarshal(start.Data, &run) != nil || run.ID == "" {
				t.Fatal("missing run")
			}
			wantCalls := 1
			wantStatus := studio.Failed
			switch fault {
			case "invalid-output":
				chat.directorAnswer = `{"scenes":"wrong"}`
				wantCalls = 4
			case "attachment-revoked":
				chat.beforeTool = func() error {
					return f.fresh().Model(&model.Attachment{}).Where("id=?", photo.AttachmentID).Update("status", status.AttachmentDeleted).Error
				}
			case "tool-revoked":
				chat.beforeTool = func() error {
					return f.fresh().Where("role_id=? AND permission=?", "run-role", "system.role_list").Delete(&model.RolePermission{}).Error
				}
			case "model-disabled":
				chat.beforeTool = func() error {
					return f.fresh().Model(&modelruntime.Deployment{}).Where("code=?", "test-chat").Update("status", "disabled").Error
				}
			case "cancel":
				wantStatus = studio.Cancelled
				chat.beforeTool = func() error {
					if f.post(videoAPI+"run_cancel", videoAdmin, studio.RunRequest{RunID: run.ID}).Code != 0 {
						return errors.New("cancel failed")
					}
					return nil
				}
			}
			for attempt := 1; attempt <= 2; attempt++ {
				if deliverWorkflowVideo(f.ownerCtx, f.platform.App, run.ID, attempt) == nil {
					t.Fatal("unexpected success")
				}
				p.checkCalls(t, 0)
				if int(chat.calls.Load()) != wantCalls {
					t.Fatalf("model calls %d want %d", chat.calls.Load(), wantCalls)
				}
			}
			reply := f.post(videoAPI+"run_get", videoAdmin, studio.RunRequest{RunID: run.ID})
			f.expect(reply, "")
			if json.Unmarshal(reply.Data, &run) != nil || run.Status != wantStatus || len(run.VideoTasks) != 0 {
				t.Fatal("incorrect workflow termination")
			}
			var agents []conversation.AgentRun
			if err := f.fresh().Where("workflow_run_id=?", run.ID).Find(&agents).Error; err != nil || len(agents) == 0 {
				t.Fatal("missing agent termination", err)
			}
			ids := make([]string, 0, len(agents))
			for _, a := range agents {
				if a.Status == "running" || fault == "cancel" && a.Status != "cancelled" {
					t.Fatal("unterminated agent", a.Status)
				}
				ids = append(ids, a.ID)
			}
			wantTools := int64(0)
			if fault == "invalid-output" || fault == "model-disabled" {
				wantTools = 1
			}
			var toolCalls int64
			if err := f.fresh().Model(&tooling.ToolInvocation{}).Where("agent_run_id IN ?", ids).Count(&toolCalls).Error; err != nil || toolCalls != wantTools {
				t.Fatalf("tool ledger %d want %d (%v)", toolCalls, wantTools, err)
			}

		})
	}
}

// The offline graph uses the loopback provider, the Eino adapter and a read-only
// tool double. The process fixture exercises the real tool scope and database.
type productAgentGraph struct {
	*productExecutor
	model  einoadapter.RuntimeModel
	images *modelruntime.InvocationService
	tools  int
}

func (e *productAgentGraph) ExecuteNode(ctx context.Context, n workflow.Node, parents workflow.Outputs) (json.RawMessage, error) {
	if n.Type != "agent" {
		return e.productExecutor.ExecuteNode(ctx, n, parents)
	}
	config, err := workflow.ReadAgent(n)
	if err != nil {
		return nil, err
	}
	raw, err := workflow.Arguments(n, e.input, parents, nil)
	if err != nil {
		return nil, err
	}
	req, err := config.Request(raw)
	if err != nil {
		return nil, err
	}
	request := req.ModelRequest("", "fake-chat", config.ChatOptions, 4096, n.ID)
	release, err := e.images.ResolveRequestImages(ctx, &request)
	if err != nil {
		return nil, err
	}
	defer release()
	const policyTool = "action:system.attachment_policy_get"
	var tools []aimodelruntime.ToolDefinition
	if n.ID == "analysis" {
		if len(config.Tools) != 1 || config.Tools[0] != policyTool {
			return nil, errors.New("policy tool missing")
		}
		tools = []aimodelruntime.ToolDefinition{{Name: tooling.ModelToolName(tooling.ActionCallToolID), Parameters: json.RawMessage(`{"type":"object"}`)}}
	}
	var answer string
	err = einoadapter.RunTurnLoop(ctx, func(ctx context.Context) (bool, error) {
		var requested bool
		_, err := einoadapter.RunAgentTurn(ctx, e.model, request, tools, einoadapter.MiddlewareConfig{ContextWindowTokens: 32000}, einoadapter.TurnCallbacks{
			AfterModel: func(_ context.Context, resp aimodelruntime.GenerateResponse) error {
				for _, item := range resp.Output {
					switch item.Type {
					case aimodelruntime.PartOutputText:
						answer = item.Text
					case aimodelruntime.PartToolCall:
						requested = true
						request.Messages = append(request.Messages, aimodelruntime.Message{Role: "assistant", Content: []aimodelruntime.ContentPart{{Type: item.Type, ToolName: item.ToolName, ToolCallID: item.ToolCallID, Arguments: item.Arguments}}})
					}
				}
				return nil
			},
			ExecuteTool: func(_ context.Context, call aimodelruntime.OutputItem) error {
				target, _, wrapped := tooling.UnwrapActionCall(call.ToolName, call.Arguments)
				if !wrapped || len(tools) == 0 || target != policyTool || e.tools != 0 {
					return errors.New("unexpected tool call")
				}
				e.tools++
				request.Messages = append(request.Messages, aimodelruntime.Message{Role: "tool", Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartToolResult, ToolCallID: call.ToolCallID, Result: json.RawMessage(`{"allowed":["image/png"]}`)}}})
				return nil
			},
		})
		return requested, err
	})
	if err != nil {
		return nil, err
	}
	structured, err := config.ParseOutput(answer)
	if err != nil {
		return nil, err
	}
	return json.Marshal(workflow.AgentOutput{Text: answer, Structured: structured})
}

func TestWorkflowProductAgentGraph(t *testing.T) {
	_, registry := storyboardAgent(t)
	graph, err := workflow.LoadGraph(productFile(t, "agent-graph.json"), registry)
	if err != nil {
		t.Fatal(err)
	}
	for _, valid := range []bool{true, false} {
		ctx, svc, p := productService(t)
		ref := p.story.Shots[0].Photos[0]
		useDirectorPrompts(p)
		images, _ := productStorage(t, svc)
		input, err := graph.PrepareInputWithMedia(ctx, []byte(mustJSON(map[string]any{"photos": []workflow.MediaRef{ref}, "brief": productBrief})), func(ctx context.Context, id string) (workflow.MediaInfo, error) {
			m, err := svc.LookupMedia(ctx, id)
			return workflow.MediaInfo{MediaRef: m, Size: int64(len(images[id]))}, err
		})
		if err != nil {
			t.Fatal(err)
		}
		chat := serveProductChat(t)
		resolved := workflowChatModel(aimodel.ProtocolOpenAICompatible, aimodel.FeatureVision, aimodel.FeatureToolCalling)
		resolved.BaseURL = chat.server.URL
		resolved.Capabilities.InputModalities = append(resolved.Capabilities.InputModalities, aimodel.ModalityImage)
		recorder := new(invocationRecorderFake)
		model, err := (einomodel.Factory{Recorder: recorder}).New(ctx, einoadapter.ChatModelConfig{ModelAlias: "fake-chat", Model: resolved})
		if err != nil {
			t.Fatal(err)
		}
		invocations := modelruntime.NewInvocationService(nil, nil, nil)
		invocations.SetAssetResolver(svc.Assets)
		executor := productAgentGraph{productExecutor: &productExecutor{iterationExecutor: iterationExecutor{input: input}, svc: svc}, model: model.(einoadapter.RuntimeModel), images: invocations}
		if !valid {
			chat.directorAnswer = `{"scenes":"unexpected"}`
		}
		program, err := workflowgraph.Compile(ctx, graph, registry, &executor, nil)
		if err != nil {
			t.Fatal(err)
		}
		outputs, err := program.Run(ctx, "")
		if chat.calls.Load() != 4 || executor.tools != 1 {
			t.Fatalf("chat=%d tool=%d err=%v", chat.calls.Load(), executor.tools, err)
		}
		if len(recorder.results) != 4 || recorder.results[1].Usage == nil || recorder.results[1].Usage.InputTokens == nil || *recorder.results[1].Usage.InputTokens != 19 || recorder.results[1].Usage.OutputTokens == nil || *recorder.results[1].Usage.OutputTokens != 7 {
			t.Fatal("reported usage mismatch")
		}
		for _, i := range []int{0, 2, 3} {
			if recorder.results[i].Usage != nil {
				t.Fatal("missing meter reported")
			}
		}
		if !valid {
			if err == nil || !strings.Contains(err.Error(), "structured") {
				t.Fatal("invalid output accepted", err)
			}
			p.checkCalls(t, 0)
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		p.checkCalls(t, 3)
		result, err := graph.RunOutput(outputs)
		if err != nil {
			t.Fatal(err)
		}
		p.checkResult(t, result)
	}
}
