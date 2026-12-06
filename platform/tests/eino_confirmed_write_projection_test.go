package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
)

// The scripted provider stands in for a model while the canonical messages
// cross a confirmation boundary. Recreating the adapter after approval checks
// that the next worker only needs persisted messages to resume the model view.
func TestEinoSearchConfirmedWriteReadbackProjection(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" {
			t.Errorf("unexpected path %s", r.URL.Path)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		turn := requests.Add(1)
		if turn > 5 {
			t.Errorf("model exceeded five-turn bound")
			return
		}
		tools, ok := body["tools"].([]any)
		if !ok || len(tools) != map[bool]int{true: 1, false: 3}[turn == 1] {
			t.Errorf("turn %d lost activated tools: %v", turn, body["tools"])
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if turn == 5 {
			fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"Alias pr50-write-test is available.\"}\n\n")
		} else {
			name := []string{"meta__tool_search", "action__ai_alias_list", "action__ai_alias_upsert", "action__ai_alias_list"}[turn-1]
			args := "{}"
			if turn == 1 {
				args = `{"query":"select:action:ai.alias_list,action:ai.alias_upsert"}`
			}
			fmt.Fprintf(w, "data: {\"type\":\"response.output_item.done\",\"item\":{\"type\":\"function_call\",\"call_id\":\"call-%d\",\"name\":%q,\"arguments\":%q}}\n\n", turn, name, args)
		}
		fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":10,\"output_tokens\":2,\"total_tokens\":12}}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()
	newWorkerModel := func() einoadapter.RuntimeModel {
		m := newEinoTestModel(t, aimodel.ProtocolOpenAI, server.URL)
		native, ok := m.(einoadapter.RuntimeModel)
		if !ok {
			t.Fatal("model has no Eino runtime bridge")
		}
		return native
	}
	model := newWorkerModel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	messages := []aimodelruntime.Message{{Role: aimodelruntime.RoleUser, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: "Create pr50-write-test and verify it exists."}}}}
	search := aimodelruntime.ToolDefinition{Name: "meta__tool_search", Parameters: json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"}}}`)}
	list := aimodelruntime.ToolDefinition{Name: "action__ai_alias_list", Parameters: json.RawMessage(`{"type":"object","properties":{}}`)}
	upsert := aimodelruntime.ToolDefinition{Name: "action__ai_alias_upsert", Parameters: json.RawMessage(`{"type":"object","properties":{}}`)}
	searchResult := map[string]any{
		"scope_id": "scope-1", "items": []any{}, "newly_loaded_tool_ids": []string{"action:ai.alias_list", "action:ai.alias_upsert"},
		"tools": []any{map[string]any{"id": "action:ai.alias_list", "input_schema": strings.Repeat("schema-marker-", 1000)}},
	}
	appendResult := func(callID string, value any) {
		t.Helper()
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		messages = append(messages, aimodelruntime.Message{Role: aimodelruntime.RoleTool, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartToolResult, ToolCallID: callID, Result: raw}}})
	}
	var final string
	for turn := 1; turn <= 5; turn++ {
		request := aimodelruntime.GenerateRequest{ModelAlias: "tenant-chat", Messages: messages}
		if turn > 1 {
			input, err := model.EinoInput(request)
			if err != nil {
				t.Fatal(err)
			}
			last := input[len(input)-1]
			switch turn {
			case 2:
				if !strings.Contains(last.Content, "newly_loaded_tool_ids") || strings.Contains(last.Content, "schema-marker-") {
					t.Fatalf("search activation projection is incomplete or oversized: %s", last.Content)
				}
			case 4:
				if !strings.Contains(last.Content, "code: pr50-write-test") {
					t.Fatalf("confirmed write result missing on resumed worker: %s", last.Content)
				}
			case 5:
				if !strings.Contains(last.Content, "pr50-write-test") {
					t.Fatalf("readback missing before final answer: %s", last.Content)
				}
			}
		}
		definitions := []aimodelruntime.ToolDefinition{search}
		if turn > 1 {
			definitions = append(definitions, list, upsert)
		}
		result, err := einoadapter.RunAgentTurn(ctx, model, request, definitions,
			einoadapter.MiddlewareConfig{ContextWindowTokens: 100000, ReductionLength: 100000},
			einoadapter.TurnCallbacks{AfterModel: func(_ context.Context, answer aimodelruntime.GenerateResponse) error {
				for _, item := range answer.Output {
					if item.Type == aimodelruntime.PartToolCall {
						messages = append(messages, aimodelruntime.Message{Role: aimodelruntime.RoleAssistant, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartToolCall, ToolCallID: item.ToolCallID, ToolName: item.ToolName, Arguments: item.Arguments}}})
					} else if item.Type == aimodelruntime.PartOutputText {
						final += item.Text
					}
				}
				return nil
			}, ExecuteTool: func(_ context.Context, call aimodelruntime.OutputItem) error {
				switch turn {
				case 1:
					appendResult(call.ToolCallID, searchResult)
				case 2:
					appendResult(call.ToolCallID, &aitool.Result{Status: aitool.ResultStatusCompleted, Data: []any{}})
				case 3:
					return fmt.Errorf("waiting for confirmation")
				case 4:
					appendResult(call.ToolCallID, &aitool.Result{Status: aitool.ResultStatusCompleted, Data: []any{map[string]any{"code": "pr50-write-test"}}})
				default:
					return fmt.Errorf("unexpected tool call on final turn")
				}
				return nil
			}})
		if turn == 3 {
			if err == nil || result.Response.FinishReason != aimodelruntime.FinishToolCall {
				t.Fatalf("confirmation did not suspend the turn: response=%+v err=%v", result.Response, err)
			}
			appendResult("call-3", &aitool.Result{Status: aitool.ResultStatusCompleted, Data: map[string]any{"code": "pr50-write-test"}})
			model = newWorkerModel()
			continue
		}
		if err != nil {
			t.Fatalf("turn %d failed: %v", turn, err)
		}
	}
	if requests.Load() != 5 || final != "Alias pr50-write-test is available." {
		t.Fatalf("run did not finish after readback: calls=%d final=%q", requests.Load(), final)
	}
}
