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

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	agentpkg "github.com/yzxingtu2026/ainp/platform/modules/ai/agent"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/conversation"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/modelruntime"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/tooling"
)

type longLookup struct {
	*fakeRuntimeSlot
	calls atomic.Int32
}

func (l *longLookup) Definition() aitool.Definition {
	definition := l.fakeRuntimeSlot.Definition()
	definition.InputSchema = json.RawMessage(`{"type":"object","properties":{"step":{"type":"integer"}},"additionalProperties":false}`)
	return definition
}

func (l *longLookup) Metadata() aitool.RuntimeMetadata {
	meta := l.fakeRuntimeSlot.Metadata()
	meta.MaxCallsPerRun = 0
	return meta
}
func (l *longLookup) Execute(context.Context, aitool.LoadedTool, json.RawMessage) (*aitool.Result, error) {
	l.calls.Add(1)
	return &aitool.Result{Status: "completed", Summary: "lookup complete", Data: map[string]string{"observation": strings.Repeat("detail ", 420)}}, nil
}

// Drive both production entry points through their own context assembly and
// persistence. The loopback provider requests exactly 105 reads, then finishes.
func TestWorkflowAgentLongRunParity(t *testing.T) {
	for _, mode := range []string{"standalone", "workflow"} {
		t.Run(mode, func(t *testing.T) {
			f, token, slot := newLookupAgentFixture(t)
			var turns atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Tools  []json.RawMessage
					Stream bool
				}
				if json.NewDecoder(r.Body).Decode(&body) != nil {
					http.Error(w, "bad request", 400)
					return
				}
				delta := map[string]any{"role": "assistant", "content": "lookup summary"}
				reason := "stop"
				if len(body.Tools) > 0 {
					index := turns.Add(1)
					if index > 106 {
						http.Error(w, "unexpected turn", 400)
						return
					}
					if index <= 105 {
						reason = "tool_calls"
						arguments := fmt.Sprintf(`{"step":%d}`, index)
						delta = map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"id": fmt.Sprintf("lookup-%d", index), "index": 0, "type": "function", "function": map[string]string{"name": tooling.ModelToolName(slot.id), "arguments": arguments}}}}
					} else {
						delta["content"] = "done"
					}
				}
				contentKey, object := "message", "chat.completion"
				if body.Stream {
					contentKey, object = "delta", "chat.completion.chunk"
				}
				response := map[string]any{"id": "fixture", "object": object, "choices": []any{map[string]any{contentKey: delta, "index": 0, "finish_reason": reason}}, "usage": map[string]int{"prompt_tokens": 3600, "completion_tokens": 15, "total_tokens": 3615}}
				raw, _ := json.Marshal(response)
				if body.Stream {
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", raw)
				} else {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write(raw)
				}
			}))
			defer server.Close()
			if err := f.fresh().Model(&modelruntime.Provider{}).Where("code=?", "test-provider").Update("base_url", server.URL).Error; err != nil {
				t.Fatal(err)
			}
			if err := f.fresh().Model(&modelruntime.Deployment{}).Where("code=?", "test-chat").Update("limits_json", json.RawMessage(`{"context_window":5000,"max_output_tokens":512}`)).Error; err != nil {
				t.Fatal(err)
			}
			var id string
			if mode == "workflow" {
				_, row, err := executeModelWorkflow(t, f, token, "agent", map[string]any{"mode": "reference", "agent_code": "exec-agent", "agent_version": 1, "arguments": map[string]string{"message": "look up details"}}, "")
				if err != nil {
					t.Fatal(err)
				}
				var answer struct {
					ID   string `json:"agent_run_id"`
					Text string
				}
				if json.Unmarshal(row.OutputJSON, &answer) != nil || answer.Text != "done" {
					t.Fatal("workflow answer missing")
				}
				id = answer.ID
			} else {
				id = executeLookupConversation(t, f)
			}
			var run conversation.AgentRun
			if err := f.fresh().First(&run, "id=?", id).Error; err != nil {
				t.Fatal(err)
			}
			t.Logf("status=%s turns=%d tools=%d compactions=%d tokens=%d", run.Status, turns.Load(), slot.calls.Load(), run.Compactions, run.InputTokens+run.OutputTokens)
			if run.Status != "completed" || turns.Load() != 106 || slot.calls.Load() != 105 || run.ToolCalls != 105 || run.Compactions <= 10 || run.InputTokens+run.OutputTokens <= 5000 {
				t.Fatal("long task did not meet the contract")
			}
		})
	}
}

func newLookupAgentFixture(t *testing.T) (*sandboxExecFixture, string, *longLookup) {
	t.Helper()
	f := workflowModelFixture(t)
	token := workflowOwnerToken(t, f)
	grantWorkflowChat(t, f)
	seedWorkflowChat(t, f, true)
	slot := &longLookup{fakeRuntimeSlot: &fakeRuntimeSlot{id: "builtin:test.lookup", runtimeRef: "test.lookup", visible: true, direct: true}}
	if err := f.platform.App.ToolRegistry.RegisterSlot(slot); err != nil {
		t.Fatal(err)
	}
	if err := f.platform.App.ToolRegistry.Refresh(f.ownerCtx); err != nil {
		t.Fatal(err)
	}
	if err := f.fresh().Model(&agentpkg.Agent{}).Where("id=?", "agent-exec").Updates(map[string]any{"contract_key": "", "contract_version": ""}).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.fresh().Create(&agentpkg.AgentToolBinding{ID: uuid.NewString(), TenantID: "tenant-a", AgentID: "agent-exec", ToolID: slot.id, Status: "enabled"}).Error; err != nil {
		t.Fatal(err)
	}
	return f, token, slot
}

func executeLookupConversation(t *testing.T, f *sandboxExecFixture) string {
	t.Helper()
	svc := conversation.NewConversationService(f.platform.DB, nil)
	c, err := svc.Create(f.ownerCtx, conversation.ConversationCreateRequest{AgentID: "agent-exec", AgentVersionID: "version-exec"})
	if err != nil {
		t.Fatal(err)
	}
	cid := c.(conversation.Conversation).ID
	actor := *auth.MustFromContext(f.ownerCtx)
	actor.IdempotencyKey = uuid.NewString()
	ctx := auth.WithContext(t.Context(), &actor)
	msg, err := svc.CreateMessage(ctx, conversation.MessageCreateRequest{ConversationID: cid, Role: "user", Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: "look up details"}}})
	if err != nil {
		t.Fatal(err)
	}
	runtime := f.platform.App.WorkflowAgent.(*conversation.AgentRuntimeService)
	started, err := runtime.Start(ctx, conversation.AgentRunStartRequest{ConversationID: cid, TriggerMessageID: msg.(conversation.ConversationMessage).ID})
	if err != nil {
		t.Fatal(err)
	}
	id := started.(conversation.AgentRun).ID
	if err = runtime.Execute(ctx, id, "long-test-worker"); err != nil {
		t.Fatal(err)
	}
	return id
}
