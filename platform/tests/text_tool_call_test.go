package tests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/fixture"
	"github.com/yzxingtu2026/ainp/platform/framework/prompt"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/conversation"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/modelruntime"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/tooling"
)

const qwenCall = `<tool_call><function=tool.search><parameter=arguments>{"query":"sample"}</parameter><parameter=name>tool.search</parameter></function></tool_call>`
const anthropicCall = `<function_calls><invoke name="tool.search"><parameter name="query">sample</parameter><parameter name="capability_domain">domain</parameter></invoke></function_calls>`

func TestTextToolCallWholeAnswer(t *testing.T) {
	for _, value := range []string{qwenCall, anthropicCall, " \n" + qwenCall + "\n" + qwenCall,
		"<function_calls>\n<invoke name='lookup'>\n<parameter name='key'>a < b\n& value</parameter>\n</invoke><invoke name='lookup'></invoke>\n</function_calls>"} {
		if !einoadapter.IsTextToolCall(value) {
			t.Errorf("missed envelope %q", value)
		}
	}
	for _, value := range []string{"", "ordinary reply", "example: " + qwenCall, anthropicCall + " is one example",
		"```xml\n" + anthropicCall + "\n```", qwenCall + "\nversus\n" + qwenCall,
		"<function_calls>example</function_calls>", "<tool_call></tool_call>", strings.TrimSuffix(qwenCall, "</tool_call>"),
		strings.Replace(anthropicCall, "</invoke>", "", 1), strings.Replace(qwenCall, "<function=tool.search>", "<function>", 1)} {
		if einoadapter.IsTextToolCall(value) {
			t.Errorf("matched ordinary or incomplete text %q", value)
		}
	}
}

func TestTextToolCallWithdrawnTurnRejectsNativeCall(t *testing.T) {
	_, err := einoadapter.RunAgentTurn(t.Context(), fixture.NewScriptedTurnModel("lookup", "{}"),
		aimodelruntime.GenerateRequest{}, nil, einoadapter.MiddlewareConfig{ContextWindowTokens: 8192}, einoadapter.TurnCallbacks{
			AfterModel: func(context.Context, aimodelruntime.GenerateResponse) error {
				t.Error("persisted withdrawn call")
				return nil
			},
			ExecuteTool: func(context.Context, aimodelruntime.OutputItem) error { t.Error("executed withdrawn call"); return nil },
		})
	var runtimeErr *aimodelruntime.RuntimeError
	if !errors.As(err, &runtimeErr) || runtimeErr.Category != aimodelruntime.ErrorResponseMismatch {
		t.Fatalf("expected protocol failure, got %v", err)
	}
}

