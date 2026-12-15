package tests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	einomodel "github.com/yzxingtu2026/ainp/platform/framework/einoadapter/model"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/conversation"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/tooling"
)

func agentNode(t *testing.T, raw string) workflow.Node {
	t.Helper()
	n := workflow.Node{ID: "agent", Type: "agent"}
	if err := json.Unmarshal([]byte(raw), &n.Config); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestWorkflowAgentModesAndDeadlines(t *testing.T) {
	registry := workflow.NewRuntimeRegistry()
	if err := workflow.RegisterBuiltins(registry); err != nil {
		t.Fatal(err)
	}
	for _, n := range registry.List() {
		if n.ID == "agent" && (n.Title != "智能体" || strings.Count(string(n.ConfigSchema), "x-ainp-multiline") != 2) {
			t.Fatal("agent editor schema", string(n.ConfigSchema))
		}
	}
	for _, raw := range []string{
		`{"mode":"custom","agent_code":"old","agent_version":1}`,
		`{"mode":"reference","agent_code":"old","agent_version":1,"tools":[]}`,
		`{"mode":"reference","agent_code":"old","agent_version":1,"arguments":{"model_alias":"a"}}`,
		`{"agent_code":"old","agent_version":1,"timeout_seconds":601}`,
		`{"mode":"custom","mapping":{"system_prompt":"$input/text"}}`,
		`{"mode":"custom","system_prompt":"${$item}"}`,
		`{"mode":"custom","arguments":{"model_alias":"prefix-${$input/name}"}}`,
		`{"mode":"reference","agent_version":1}`,
		`{"mode":"custom","timeout_seconds":0}`,
	} {
		if err := registry.ValidateConfig("agent", agentNode(t, raw).Config); err == nil {
			t.Errorf("invalid agent accepted: %s", raw)
		}
	}
	now := time.Now()
	for _, tc := range []struct {
		config  string
		seconds int
	}{
		{`{"agent_code":"old","agent_version":2}`, 120},
		{`{"agent_code":"old","agent_version":2,"timeout_seconds":600}`, 600},
		{`{"mode":"reference","agent_code":"old","agent_version":2}`, 0},
		{`{"mode":"custom","timeout_seconds":901}`, 901},
		{`{"mode":"custom"}`, 0},
	} {
		n := agentNode(t, tc.config)
		if err := registry.ValidateConfig("agent", n.Config); err != nil {
			t.Fatal(err)
		}
		cfg, err := workflow.ReadAgent(n)
		if err != nil {
			t.Fatal(err)
		}
		start := now.Add(-601 * time.Second)
		ctx, cancel := cfg.Context(context.Background(), start)
		deadline, limited := ctx.Deadline()
		if limited != (tc.seconds != 0) || limited && !deadline.Equal(start.Add(time.Duration(tc.seconds)*time.Second)) {
			t.Fatal("incorrect timeout", tc)
		}
		if tc.seconds == 0 {
			if ctx.Err() != nil || !workflow.ToolExpiry(ctx, start).After(now) {
				t.Fatal("implicit 120/600 second limit")
			}
			parent, stop := context.WithDeadline(context.Background(), now.Add(time.Hour))
			child, release := cfg.Context(parent, start)
			if d, ok := child.Deadline(); !ok || !d.Equal(now.Add(time.Hour)) || workflow.ToolExpiry(child, now.Add(55*time.Minute)) != d {
				t.Fatal("lost job deadline")
			}
			stop()
			if !errors.Is(child.Err(), context.Canceled) {
				t.Fatal("cancellation not inherited")
			}
			release()
		}
		cancel()
	}
}

func TestWorkflowAgentTaskIsolation(t *testing.T) {
	for _, tc := range []struct {
		config, input, want string
		item                *workflow.ItemScope
	}{
		{`{"mode":"custom","system_prompt":"first\n\nlast\n","arguments":{"model_alias":"chat","message":"A\n${$item/name}: ${$index}"}}`, "", "A\n商品: 3", &workflow.ItemScope{Item: json.RawMessage(`{"name":"商品"}`), Index: 3}},
		{`{"agent_code":"old","agent_version":1,"system_prompt":"more","message_template":"Task: {{message}}","mapping":{"message":"$input/data"}}`, `{"data":"${$input/secret}\n{{message}}"}`, "Task: ${$input/secret}\n{{message}}", nil},
		{`{"mode":"custom","mapping":{"model_alias":"$input/alias","message":"$input/data"}}`, `{"alias":"chat","data":{"value":9007199254740993}}`, `{"value":9007199254740993}`, nil},
	} {
		n := agentNode(t, tc.config)
		cfg, err := workflow.ReadAgent(n)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := workflow.Arguments(n, json.RawMessage(tc.input), nil, tc.item)
		if err != nil {
			t.Fatal(err)
		}
		req, err := cfg.Request(raw)
		if err != nil || req.Message != tc.want {
			t.Fatal(req.Message, err)
		}
		model := req.ModelRequest("contract\n\ntenant", "chat", cfg.ChatOptions, 100, "run")
		if !strings.HasPrefix(model.Instructions, "contract\n\ntenant") || !strings.HasSuffix(model.Instructions, cfg.SystemPrompt) || strings.Contains(model.Instructions, tc.want) || len(model.Messages) != 1 || model.Messages[0].Role != "user" || model.Messages[0].Content[0].Text != tc.want {
			t.Fatal("untrusted data entered instructions or prompt order changed")
		}
	}
}

type workflowChatFixture generationModels

func (m workflowChatFixture) Resolve(ctx context.Context, alias string, r aimodel.CapabilityRequirements) (*aimodel.ResolvedModel, error) {
	return generationModels(m).Resolve(ctx, alias, r)
}
func (m workflowChatFixture) WorkflowChatModels(ctx context.Context) ([]aimodelruntime.ChatModelOption, error) {
	var out []aimodelruntime.ChatModelOption
	for alias, model := range m {
		if option, err := aimodelruntime.ProjectChat(model); err == nil {
			option.Alias = alias
			out = append(out, option)
		}
	}
	return out, nil
}
func workflowChatModel(protocol string, features ...aimodel.Feature) *aimodel.ResolvedModel {
	return &aimodel.ResolvedModel{ModelType: aimodel.ModelTypeChat, Protocol: protocol, RemoteModelID: "fixture", Credential: "fixture", Limits: aimodel.Limits{ContextWindow: 32000, MaxOutputTokens: 4096}, Capabilities: aimodel.Capabilities{InputModalities: []aimodel.Modality{aimodel.ModalityText}, OutputModalities: []aimodel.Modality{aimodel.ModalityText}, Features: append([]aimodel.Feature{aimodel.FeatureStreaming}, features...)}}
}

type workflowReadSlot struct {
	*fakeRuntimeSlot
	ask bool
}

func (s workflowReadSlot) Definition() aitool.Definition {
	d := s.fakeRuntimeSlot.Definition()
	d.RequiresConfirmation = s.ask
	d.PermissionRefs = []string{"test.lookup"}
	return d
}
func (s workflowReadSlot) Metadata() aitool.RuntimeMetadata {
	m := s.fakeRuntimeSlot.Metadata()
	m.MaxCallsPerRun = 0
	return m
}

func TestWorkflowAgentPermissionAndCapabilities(t *testing.T) {
	ctx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, TenantID: "tenant-a", Realm: auth.RealmTenant, PrincipalID: "owner", Permissions: []string{aimodelruntime.AliasPermission, "test.lookup"}})
	models := workflowChatFixture{"simple": workflowChatModel(aimodel.ProtocolOpenAI), "full": workflowChatModel(aimodel.ProtocolAnthropic, aimodel.FeatureToolCalling, aimodel.FeatureReasoning)}
	registry := aitool.NewRegistry()
	for _, id := range []string{"lookup", "confirm", "hidden"} {
		if err := registry.RegisterSlot(workflowReadSlot{&fakeRuntimeSlot{id: "builtin:test." + id, runtimeRef: "test." + id, visible: id != "hidden"}, id == "confirm"}); err != nil {
			t.Fatal(err)
		}
	}
	svc := conversation.NewAgentRuntimeService(nil, nil, nil, tooling.NewToolService(nil, registry, nil, nil), conversation.NewContextCompactionService(nil, nil, models), nil, nil, nil)
	check := func(body, want string) {
		t.Helper()
		c, err := workflow.ReadAgent(agentNode(t, body))
		if err != nil {
			t.Fatal(err)
		}
		_, err = svc.ValidateWorkflowAgent(ctx, c)
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Fatalf("expected field %q, got %v", want, err)
		}
	}
	const simple = `{"mode":"custom","arguments":{"model_alias":"simple"}}`
	const tool = `{"mode":"custom","tools":["builtin:test.lookup"],"arguments":{"model_alias":"full"}}`
	check(simple, "")
	check(tool, "")
	check(strings.Replace(tool, "full", "simple", 1), "tools")
	for _, id := range []string{"confirm", "hidden", "missing"} {
		check(strings.Replace(tool, "lookup", id, 1), "tools")
	}
	for _, tc := range []struct{ option, want string }{
		{`"top_p":0`, "top_p"}, {`"temperature":0`, ""}, {`"temperature":1.1`, "temperature"}, {`"max_output_tokens":4097`, "max_output_tokens"},
		{`"reasoning_effort":"high"`, "reasoning_effort"}, {`"reasoning_effort":"low","max_output_tokens":1024`, "max_output_tokens"},
		{`"reasoning_effort":"low","temperature":0`, "temperature"}, {`"reasoning_effort":"low","max_output_tokens":1025`, ""},
	} {
		check(`{"mode":"custom","arguments":{"model_alias":"full"},`+tc.option+"}", tc.want)
	}
	check(`{"mode":"custom","mapping":{"model_alias":"$input/model"},"reasoning_effort":"low"}`, "")
	auth.MustFromContext(ctx).Permissions = []string{aimodelruntime.AliasPermission}
	check(tool, "tools")
	delete(models, "simple")
	check(simple, "model_alias")
	auth.MustFromContext(ctx).Permissions = nil
	check(strings.Replace(simple, "simple", "full", 1), "model_alias")
}

