package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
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
