package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	einomodel "github.com/yzxingtu2026/ainp/platform/framework/einoadapter/model"
)

func TestEinoReasoningEffortProtocolProjection(t *testing.T) {
	for _, protocol := range []string{aimodel.ProtocolOpenAI, aimodel.ProtocolOpenAICompatible, aimodel.ProtocolAnthropic} {
		t.Run(protocol, func(t *testing.T) {
			var body map[string]any
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				switch protocol {
				case aimodel.ProtocolOpenAI:
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"ok\"}\n\n")
					fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":5,\"output_tokens\":12,\"total_tokens\":17,\"output_tokens_details\":{\"reasoning_tokens\":8}}}}\n\n")
					fmt.Fprint(w, "data: [DONE]\n\n")
				case aimodel.ProtocolOpenAICompatible:
					w.Header().Set("Content-Type", "application/json")
					fmt.Fprint(w, `{"id":"chat-1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
				case aimodel.ProtocolAnthropic:
					w.Header().Set("Content-Type", "application/json")
					fmt.Fprint(w, `{"id":"msg-1","type":"message","role":"assistant","content":[{"type":"text","text":"ok"}],"model":"fixture","stop_reason":"end_turn","usage":{"input_tokens":2,"output_tokens":1}}`)
				}
			}))
			defer server.Close()
			model, err := (einomodel.Factory{}).New(context.Background(), einoadapter.ChatModelConfig{Model: &aimodel.ResolvedModel{
				Protocol: protocol, BaseURL: server.URL, RemoteModelID: "fixture", Credential: "test-key",
				ModelType: aimodel.ModelTypeChat, Capabilities: aimodel.Capabilities{Features: []aimodel.Feature{aimodel.FeatureReasoning}},
			}, ModelAlias: "tenant-chat"})
			if err != nil {
				t.Fatal(err)
			}
			request := einoTestRequest()
			request.ReasoningEffort = "high"
			limit := int64(6000)
			request.MaxOutputTokens = &limit
			response, err := model.Generate(context.Background(), request)
			if err != nil {
				t.Fatal(err)
			}
			switch protocol {
			case aimodel.ProtocolOpenAI:
				if nestedEinoField(body, "reasoning", "effort") != "high" {
					t.Fatalf("missing Responses effort: %v", body)
				}
				if nestedEinoField(body, "reasoning", "summary") != "auto" {
					t.Fatalf("missing Responses reasoning summary: %v", body)
				}
				if response.Usage.ReasoningTokens == nil || *response.Usage.ReasoningTokens != 8 {
					t.Fatalf("Responses reasoning usage lost: %+v", response.Usage)
				}
			case aimodel.ProtocolOpenAICompatible:
				if body["enable_thinking"] != true || body["thinking_budget"] != float64(4096) {
					t.Fatalf("missing compatible thinking budget: %v", body)
				}
			case aimodel.ProtocolAnthropic:
				if nestedEinoField(body, "thinking", "budget_tokens") != float64(4096) {
					t.Fatalf("missing Anthropic thinking budget: %v", body)
				}
			}
		})
	}
}

func TestEinoReasoningEffortRequiresDeploymentCapability(t *testing.T) {
	model, err := (einomodel.Factory{}).New(context.Background(), einoadapter.ChatModelConfig{Model: &aimodel.ResolvedModel{
		Protocol: aimodel.ProtocolOpenAICompatible, BaseURL: "http://localhost", RemoteModelID: "fixture", Credential: "test-key", ModelType: aimodel.ModelTypeChat,
	}, ModelAlias: "tenant-chat"})
	if err != nil {
		t.Fatal(err)
	}
	request := einoTestRequest()
	request.ReasoningEffort = "high"
	if _, err := model.Generate(context.Background(), request); err == nil {
		t.Fatal("unsupported thinking must fail before provider call")
	}
	request.ReasoningEffort = "off"
	if options, err := model.(*einomodel.ChatModel).ReasoningOptions(request); err != nil || len(options) != 0 {
		t.Fatalf("unsupported thinking off must be ignored: %v, %v", options, err)
	}
}

func TestEinoAgentTurnPassesReasoningEffort(t *testing.T) {
	var body map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"id\":\"chat-1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()
	model, err := (einomodel.Factory{}).New(context.Background(), einoadapter.ChatModelConfig{Model: &aimodel.ResolvedModel{
		Protocol: aimodel.ProtocolOpenAICompatible, BaseURL: server.URL, RemoteModelID: "fixture", Credential: "test-key",
		ModelType: aimodel.ModelTypeChat, Capabilities: aimodel.Capabilities{Features: []aimodel.Feature{aimodel.FeatureReasoning}},
	}, ModelAlias: "tenant-chat"})
	if err != nil {
		t.Fatal(err)
	}
	request := einoTestRequest()
	request.ReasoningEffort = "low"
	_, err = einoadapter.RunAgentTurn(context.Background(), model.(einoadapter.RuntimeModel), request, nil,
		einoadapter.MiddlewareConfig{ContextWindowTokens: 100000}, einoadapter.TurnCallbacks{
			AfterModel:  func(context.Context, aimodelruntime.GenerateResponse) error { return nil },
			ExecuteTool: func(context.Context, aimodelruntime.OutputItem) error { return nil },
		})
	if err != nil {
		t.Fatal(err)
	}
	if body["enable_thinking"] != true || body["thinking_budget"] != float64(1024) {
		t.Fatalf("ADK lost effort options: %v", body)
	}
}
