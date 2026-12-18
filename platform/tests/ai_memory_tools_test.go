package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	"github.com/yzxingtu2026/ainp/platform/framework/runtimecontext"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/conversation"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/memory"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/tooling"
	"gorm.io/gorm"
)

// Share the migrated PostgreSQL lifecycle fixture and real Handle checks.
func exerciseMemoryTools(t *testing.T, db *gorm.DB, ctx context.Context, seed func(int, string, string, string) string) {
	t.Helper()
	exec := func(sql string, args ...any) {
		t.Helper()
		if err := db.Exec(sql, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	applyTestMigration(t, db, "0108_memory_read.sql")
	retriever := memory.NewMemoryRetrievalService(db, nil)
	fake := &lifecycleExtractor{key: "response_style", value: "条列", explicit: true}
	tool := memory.NewMemoryTool(retriever)
	tool.SetWriter(memory.NewMemoryExtractionService(db, fake))
	reg := memoryRegistry(t, tool)
	signer, err := aitool.NewHandleSigner(strings.Repeat("i", 32))
	if err != nil {
		t.Fatal(err)
	}
	svc := tooling.NewToolService(db, reg, signer, nil)
	ids := reg.DirectSlotIDs()
	for _, id := range ids {
		exec(`INSERT INTO ai_agent_tool_bindings(id,tenant_id,agent_id,tool_id,source,status,created_by) VALUES(?,'tenant-a','agent-a',?,'builtin','enabled','user-a')`, id, id)
	}
	allowed, _ := json.Marshal(ids)
	actor := *auth.MustFromContext(ctx)
	actor.SessionID = "memory-session"
	actor.AuthVersion = 1
	ctx = auth.WithContext(ctx, &actor)
	var scope tooling.ToolScope
	var trusted runtimecontext.TrustedRuntimeContext
	begin := func(num int, conversationID, text string) context.Context {
		run := seed(num, conversationID, text, "running")
		snap, _ := runtimecontext.NewTimeSnapshot(time.Now().UTC(), "Asia/Shanghai", "user_preference")
		trusted = runtimecontext.TrustedRuntimeContext{TenantID: "tenant-a", PrincipalID: "user-a", AgentID: "agent-a", AgentVersionID: "version-a", ConversationID: conversationID, RunID: run, AutoMemoryEnabled: true, Time: snap}
		raw, _ := json.Marshal(snap)
		exec(`UPDATE ai_agent_runs SET tool_permission_mode='auto',time_snapshot_json=? WHERE id=?`, raw, run)
		scope = tooling.ToolScope{ID: "scope-" + run, TenantID: actor.TenantID, PrincipalID: actor.PrincipalID, SessionID: actor.SessionID, Realm: string(auth.RealmTenant), AuthVersion: actor.AuthVersion, AgentRunID: &run, AllowedToolsJSON: allowed, ExpiresAt: time.Now().Add(time.Hour)}
		if err := tenant.GuardedDB(db).WithContext(ctx).Create(&scope).Error; err != nil {
			t.Fatal(err)
		}
		return runtimecontext.WithTrusted(ctx, &trusted)
	}
	call := 0
	invoke := func(c context.Context, id, args string) *aitool.Result {
		t.Helper()
		loaded, err := svc.Load(c, tooling.ToolLoadRequest{ScopeID: scope.ID, ToolIDs: []string{id}})
		if err != nil {
			t.Fatal(err)
		}
		call++
		result, err := svc.Execute(c, tooling.ToolExecuteRequest{Handle: loaded.(tooling.ToolLoadResponse).Tools[0].Handle, ToolCallID: fmt.Sprintf("memory-%d", call), Arguments: json.RawMessage(args)})
		if err != nil {
			t.Fatal(err)
		}
		r := result.(*aitool.Result)
		if r.Status != "completed" {
			t.Fatalf("%s failed: %s", id, r.ErrorCategory)
		}
		return r
	}
	c := begin(41, "b", "请记住我的回答风格是条列")
	if invoke(c, memory.SaveID, "{}").Data.(map[string]any)["saved"] != true {
		t.Fatal("missing committed save")
	}
	fake.value = "短句"
	c = begin(42, "c", "将回答风格从条列改为短句")
	if invoke(c, memory.UpdateID, "{}").Data.(map[string]any)["updated"] != true {
		t.Fatal("missing correction receipt")
	}
	c = begin(43, "e", "我的回答风格")
	var itemID string
	if err := db.Raw(`SELECT id FROM ai_memory_items WHERE attribute_key='response_style' AND status='active'`).Scan(&itemID).Error; err != nil || itemID == "" {
		t.Fatal("no active style")
	}
	arg := fmt.Sprintf(`{"id":%q}`, itemID)
	for _, tc := range []struct{ id, args string }{{memory.ReadID, arg}, {memory.HistoryID, arg}, {memory.ToolID, `{"query":"短句"}`}, {memory.ListID, `{"limit":20}`}} {
		result := invoke(c, tc.id, tc.args)
		raw, _ := json.Marshal(result)
		if !strings.Contains(string(raw), itemID) || strings.Contains(string(raw), "短句") || strings.Contains(string(raw), "条列") {
			t.Fatalf("invalid canonical result for %s", tc.id)
		}
		if tc.id == memory.HistoryID && !strings.Contains(string(raw), "source_revision") {
			t.Fatal("missing history")
		}
		hydrated, err := retriever.Retrieve(c, memory.MemoryRecallRequest{AgentID: "agent-a", Limit: 20, MaxTokens: 4000, ToolCallIDs: []string{fmt.Sprintf("memory-%d", call)}})
		found := false
		for _, item := range hydrated.Items {
			if item.ID == itemID && strings.Contains(item.Content, "短句") {
				found = true
			}
		}
		if err != nil || !found {
			t.Fatalf("model view failed for %s: %v", tc.id, err)
		}
	}
	t.Run("LiveCrossSession", func(t *testing.T) { exerciseMemoryLive(t, c, retriever) })
	denyAll := func(c context.Context) {
		t.Helper()
		for _, id := range ids {
			if _, err := svc.Load(c, tooling.ToolLoadRequest{ScopeID: scope.ID, ToolIDs: []string{id}}); err == nil {
				t.Fatalf("unauthorized load: %s", id)
			}
		}
	}
	bad := trusted
	bad.PrincipalID = "other"
	denyAll(runtimecontext.WithTrusted(c, &bad))
	bad = trusted
	bad.TenantID = "other"
	denyAll(runtimecontext.WithTrusted(c, &bad))
	bad = trusted
	bad.RunID = "unrelated"
	denyAll(runtimecontext.WithTrusted(c, &bad))
	exec("UPDATE ai_conversations SET temporary=true WHERE id='e'")
	denyAll(c)
	exec("UPDATE ai_conversations SET temporary=false WHERE id='e'")
	exec("UPDATE ai_agent_tool_bindings SET status='disabled' WHERE agent_id='agent-a'")
	denyAll(c)
	exec("UPDATE ai_agent_tool_bindings SET status='enabled' WHERE agent_id='agent-a'")
	exec("UPDATE ai_conversations SET memory_project_id='revoked' WHERE id='e'")
	denyAll(c)
	exec("UPDATE ai_conversations SET memory_project_id=NULL WHERE id='e'")
	exec(`UPDATE user_setting_values SET value_json='{"auto_memory_enabled":false}' WHERE id='pref'`)
	denyAll(c)
	exec(`UPDATE user_setting_values SET value_json='{"auto_memory_enabled":true}' WHERE id='pref'`)
	c = begin(44, "e", "记忆查询")
	for _, status := range []string{"expired", "deleted"} {
		exec("UPDATE ai_memory_items SET status=? WHERE id=?", status, itemID)
		for _, id := range []string{memory.ReadID, memory.HistoryID} {
			result := invoke(c, id, arg)
			if len(result.ResourceRefs) > 0 {
				t.Fatal("historical data escaped")
			}
		}
	}
}

func exerciseMemoryLive(t *testing.T, ctx context.Context, r *memory.MemoryRetrievalService) {
	cfg, ok := liveLLMFromEnv("AINP_TEST_LLM_", aimodel.ProtocolOpenAICompatible)
	if !ok {
		t.Skip("live LLM variables are incomplete")
	}
	m := newObservedLiveModel(t, cfg)
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	result, err := r.Retrieve(ctx, memory.MemoryRecallRequest{Query: "我的回答风格和称呼", Automatic: true, AgentID: "agent-a"})
	if err != nil {
		t.Fatal(err)
	}
	var items []conversation.MemoryRecallItem
	for _, i := range result.Items {
		items = append(items, conversation.MemoryRecallItem{Type: i.Type, Summary: i.Summary, Content: i.Content, Provenance: conversation.MemoryProvenanceRef{ItemID: i.ID, ItemRevision: i.Provenance.ItemRevision}})
	}
	body, _ := conversation.RenderMemoryView(items, nil, 2000)
	if !strings.Contains(body, "短句") {
		t.Fatal("prior session preference not recalled")
	}
	for _, tc := range []struct{ q, want string }{{"我之前指定的回答风格是什么？只说风格名称。", "短句"}, {"这一次忽略惯常风格，只输出：本次详细", "本次详细"}} {
		text := ""
		_, err := einoadapter.RunAgentTurn(ctx, m, aimodelruntime.GenerateRequest{ModelAlias: "live-regression", Messages: []aimodelruntime.Message{liveText(aimodelruntime.RoleUser, tc.q)}}, nil, einoadapter.MiddlewareConfig{ContextWindowTokens: 8192, MemoryRecall: func(context.Context, string) (string, error) { return body, nil }}, einoadapter.TurnCallbacks{AfterModel: func(_ context.Context, response aimodelruntime.GenerateResponse) error {
			for _, o := range response.Output {
				if o.Type == aimodelruntime.PartOutputText {
					text += o.Text
				}
			}
			return nil
		}, ExecuteTool: func(context.Context, aimodelruntime.OutputItem) error { return aimemory.ErrUnauthorized }})
		if err != nil || !strings.Contains(text, tc.want) {
			t.Fatalf("cross-session response mismatch (%s)", liveErrorDiagnostic(err))
		}
	}
}