func TestTextToolCallRunParity(t *testing.T) {
	const answer = "当前操作无法完成。"
	for _, mode := range []string{"standalone", "workflow"} {
		for _, tc := range []struct {
			name    string
			replies []string
			status  string
			tools   int32
		}{
			{"corrected", []string{qwenCall, "native", "已完成查询。"}, "completed", 1},
			{"stop", []string{anthropicCall, qwenCall, anthropicCall, qwenCall, answer}, "completed", 0},
			{"failed", []string{qwenCall, anthropicCall, "native", anthropicCall, qwenCall, anthropicCall}, "failed", 1},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				f, token, slot := newLookupAgentFixture(t)
				var calls atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					index := int(calls.Add(1)) - 1
					var body struct {
						Tools    []json.RawMessage
						Messages []struct {
							Role    string
							Content json.RawMessage
						}
					}
					if index >= len(tc.replies) || json.NewDecoder(r.Body).Decode(&body) != nil {
						http.Error(w, "unexpected request", http.StatusBadRequest)
						return
					}
					hits := 0
					for _, item := range tc.replies[:index] {
						if item == qwenCall || item == anthropicCall {
							hits++
						}
					}
					var instructions string
					for _, m := range body.Messages {
						// Decode JSON so escaped angle brackets are also checked.
						var content string
						_ = json.Unmarshal(m.Content, &content)
						if strings.Contains(content, qwenCall) || strings.Contains(content, anthropicCall) {
							t.Errorf("turn %d replayed protocol text", index+1)
						}
						if m.Role == "system" {
							instructions += content
						}
					}
					correct := hits <= 3 && index > 0 && tc.replies[index-1] != "native"
					if (len(body.Tools) == 0) != (hits > 3) || strings.Contains(instructions, prompt.MustGet("ai/text-tool-call-stop")) != (hits > 3) || strings.Contains(instructions, prompt.MustGet("ai/text-tool-call-correct")) != correct {
						t.Errorf("turn %d unexpected correction or tool projection (detections=%d tools=%d)", index+1, hits, len(body.Tools))
					}
					reply := tc.replies[index]
					delta := map[string]any{"role": "assistant", "content": reply}
					reason := "stop"
					if reply == "native" {
						reason = "tool_calls"
						delta = map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"id": "native-read", "index": 0, "type": "function", "function": map[string]string{"name": tooling.ModelToolName(slot.id), "arguments": `{"step":1}`}}}}
					}
					raw, _ := json.Marshal(map[string]any{"id": "fixture", "object": "chat.completion.chunk", "choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": reason}}})
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", raw)
				}))
				defer server.Close()
				if err := f.fresh().Model(&modelruntime.Provider{}).Where("code=?", "test-provider").Update("base_url", server.URL).Error; err != nil {
					t.Fatal(err)
				}

				var run conversation.AgentRun
				final := tc.replies[len(tc.replies)-1]
				if mode == "workflow" {
					parent, node, err := executeModelWorkflow(t, f, token, "agent", map[string]any{"mode": "reference", "agent_code": "exec-agent", "agent_version": 1, "arguments": map[string]string{"message": "look up details"}}, "")
					if (err != nil) != (tc.status == "failed") {
						t.Fatalf("workflow result: %v", err)
					}
					if err := f.fresh().First(&run, "workflow_run_id=?", parent.ID).Error; err != nil {
						t.Fatal(err)
					}
					var output struct{ Text string }
					if tc.status == "completed" && (json.Unmarshal(node.OutputJSON, &output) != nil || output.Text != final) {
						t.Fatal("incorrect workflow final answer")
					}
				} else {
					id := executeLookupConversation(t, f)
					if err := f.fresh().First(&run, "id=?", id).Error; err != nil {
						t.Fatal(err)
					}
					var messages []conversation.ConversationMessage
					if err := f.fresh().Where("run_id=? AND role='assistant'", id).Find(&messages).Error; err != nil {
						t.Fatal(err)
					}
					finals := 0
					for _, msg := range messages {
						var parts []aimodelruntime.ContentPart
						if err := json.Unmarshal(msg.Content, &parts); err != nil {
							t.Fatal(err)
						}
						for _, part := range parts {
							if part.Type == aimodelruntime.PartOutputText && part.Text != "" {
								finals++
								if tc.status != "completed" || part.Text != final {
									t.Fatal("unexpected committed assistant text")
								}
							}
						}
					}
					if tc.status == "completed" && finals != 1 {
						t.Fatalf("got %d final messages", finals)
					}
				}
				if run.Status != tc.status || slot.calls.Load() != tc.tools || int(calls.Load()) != len(tc.replies) {
					t.Fatalf("status=%s executed=%d turns=%d", run.Status, slot.calls.Load(), calls.Load())
				}
				if tc.status == "failed" {
					category := string(aimodelruntime.ErrorTextToolCall)
					if run.ErrorCategory != category || run.TerminalMessageID != nil {
						t.Fatalf("category=%q terminal_message=%v", run.ErrorCategory, run.TerminalMessageID)
					}
					var step conversation.AgentStep
					if err := f.fresh().Where("run_id=?", run.ID).Order("step_index DESC").First(&step).Error; err != nil || step.Status != "failed" || step.ErrorCategory != category {
						t.Fatalf("last step=%s category=%q error=%v", step.Status, step.ErrorCategory, err)
					}
					var completed int64
					if err := f.fresh().Model(&conversation.AgentRunEvent{}).Where("run_id=? AND type=?", run.ID, "run.completed").Count(&completed).Error; err != nil || completed != 0 {
						t.Fatalf("run.completed events=%d error=%v", completed, err)
					}
				}
			})
		}
	}
}
