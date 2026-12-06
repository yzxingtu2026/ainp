package tests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	einomodel "github.com/yzxingtu2026/ainp/platform/framework/einoadapter/model"
)

type modelResolverFake struct {
	model    *aimodel.ResolvedModel
	features []aimodel.Feature
}

func (r *modelResolverFake) Resolve(_ context.Context, alias string, req aimodel.CapabilityRequirements) (*aimodel.ResolvedModel, error) {
	if alias != "tenant-chat" || req.ModelType != aimodel.ModelTypeChat {
		return nil, fmt.Errorf("unexpected model selection")
	}
	r.features = req.Features
	return r.model, nil
}

func newEinoTestModel(t *testing.T, protocol, base string) einoadapter.ChatModel {
	t.Helper()
	r := &modelResolverFake{model: &aimodel.ResolvedModel{Protocol: protocol, BaseURL: base, RemoteModelID: "fixture", Credential: "fixture-key", ModelType: aimodel.ModelTypeChat, DeploymentID: "tenant-deployment"}}
	m, err := (einomodel.Factory{}).Resolve(context.Background(), r, "tenant-chat", aimodel.FeatureStreaming)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.features) != 1 || r.features[0] != aimodel.FeatureStreaming {
		t.Fatalf("resolver lost capability requirement: %v", r.features)
	}
	return m
}

func einoTestRequest() aimodelruntime.GenerateRequest {
	return aimodelruntime.GenerateRequest{ModelAlias: "tenant-chat", Messages: []aimodelruntime.Message{{Role: aimodelruntime.RoleUser, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: "hello"}}}}}
}

func TestEinoToolResultProjectionKeepsPersistedJSON(t *testing.T) {
	m := newEinoTestModel(t, aimodel.ProtocolOpenAICompatible, "http://localhost")
	result := aitool.Result{CallID: "call-1", Status: aitool.ResultStatusCompleted, Data: map[string]any{"items": []any{map[string]any{"id": 1, "name": "sample"}}}}
	stored, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	request := einoTestRequest()
	request.Messages = append(request.Messages,
		aimodelruntime.Message{Role: aimodelruntime.RoleAssistant, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartToolCall, ToolCallID: "call-1", ToolName: "lookup", Arguments: json.RawMessage(`{}`)}}},
		aimodelruntime.Message{Role: aimodelruntime.RoleTool, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartToolResult, ToolCallID: "call-1", Result: stored}}},
	)
	input, err := m.(einoadapter.RuntimeModel).EinoInput(request)
	if err != nil {
		t.Fatal(err)
	}
	if len(input) == 0 || !strings.Contains(input[len(input)-1].Content, "id\tname") || strings.Contains(input[len(input)-1].Content, "call_id") {
		t.Fatalf("wrong model projection: %+v", input)
	}
	if !json.Valid(stored) || !strings.Contains(string(stored), `"call_id"`) {
		t.Fatalf("persisted tool result changed: %s", stored)
	}
}

func collectEinoEvents(t *testing.T, stream aimodelruntime.EventStream) []aimodelruntime.StreamEvent {
	t.Helper()
	defer stream.Close()
	var events []aimodelruntime.StreamEvent
	for {
		e, err := stream.Recv(context.Background())
		if err == io.EOF {
			return events
		}
		if err != nil {
			t.Fatal(err)
		}
		events = append(events, e)
	}
}

func TestEinoModelResponsesFakeGenerateAndStream(t *testing.T) {
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body["stream"] != true || body["model"] != "fixture" {
			t.Errorf("unexpected Responses request: %v", body)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"hello\"}\n\n")
		fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":2,\"output_tokens\":1,\"total_tokens\":3}}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()
	m := newEinoTestModel(t, aimodel.ProtocolOpenAI, server.URL)
	resp, err := m.Generate(context.Background(), einoTestRequest())
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Output) != 1 || resp.Output[0].Text != "hello" || !resp.Usage.Reported || *resp.Usage.TotalTokens != 3 {
		t.Fatalf("unexpected response: %+v", resp)
	}
	stream, err := m.Stream(context.Background(), einoTestRequest())
	if err != nil {
		t.Fatal(err)
	}
	events := collectEinoEvents(t, stream)
	if len(events) < 4 || events[0].Type != aimodelruntime.EventResponseStarted || events[2].Type != aimodelruntime.EventOutputTextDelta || events[len(events)-1].Type != aimodelruntime.EventResponseCompleted {
		t.Fatalf("unexpected events: %+v", events)
	}
	for _, path := range paths {
		if path != "/v1/responses" {
			t.Fatalf("unexpected path: %s", path)
		}
	}
}

