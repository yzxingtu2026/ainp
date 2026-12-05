package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	einomodel "github.com/yzxingtu2026/ainp/platform/framework/einoadapter/model"
)

func TestEinoTurnLoopContinuesAfterFiftyToolCalls(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		if len(body["tools"].([]any)) != 1 {
			t.Errorf("missing current tool projection")
		}
		index := requests.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		if index <= 51 {
			fmt.Fprintf(w, "data: {\"type\":\"response.output_item.done\",\"item\":{\"type\":\"function_call\",\"call_id\":\"call-%d\",\"name\":\"lookup\",\"arguments\":\"{}\"}}\n\n", index)
		} else {
			fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"done\"}\n\n")
		}
		fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":10,\"output_tokens\":2,\"total_tokens\":12}}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	base, err := (einomodel.Factory{}).New(context.Background(), einoadapter.ChatModelConfig{
		ModelAlias: "tenant-chat", Model: &aimodel.ResolvedModel{Protocol: aimodel.ProtocolOpenAI,
			BaseURL: server.URL, RemoteModelID: "fixture", Credential: "fixture-key", ModelType: aimodel.ModelTypeChat},
	})
	if err != nil {
		t.Fatal(err)
	}
	model, ok := base.(einoadapter.RuntimeModel)
	if !ok {
		t.Fatal("resolved model has no ADK bridge")
	}
	messages := []aimodelruntime.Message{{Role: aimodelruntime.RoleUser, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: "perform many lookups"}}}}
	tool := aimodelruntime.ToolDefinition{Name: "lookup", Description: "read fixture", Parameters: json.RawMessage(`{"type":"object","properties":{}}`)}
	var called int
	err = einoadapter.RunTurnLoop(context.Background(), func(ctx context.Context) (bool, error) {
		request := aimodelruntime.GenerateRequest{ModelAlias: "tenant-chat", Messages: messages}
		result, err := einoadapter.RunAgentTurn(ctx, model, request, []aimodelruntime.ToolDefinition{tool},
			einoadapter.MiddlewareConfig{ContextWindowTokens: 100000}, einoadapter.TurnCallbacks{
				AfterModel: func(_ context.Context, response aimodelruntime.GenerateResponse) error {
					parts := make([]aimodelruntime.ContentPart, 0, len(response.Output))
					for _, item := range response.Output {
						if item.Type == aimodelruntime.PartToolCall {
							parts = append(parts, aimodelruntime.ContentPart{Type: aimodelruntime.PartToolCall, ToolCallID: item.ToolCallID, ToolName: item.ToolName, Arguments: item.Arguments})
						}
					}
					if len(parts) > 0 {
						messages = append(messages, aimodelruntime.Message{Role: aimodelruntime.RoleAssistant, Content: parts})
					}
					return nil
				},
				ExecuteTool: func(_ context.Context, call aimodelruntime.OutputItem) error {
					called++
					messages = append(messages, aimodelruntime.Message{Role: aimodelruntime.RoleTool, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartToolResult, ToolCallID: call.ToolCallID, Result: json.RawMessage(`{"ok":true}`)}}})
					return nil
				},
			})
		if err != nil {
			return false, err
		}
		return result.Response.FinishReason == aimodelruntime.FinishToolCall, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if called != 51 || requests.Load() != 52 {
		t.Fatalf("calls=%d requests=%d, want 51 and 52", called, requests.Load())
	}
}

func TestEinoTurnLoopStopsOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{})
	finished := make(chan error, 1)
	go func() {
		finished <- einoadapter.RunTurnLoop(ctx, func(turnCtx context.Context) (bool, error) {
			close(started)
			<-turnCtx.Done()
			return false, turnCtx.Err()
		})
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("turn did not start")
	}
	cancel()
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("TurnLoop did not stop after cancellation")
	}
}