// Exercise the actual ADK bridge and its per-turn options, including zero
// temperature and multiple genuine summarizer round trips, without a provider.
func TestWorkflowAgentAutonomousTurns(t *testing.T) {
	for _, mode := range []string{"workflow", "standalone"} {
		t.Run(mode, func(t *testing.T) { exerciseAgentTurns(t, mode) })
	}
}

func exerciseAgentTurns(t *testing.T, mode string) {
	var turns, summaries atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Input []struct {
				Role    string
				Content any
			}
			Temperature *float64
			TopP        *float64 `json:"top_p"`
			Max         int      `json:"max_output_tokens"`
			Reasoning   struct{ Effort string }
			Tools       []any
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if len(body.Tools) == 0 {
			summaries.Add(1)
			fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"summary of completed lookups\"}\n\n")
		} else {
			step := turns.Add(1)
			if body.TopP == nil || *body.TopP != 0.75 || body.Temperature == nil || *body.Temperature != 0 || body.Max != 512 || body.Reasoning.Effort != "low" {
				t.Error("ADK options changed")
			}
			if step == 1 && (len(body.Input) != 2 || body.Input[0].Role != "system" || body.Input[0].Content != "contract\n\nnode" || body.Input[1].Role != "user" || body.Input[1].Content != "task") {
				t.Errorf("prompt order %v", body.Input)
			}
			if step <= 105 {
				fmt.Fprintf(w, "data: {\"type\":\"response.output_item.done\",\"item\":{\"type\":\"function_call\",\"call_id\":\"id-%d\",\"name\":\"lookup\",\"arguments\":\"{}\"}}\n\n", step)
			} else {
				fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"done\"}\n\n")
			}
		}
		fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":96,\"output_tokens\":12,\"total_tokens\":108}}}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	resolved := workflowChatModel(aimodel.ProtocolOpenAI, aimodel.FeatureToolCalling, aimodel.FeatureReasoning)
	resolved.BaseURL = server.URL
	base, err := (einomodel.Factory{}).New(context.Background(), einoadapter.ChatModelConfig{ModelAlias: "chat", Model: resolved})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := workflow.ReadAgent(agentNode(t, `{"mode":"custom","arguments":{"model_alias":"chat","message":"task"},"system_prompt":"node","reasoning_effort":"low","max_output_tokens":512,"temperature":0,"top_p":0.75}`))
	if err != nil {
		t.Fatal(err)
	}
	request, err := cfg.Request(json.RawMessage(`{"model_alias":"chat","message":"task"}`))
	if err != nil {
		t.Fatal(err)
	}
	req := request.ModelRequest("contract", "chat", cfg.ChatOptions, 4096, "run")
	tool := aimodelruntime.ToolDefinition{Name: "lookup", Parameters: json.RawMessage(`{"type":"object"}`)}
	calls, compactions := 0, 0
	start := time.Now()
	jobTimeout := conversation.AgentRunJobDefinition().Timeout
	if mode == "workflow" {
		jobTimeout = time.Hour
	}
	ctx, cancel := context.WithDeadline(t.Context(), start.Add(jobTimeout))
	defer cancel()
	if mode == "workflow" {
		var stop context.CancelFunc
		ctx, stop = cfg.Context(ctx, start)
		defer stop()
	}
	now := start
	var totalTokens int64
	const window = 2000
	estimator := conversation.NewContextCompactionService(nil, nil, nil)
	err = einoadapter.RunTurnLoop(ctx, func(ctx context.Context) (bool, error) {
		estimate := req
		estimate.Tools = []aimodelruntime.ToolDefinition{tool}
		tokens, err := estimator.EstimateRequestTokens(ctx, estimate)
		if err != nil {
			return false, err
		}
		turn, err := einoadapter.RunAgentTurn(ctx, base.(einoadapter.RuntimeModel), req, []aimodelruntime.ToolDefinition{tool}, einoadapter.MiddlewareConfig{ContextWindowTokens: window, CheckModelWindow: true, UsageBaselineTokens: tokens, OnSummary: func(_ context.Context, event einoadapter.SummaryEvent) error {
			if event.AfterTokens >= tokens {
				return errors.New("summary did not reduce context")
			}
			compactions++
			return workflow.ApplyAgentSummary(&req, event.Summary)
		}}, einoadapter.TurnCallbacks{AfterModel: func(_ context.Context, resp aimodelruntime.GenerateResponse) error {
			for _, item := range resp.Output {
				if item.Type == aimodelruntime.PartToolCall {
					req.Messages = append(req.Messages, aimodelruntime.Message{Role: "assistant", Content: []aimodelruntime.ContentPart{{Type: item.Type, ToolCallID: item.ToolCallID, ToolName: item.ToolName, Arguments: item.Arguments}}})
				}
			}
			return nil
		}, ExecuteTool: func(_ context.Context, call aimodelruntime.OutputItem) error {
			calls++
			payload, _ := json.Marshal(aitool.Result{Status: "completed", Summary: "found", Data: map[string]any{"text": strings.Repeat("a", 700)}})
			req.Messages = append(req.Messages, aimodelruntime.Message{Role: "tool", Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartToolResult, ToolCallID: call.ToolCallID, Result: payload}}})
			return nil
		}})
		if err != nil {
			return false, err
		}
		now = now.Add(7 * time.Second)
		if deadline, set := ctx.Deadline(); !set || !now.Before(deadline) {
			return false, errors.New("simulated task expired")
		}
		if turn.Response.Usage.TotalTokens == nil {
			return false, errors.New("missing fixture usage")
		}
		totalTokens += *turn.Response.Usage.TotalTokens
		if turn.Response.FinishReason == aimodelruntime.FinishToolCall {
			return true, nil
		}
		if !slices.ContainsFunc(turn.Response.Output, func(item aimodelruntime.OutputItem) bool { return item.Text == "done" }) {
			return false, errors.New("forced final answer")
		}
		return false, nil
	})
	t.Logf("turns=%d tools=%d compactions=%d summaries=%d turn_tokens=%d window=%d simulated=%s", turns.Load(), calls, compactions, summaries.Load(), totalTokens, window, now.Sub(start))
	if err != nil || calls != 105 || turns.Load() != 106 || compactions <= 10 || int(summaries.Load()) != compactions || totalTokens <= window || now.Sub(start) <= 600*time.Second {
		t.Fatalf("turns=%d tools=%d compactions=%d summaries=%d err=%v", turns.Load(), calls, compactions, summaries.Load(), err)
	}
}

func TestWorkflowAgentRejectsReboundAlias(t *testing.T) {
	ctx := context.Background()
	model := workflowChatModel(aimodel.ProtocolOpenAICompatible)
	models := workflowChatFixture{"selected": model}
	ctx = auth.WithContext(ctx, &auth.Context{Authenticated: true, Realm: auth.RealmTenant, TenantID: "tenant-a", PrincipalID: "owner"})
	ctx = aimodelruntime.WithChatTarget(ctx, aimodelruntime.NewChatTarget(model))
	if _, err := (einomodel.Factory{}).Resolve(ctx, models, "selected", aimodel.FeatureStreaming); err != nil {
		t.Fatal(err)
	}
	model.Limits.MaxOutputTokens = 128
	if _, err := (einomodel.Factory{}).Resolve(ctx, models, "selected", aimodel.FeatureStreaming); err == nil {
		t.Fatal("changed model must be revalidated before dispatch")
	}
}