func TestEinoResponsesReasoningSummaryStreamsBeforeAnswer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"type\":\"response.reasoning_summary_text.delta\",\"delta\":\"先\"}\n\n")
		fmt.Fprint(w, "data: {\"type\":\"response.reasoning_summary_text.delta\",\"delta\":\"想\"}\n\n")
		fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"回答\"}\n\n")
		fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()
	base := newEinoTestModel(t, aimodel.ProtocolOpenAI, server.URL)
	model, ok := base.(einoadapter.RuntimeModel)
	if !ok {
		t.Fatal("resolved model has no Eino bridge")
	}
	var order []string
	var finalReasoning string
	_, err := einoadapter.RunAgentTurn(context.Background(), model, einoTestRequest(), nil,
		einoadapter.MiddlewareConfig{ContextWindowTokens: 100000}, einoadapter.TurnCallbacks{
			AfterModelWithReasoning: func(_ context.Context, _ aimodelruntime.GenerateResponse, reasoning string) error {
				finalReasoning = reasoning
				return nil
			},
			ExecuteTool:      func(context.Context, aimodelruntime.OutputItem) error { return nil },
			OnReasoningDelta: func(_ context.Context, delta string) error { order = append(order, "reasoning:"+delta); return nil },
			OnDelta:          func(_ context.Context, delta string) error { order = append(order, "answer:"+delta); return nil },
		})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(order, ",") != "reasoning:先,reasoning:想,answer:回答" || finalReasoning != "先想" {
		t.Fatalf("order=%v reasoning=%q", order, finalReasoning)
	}
}

func TestCanonicalReasoningIsAssistantOnlyAndExcludedFromPrompt(t *testing.T) {
	part := aimodelruntime.ContentPart{Type: aimodelruntime.PartReasoningText, Text: "private reasoning"}
	if err := aimodelruntime.ValidateMessage(aimodelruntime.Message{Role: aimodelruntime.RoleUser, Content: []aimodelruntime.ContentPart{part}}); err == nil {
		t.Fatal("user must not submit reasoning_text")
	}
	base := newEinoTestModel(t, aimodel.ProtocolOpenAI, "http://localhost")
	model := base.(einoadapter.RuntimeModel)
	request := einoTestRequest()
	request.Messages = append(request.Messages, aimodelruntime.Message{Role: aimodelruntime.RoleAssistant, Content: []aimodelruntime.ContentPart{part, {Type: aimodelruntime.PartOutputText, Text: "public answer"}}})
	input, err := model.EinoInput(request)
	if err != nil {
		t.Fatal(err)
	}
	last := input[len(input)-1]
	if last.Content != "public answer" || last.ReasoningContent != "" {
		t.Fatalf("reasoning leaked into model prompt: %+v", last)
	}
}

func TestEinoModelResponsesToolCallAndResult(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var body struct {
			Input []map[string]any `json:"input"`
			Tools []map[string]any `json:"tools"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if calls == 1 {
			if len(body.Tools) != 1 {
				t.Errorf("tool schema not sent: %v", body.Tools)
			}
			fmt.Fprint(w, "data: {\"type\":\"response.output_item.done\",\"item\":{\"type\":\"function_call\",\"call_id\":\"call-1\",\"name\":\"lookup\",\"arguments\":\"{\\\"id\\\":1}\"}}\n\n")
		} else {
			if len(body.Input) < 3 || body.Input[len(body.Input)-1]["type"] != "function_call_output" {
				t.Errorf("tool result not sent: %v", body.Input)
			}
			fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"done\"}\n\n")
		}
		fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()
	m := newEinoTestModel(t, aimodel.ProtocolOpenAI, server.URL)
	request := einoTestRequest()
	request.Tools = []aimodelruntime.ToolDefinition{{Name: "lookup", Parameters: json.RawMessage(`{"type":"object","properties":{"id":{"type":"integer"}}}`)}}
	first, err := m.Generate(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Output) != 1 || first.Output[0].Type != aimodelruntime.PartToolCall || first.Output[0].ToolCallID != "call-1" {
		t.Fatalf("unexpected tool call: %+v", first)
	}
	request.Messages = append(request.Messages, aimodelruntime.Message{Role: aimodelruntime.RoleAssistant, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartToolCall, ToolCallID: "call-1", ToolName: "lookup", Arguments: json.RawMessage(`{"id":1}`)}}}, aimodelruntime.Message{Role: aimodelruntime.RoleTool, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartToolResult, ToolCallID: "call-1", Result: json.RawMessage(`{"value":"ok"}`)}}})
	second, err := m.Generate(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Output) != 1 || second.Output[0].Text != "done" {
		t.Fatalf("unexpected tool result answer: %+v", second)
	}
}

func TestEinoModelCompatibleFakeStreaming(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"id\":\"chat-1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"hel\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"id\":\"chat-1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"lo\"},\"finish_reason\":\"stop\"}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()
	m := newEinoTestModel(t, aimodel.ProtocolOpenAICompatible, server.URL)
	stream, err := m.Stream(context.Background(), einoTestRequest())
	if err != nil {
		t.Fatal(err)
	}
	events := collectEinoEvents(t, stream)
	var text string
	for _, e := range events {
		if e.Type == aimodelruntime.EventOutputTextDelta {
			text += e.Delta
		}
	}
	if text != "hello" || events[len(events)-1].Type != aimodelruntime.EventResponseCompleted {
		t.Fatalf("compatible stream did not emit text: %+v", events)
	}
}

func TestEinoModelAnthropicFakeStreaming(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body["stream"] != true || body["max_tokens"] == float64(0) {
			t.Errorf("invalid Anthropic stream request: %v", body)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg-1\",\"type\":\"message\",\"role\":\"assistant\",\"content\":[],\"model\":\"fixture\",\"stop_reason\":null,\"usage\":{\"input_tokens\":2,\"output_tokens\":0}}}\n\n")
		fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
		fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"hello\"}}\n\n")
		fmt.Fprint(w, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
		fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":1}}\n\n")
		fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	defer server.Close()
	m := newEinoTestModel(t, aimodel.ProtocolAnthropic, server.URL)
	stream, err := m.Stream(context.Background(), einoTestRequest())
	if err != nil {
		t.Fatal(err)
	}
	events := collectEinoEvents(t, stream)
	var text string
	for _, e := range events {
		if e.Type == aimodelruntime.EventOutputTextDelta {
			text += e.Delta
		}
	}
	if text != "hello" || events[len(events)-1].Type != aimodelruntime.EventResponseCompleted {
		t.Fatalf("Anthropic stream did not emit text: %+v", events)
	}
}

func TestEinoModelRealProviderStreams(t *testing.T) {
	for _, tc := range []struct{ name, prefix, protocol string }{
		{"openai_compatible", "AINP_TEST_LLM_", aimodel.ProtocolOpenAICompatible},
		{"anthropic", "AINP_TEST_LLM_RESPONSES_", aimodel.ProtocolAnthropic},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base, modelName, key := os.Getenv(tc.prefix+"BASE_URL"), os.Getenv(tc.prefix+"MODEL"), os.Getenv(tc.prefix+"API_KEY")
			if base == "" || modelName == "" || key == "" {
				t.Skip("provider variables are incomplete")
			}
			resolved := &aimodel.ResolvedModel{Protocol: tc.protocol, BaseURL: base, RemoteModelID: modelName, Credential: key, ModelType: aimodel.ModelTypeChat}
			m, err := (einomodel.Factory{}).New(context.Background(), einoadapter.ChatModelConfig{Model: resolved})
			if err != nil {
				t.Fatal(err)
			}
			request := einoTestRequest()
			request.MaxOutputTokens = new(int64)
			*request.MaxOutputTokens = 64
			stream, err := m.Stream(context.Background(), request)
			if err != nil {
				t.Fatal(err)
			}
			events := collectEinoEvents(t, stream)
			var text strings.Builder
			for _, e := range events {
				if e.Type == aimodelruntime.EventOutputTextDelta {
					text.WriteString(e.Delta)
				}
			}
			if text.Len() == 0 || events[len(events)-1].Type != aimodelruntime.EventResponseCompleted {
				t.Fatal("provider did not stream a complete answer")
			}
		})
	}
}

func TestEinoCompatibleProviderAdvertisesStreaming(t *testing.T) {
	r := aimodel.NewProviderTypeRegistry()
	if err := aimodel.RegisterBuiltinProviderTypes(r); err != nil {
		t.Fatal(err)
	}
	p, ok := r.Get(aimodel.ProtocolOpenAICompatible)
	if !ok {
		t.Fatal("provider type missing")
	}
	for _, feature := range p.Capabilities.Features {
		if feature == aimodel.FeatureStreaming {
			return
		}
	}
	t.Fatal("compatible provider does not advertise streaming")
}

func TestEinoModelStructuredOutputThreeProtocols(t *testing.T) {
	contract := &aimodelruntime.StructuredOutput{Name: "result", Schema: json.RawMessage(`{"type":"object","required":["ok"],"properties":{"ok":{"type":"boolean"}},"additionalProperties":false}`), Strict: true}
	for _, tc := range []struct {
		name, protocol, path string
		strategy             aimodel.StructuredOutputStrategy
	}{
		{"responses", aimodel.ProtocolOpenAI, "/v1/responses", aimodel.StructuredOutputOpenAIJSONSchema},
		{"anthropic", aimodel.ProtocolAnthropic, "/v1/messages", aimodel.StructuredOutputAnthropicOutputConfig},
		{"compatible", aimodel.ProtocolOpenAICompatible, "/v1/chat/completions", aimodel.StructuredOutputOpenAIJSONSchema},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls int
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.URL.Path != tc.path {
					t.Errorf("unexpected path %s", r.URL.Path)
				}
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					return
				}
				var format any
				switch tc.protocol {
				case aimodel.ProtocolOpenAI:
					format = nestedEinoField(body, "text", "format", "schema")
				case aimodel.ProtocolAnthropic:
					format = nestedEinoField(body, "output_config", "format", "schema")
				default:
					format = nestedEinoField(body, "response_format", "json_schema", "schema")
				}
				if nestedEinoField(format, "properties", "ok", "type") != "boolean" {
					t.Errorf("structured schema missing from request: %v", body)
				}
				streaming := body["stream"] == true
				switch tc.protocol {
				case aimodel.ProtocolOpenAI:
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"{\\\"ok\\\":true}\"}\n\n")
					fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n")
					fmt.Fprint(w, "data: [DONE]\n\n")
				case aimodel.ProtocolAnthropic:
					if !streaming {
						w.Header().Set("Content-Type", "application/json")
						fmt.Fprint(w, `{"id":"msg-1","type":"message","role":"assistant","content":[{"type":"text","text":"{\"ok\":true}"}],"model":"fixture","stop_reason":"end_turn","usage":{"input_tokens":2,"output_tokens":1}}`)
						return
					}
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg-1\",\"type\":\"message\",\"role\":\"assistant\",\"content\":[],\"model\":\"fixture\",\"usage\":{\"input_tokens\":2,\"output_tokens\":0}}}\n\n")
					fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
					fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"{\\\"ok\\\":true}\"}}\n\n")
					fmt.Fprint(w, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
					fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
				default:
					if !streaming {
						w.Header().Set("Content-Type", "application/json")
						fmt.Fprint(w, `{"id":"chat-1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"{\"ok\":true}"},"finish_reason":"stop"}]}`)
						return
					}
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, "data: {\"id\":\"chat-1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"{\\\"ok\\\":true}\"},\"finish_reason\":\"stop\"}]}\n\n")
					fmt.Fprint(w, "data: [DONE]\n\n")
				}
			}))
			defer server.Close()
			resolved := &aimodel.ResolvedModel{Protocol: tc.protocol, BaseURL: server.URL, RemoteModelID: "fixture", Credential: "fixture-key", ModelType: aimodel.ModelTypeChat, Capabilities: aimodel.Capabilities{Features: []aimodel.Feature{aimodel.FeatureStructuredOutput}, StructuredOutputStrategies: []aimodel.StructuredOutputStrategy{aimodel.StructuredOutputTextJSON, tc.strategy}}}
			m, err := (einomodel.Factory{}).New(context.Background(), einoadapter.ChatModelConfig{Model: resolved})
			if err != nil {
				t.Fatal(err)
			}
			request := einoTestRequest()
			request.StructuredOutput = contract
			response, err := m.Generate(context.Background(), request)
			if err != nil || len(response.Output) != 1 || response.Output[0].Text != `{"ok":true}` {
				t.Fatalf("Generate structured response: %+v, %v", response, err)
			}
			stream, err := m.Stream(context.Background(), request)
			if err != nil {
				t.Fatal(err)
			}
			events := collectEinoEvents(t, stream)
			if events[len(events)-1].Type != aimodelruntime.EventResponseCompleted || calls != 2 {
				t.Fatalf("Stream structured response: %+v, calls=%d", events, calls)
			}
		})
	}
}

func nestedEinoField(value any, keys ...string) any {
	for _, key := range keys {
		object, ok := value.(map[string]any)
		if !ok {
			return nil
		}
		value = object[key]
	}
	return value
}

func TestEinoModelResponseOnlyFunctionThreeProtocols(t *testing.T) {
	for _, protocol := range []string{aimodel.ProtocolOpenAI, aimodel.ProtocolAnthropic, aimodel.ProtocolOpenAICompatible} {
		t.Run(protocol, func(t *testing.T) {
			var calls int
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					return
				}
				tools, ok := body["tools"].([]any)
				if !ok || len(tools) != 1 {
					t.Errorf("private response tool missing: %v", body)
				}
				streaming := body["stream"] == true
				switch protocol {
				case aimodel.ProtocolOpenAI:
					if body["tool_choice"] != "required" || body["enable_thinking"] != false {
						t.Errorf("response function controls missing: %v", body)
					}
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, "data: {\"type\":\"response.output_item.done\",\"item\":{\"type\":\"function_call\",\"call_id\":\"call-1\",\"name\":\"result\",\"arguments\":\"{\\\"ok\\\":true}\"}}\n\n")
					fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n")
					fmt.Fprint(w, "data: [DONE]\n\n")
				case aimodel.ProtocolAnthropic:
					if nestedEinoField(body, "tool_choice", "type") != "tool" || nestedEinoField(body, "tool_choice", "name") != "result" {
						t.Errorf("Anthropic response tool not forced: %v", body)
					}
					if !streaming {
						w.Header().Set("Content-Type", "application/json")
						fmt.Fprint(w, `{"id":"msg-1","type":"message","role":"assistant","content":[{"type":"tool_use","id":"call-1","name":"result","input":{"ok":true}}],"model":"fixture","stop_reason":"tool_use","usage":{"input_tokens":2,"output_tokens":1}}`)
						return
					}
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg-1\",\"type\":\"message\",\"role\":\"assistant\",\"content\":[],\"model\":\"fixture\",\"usage\":{\"input_tokens\":2,\"output_tokens\":0}}}\n\n")
					fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"call-1\",\"name\":\"result\",\"input\":{}}}\n\n")
					fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"ok\\\":true}\"}}\n\n")
					fmt.Fprint(w, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
					fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\"},\"usage\":{\"output_tokens\":1}}\n\n")
					fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
				default:
					if body["enable_thinking"] != false || nestedEinoField(body, "tool_choice", "function", "name") != "result" {
						t.Errorf("compatible response tool not forced: %v", body)
					}
					if !streaming {
						w.Header().Set("Content-Type", "application/json")
						fmt.Fprint(w, `{"id":"chat-1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","tool_calls":[{"id":"call-1","type":"function","function":{"name":"result","arguments":"{\"ok\":true}"}}]},"finish_reason":"tool_calls"}]}`)
						return
					}
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, "data: {\"id\":\"chat-1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"tool_calls\":[{\"index\":0,\"id\":\"call-1\",\"type\":\"function\",\"function\":{\"name\":\"result\",\"arguments\":\"{\\\"ok\\\":true}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n")
					fmt.Fprint(w, "data: [DONE]\n\n")
				}
			}))
			defer server.Close()
			resolved := &aimodel.ResolvedModel{Protocol: protocol, BaseURL: server.URL, RemoteModelID: "fixture", Credential: "fixture-key", ModelType: aimodel.ModelTypeChat, Capabilities: aimodel.Capabilities{Features: []aimodel.Feature{aimodel.FeatureStructuredOutput}, StructuredOutputStrategies: []aimodel.StructuredOutputStrategy{aimodel.StructuredOutputResponseOnlyFunction}}}
			m, err := (einomodel.Factory{}).New(context.Background(), einoadapter.ChatModelConfig{Model: resolved})
			if err != nil {
				t.Fatal(err)
			}
			request := einoTestRequest()
			request.StructuredOutput = &aimodelruntime.StructuredOutput{Name: "result", Schema: json.RawMessage(`{"type":"object","required":["ok"],"properties":{"ok":{"type":"boolean"}}}`), Strict: true}
			response, err := m.Generate(context.Background(), request)
			if err != nil || len(response.Output) != 1 || response.Output[0].Text != `{"ok":true}` || response.FinishReason != aimodelruntime.FinishCompleted {
				t.Fatalf("Generate response function: %+v, %v", response, err)
			}
			stream, err := m.Stream(context.Background(), request)
			if err != nil {
				t.Fatal(err)
			}
			events := collectEinoEvents(t, stream)
			var output string
			for _, event := range events {
				if event.Type == aimodelruntime.EventToolCallStarted || event.Type == aimodelruntime.EventToolArgumentsDelta || event.Type == aimodelruntime.EventToolCallCompleted {
					t.Fatalf("private response function leaked as a tool event: %+v", events)
				}
				if event.Type == aimodelruntime.EventOutputTextDelta {
					output += event.Delta
				}
			}
			if output != `{"ok":true}` || events[len(events)-1].Type != aimodelruntime.EventResponseCompleted || calls != 2 {
				t.Fatalf("Stream response function: %+v, calls=%d", events, calls)
			}
		})
	}
}

func TestEinoModelStructuredOutputRejectsUnsupportedAndInvalidResponse(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"{\\\"wrong\\\":true}\"}\n\n")
		fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()
	resolved := &aimodel.ResolvedModel{Protocol: aimodel.ProtocolOpenAI, BaseURL: server.URL, RemoteModelID: "fixture", Credential: "fixture-key", ModelType: aimodel.ModelTypeChat, Capabilities: aimodel.Capabilities{Features: []aimodel.Feature{aimodel.FeatureStructuredOutput}, StructuredOutputStrategies: []aimodel.StructuredOutputStrategy{aimodel.StructuredOutputAnthropicOutputConfig}}}
	m, err := (einomodel.Factory{}).New(context.Background(), einoadapter.ChatModelConfig{Model: resolved})
	if err != nil {
		t.Fatal(err)
	}
	request := einoTestRequest()
	request.StructuredOutput = &aimodelruntime.StructuredOutput{Name: "result", Schema: json.RawMessage(`{"type":"object","required":["ok"],"properties":{"ok":{"type":"boolean"}}}`), Strict: true}
	_, err = m.Generate(context.Background(), request)
	var runtimeError *aimodelruntime.RuntimeError
	if !errors.As(err, &runtimeError) || runtimeError.Category != aimodelruntime.ErrorCapabilityNotSupported || calls != 0 {
		t.Fatalf("unsupported strategy reached provider: %v, calls=%d", err, calls)
	}
	resolved.Capabilities.StructuredOutputStrategies = []aimodel.StructuredOutputStrategy{aimodel.StructuredOutputOpenAIJSONSchema}
	m, err = (einomodel.Factory{}).New(context.Background(), einoadapter.ChatModelConfig{Model: resolved})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Generate(context.Background(), request)
	if !errors.As(err, &runtimeError) || runtimeError.Category != aimodelruntime.ErrorResponseMismatch || calls != 1 {
		t.Fatalf("invalid response accepted: %v, calls=%d", err, calls)
	}
	stream, err := m.Stream(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	for {
		_, err = stream.Recv(context.Background())
		if err != nil {
			break
		}
	}
	if !errors.As(err, &runtimeError) || runtimeError.Category != aimodelruntime.ErrorResponseMismatch || calls != 2 {
		t.Fatalf("invalid stream accepted: %v, calls=%d", err, calls)
	}
}
