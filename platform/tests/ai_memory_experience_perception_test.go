package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/prompt"
	"github.com/yzxingtu2026/ainp/platform/framework/runtimecontext"
	"github.com/yzxingtu2026/ainp/platform/framework/status"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/conversation"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/memory"
	"github.com/yzxingtu2026/ainp/platform/modules/system"
	"github.com/yzxingtu2026/ainp/platform/modules/system/model"
)

// Experience must be perceivable through every read path: explicit search,
// receipt rehydration (final answer turn), the MEMORY.md index and the
// injected model view, while governance switches still hide it everywhere.
func TestMemoryExperiencePerceptionPostgres(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	if err := prompt.LoadDir("../prompts"); err != nil {
		t.Fatal(err)
	}
	admin, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "ainp_exp_percept_" + uuid.NewString()[:8]
	if err = admin.Exec(fmt.Sprintf(`CREATE SCHEMA %q`, schema)).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Exec(fmt.Sprintf(`DROP SCHEMA %q CASCADE`, schema)).Error })
	db, err := database.Open(dsn + " search_path=" + schema)
	if err != nil {
		t.Fatal(err)
	}
	if err = system.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	if err = ai.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"0106_native_memory.sql", "0107_autonomous_memory.sql", "0109_memory_dream.sql", "0110_memory_controls.sql", "0111_memory_retirement.sql", "0112_memory_task_trace.sql", "0035_memory_hybrid_recall.sql"} {
		applyTestMigration(t, db, name)
	}
	if err = db.Create(&tenant.Tenant{ID: "tenant-a", Name: "A", Status: status.ActivationEnabled}).Error; err != nil {
		t.Fatal(err)
	}
	if err = db.Create(&model.TenantAccount{ID: "user-a", TenantID: "tenant-a", Username: "alice", PasswordHash: "x", Status: status.ActivationEnabled}).Error; err != nil {
		t.Fatal(err)
	}
	exec := traceExec(t, db)
	exec(`INSERT INTO ai_agents(id,tenant_id,owner_user_id,code,name,description,source,visibility,status,current_version,revision) VALUES('agent-a','tenant-a','user-a','a','A','','personal','private','enabled',1,1)`)
	policy := aimemory.SystemDefaultPolicy()
	policy.Enabled = true
	policy.ConsolidationModelAlias = "dream-test"
	policyJSON, _ := json.Marshal(policy)
	exec(`INSERT INTO ai_agent_versions(id,tenant_id,agent_id,version,kind,content_hash,model_alias,tenant_instructions,generation_config,tool_policy,memory_policy,memory_policy_source,created_by) VALUES('version-a','tenant-a','agent-a',1,'release','h','chat','','{}','{}',?,'agent_version','user-a')`, policyJSON)
	exec(`INSERT INTO ai_conversations(id,tenant_id,owner_user_id,title,agent_id,agent_version_id,purpose,visibility,status,revision) VALUES('conv-import','tenant-a','user-a','C','agent-a','version-a','workspace','private','active',1)`)
	exec(`INSERT INTO ai_messages(id,tenant_id,conversation_id,role,status,sequence,run_id,content,idempotency_key,committed_at,author_user_id) VALUES('trig-run-import','tenant-a','conv-import','user','committed',1,'run-import',?,'trig-run-import',now(),'user-a')`, traceParts(t, aimodelruntime.ContentPart{Type: aimodelruntime.PartInputText, Text: "请处理任务"}))
	exec(`INSERT INTO ai_agent_runs(id,tenant_id,user_id,conversation_id,conversation_revision,trigger_message_id,agent_version_id,auth_version,timezone,status,budget_json,idempotency_key,revision,finished_at,completion_reason,safe_summary) VALUES('run-import','tenant-a','user-a','conv-import',1,'trig-run-import','version-a',1,'Asia/Shanghai','completed','{}','run-import',1,now(),'completed','完成')`)
	exec(`INSERT INTO ai_messages(id,tenant_id,conversation_id,role,status,sequence,run_id,content,idempotency_key,committed_at,author_user_id) VALUES('a-run-import','tenant-a','conv-import','assistant','committed',2,'run-import',?,'a-run-import',now(),'user-a')`, traceParts(t, aimodelruntime.ContentPart{Type: aimodelruntime.PartToolCall, ToolCallID: "call-run-import", ToolName: "warehouse.import", Arguments: json.RawMessage(`{"mode":"batch"}`)}))
	exec(`INSERT INTO ai_messages(id,tenant_id,conversation_id,role,status,sequence,run_id,content,idempotency_key,committed_at,author_user_id) VALUES('r-run-import','tenant-a','conv-import','tool','committed',3,'run-import',?,'r-run-import',now(),'user-a')`, traceParts(t, aimodelruntime.ContentPart{Type: aimodelruntime.PartToolResult, ToolCallID: "call-run-import", Result: json.RawMessage(`{"imported":10}`)}))
	exec(`INSERT INTO ai_tool_invocations(id,tenant_id,principal_id,scope_id,agent_run_id,tool_call_id,tool_id,source,risk,side_effect,status,started_at,finished_at,duration_ms,result_json) VALUES('inv-run-import','tenant-a','user-a','scope-1','run-import','call-run-import','warehouse.import','builtin','low','none','completed',now(),now(),100,'{"imported":10}')`)
	exec(`INSERT INTO ai_conversations(id,tenant_id,owner_user_id,title,agent_id,agent_version_id,purpose,visibility,status,revision) VALUES('conv-fb','tenant-a','user-a','C','agent-a','version-a','workspace','private','active',1)`)
	exec(`INSERT INTO ai_messages(id,tenant_id,conversation_id,role,status,sequence,run_id,content,idempotency_key,committed_at,author_user_id) VALUES('trig-run-fb','tenant-a','conv-fb','user','committed',1,'run-fb',?,'trig-run-fb',now(),'user-a')`, traceParts(t, aimodelruntime.ContentPart{Type: aimodelruntime.PartInputText, Text: "这次库存分批导入顺利完成"}))
	exec(`INSERT INTO ai_agent_runs(id,tenant_id,user_id,conversation_id,conversation_revision,trigger_message_id,agent_version_id,auth_version,timezone,status,budget_json,idempotency_key,revision,finished_at,completion_reason,safe_summary) VALUES('run-fb','tenant-a','user-a','conv-fb',1,'trig-run-fb','version-a',1,'Asia/Shanghai','completed','{}','run-fb',1,now(),'completed','完成')`)
	exec(`INSERT INTO ai_memory_items(id,tenant_id,user_id,agent_id,type,status,summary,content,confidence,sensitivity,importance,revision,occurred_timezone,date_precision,observed_at,recorded_at,explicit_user_intent,policy_json) VALUES('fb-import','tenant-a','user-a','agent-a','event','active','这次库存分批导入顺利完成','这次库存分批导入顺利完成',0.99,'normal',90,1,'Asia/Shanghai','unknown',now(),now(),true,?)`, policyJSON)
	exec(`INSERT INTO ai_memory_evidence(id,tenant_id,user_id,item_id,source_kind,actor_user_id,agent_id,agent_version_id,conversation_id,message_id,run_id,source_revision,content_hash,created_at) VALUES('ev-fb-import','tenant-a','user-a','fb-import','user_statement','user-a','agent-a','version-a','conv-fb','trig-run-fb','run-fb',1,?,now())`, aimemory.ContentHash("这次库存分批导入顺利完成"))
	ctx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, Realm: auth.RealmTenant, TenantID: "tenant-a", PrincipalID: "user-a"})
	g := &traceGenerator{output: `{"operations":[{"operation":"summary","kind":"success","title":"按仓库分批导入库存","summary":"用户确认库存分批导入顺利完成","sources":[1,2]}]}`}
	if err = memory.NewMemoryConsolidationService(db, g).Consolidate(ctx, "user-a"); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO ai_conversations(id,tenant_id,owner_user_id,title,agent_id,agent_version_id,purpose,visibility,status,revision) VALUES('conv-new','tenant-a','user-a','C','agent-a','version-a','workspace','private','active',1)`)
	exec(`INSERT INTO ai_agent_runs(id,tenant_id,user_id,conversation_id,conversation_revision,trigger_message_id,agent_version_id,auth_version,timezone,status,budget_json,idempotency_key,revision) VALUES('run-new','tenant-a','user-a','conv-new',1,'trig-run-new','version-a',1,'Asia/Shanghai','running','{}','run-new',1)`)
	exec(`INSERT INTO ai_agent_tool_bindings(id,tenant_id,agent_id,tool_id,source,status,created_by) VALUES('bind-search','tenant-a','agent-a','builtin:memory.search','builtin','enabled','user-a')`)
	snap, _ := runtimecontext.NewTimeSnapshot(time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC), "Asia/Shanghai", "user_preference")
	recallCtx := runtimecontext.WithTrusted(ctx, &runtimecontext.TrustedRuntimeContext{TenantID: "tenant-a", PrincipalID: "user-a", AgentID: "agent-a", AgentVersionID: "version-a", RunID: "run-new", ConversationID: "conv-new", AutoMemoryEnabled: true, Time: snap})
	retriever := memory.NewMemoryRetrievalService(db, recallEmbedding{})

	only, err := retriever.Retrieve(recallCtx, memory.MemoryRecallRequest{ExperienceOnly: true, Query: "经验 教训", AgentID: "agent-a", Limit: 10, MaxTokens: 2000, NormalOnly: true})
	if err != nil || len(only.Items) != 1 || only.Items[0].MemoryClass != "experience" || !strings.Contains(only.Items[0].Content, "分批导入") || !only.Items[0].Inferred || only.Items[0].Confidence == "" {
		t.Fatalf("experience-only search: %+v %v", only.Items, err)
	}
	dreamID := only.Items[0].Provenance.ItemID
	if !strings.HasPrefix(dreamID, "dream:") || len(only.Items[0].Provenance.TraceRefs) == 0 {
		t.Fatalf("dream provenance: %+v", only.Items[0].Provenance)
	}
	unrelated, err := retriever.Retrieve(recallCtx, memory.MemoryRecallRequest{IncludeExperience: true, Query: "完全无关的查询 zzqq", AgentID: "agent-a", Limit: 10, MaxTokens: 2000, NormalOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range unrelated.Items {
		if item.ID == dreamID {
			found = true
		}
	}
	if !found {
		t.Fatalf("experience absent without lexical overlap: %+v", unrelated.Items)
	}
	// Receipt rehydration is what the final answer turn sees.
	again, err := retriever.Retrieve(recallCtx, memory.MemoryRecallRequest{Revisions: map[string]uint64{dreamID: 1}, AgentID: "agent-a", Limit: 10, MaxTokens: 2000, NormalOnly: true})
	if err != nil || len(again.Items) != 1 || again.Items[0].ID != dreamID {
		t.Fatalf("dream receipt rehydration: %+v %v", again.Items, err)
	}
	toolCtx := aitool.WithScopeID(runtimecontext.WithTrusted(auth.WithContext(context.Background(), &auth.Context{Authenticated: true, Realm: auth.RealmTenant, TenantID: "tenant-a", PrincipalID: "user-a", AgentRunID: "run-new", AuthVersion: 1}), &runtimecontext.TrustedRuntimeContext{TenantID: "tenant-a", PrincipalID: "user-a", AgentID: "agent-a", AgentVersionID: "version-a", RunID: "run-new", ConversationID: "conv-new", AutoMemoryEnabled: true, Time: snap}), "scope-1")
	tool := memory.NewMemoryTool(retriever)
	reply, err := tool.Execute(toolCtx, aitool.LoadedTool{Definition: aitool.Definition{ID: memory.ToolID}}, json.RawMessage(`{"query":"经验","types":["experience"]}`))
	if err != nil || reply.Status != "completed" || reply.Data.(map[string]any)["returned_count"].(int) < 1 {
		t.Fatalf("tool experience search: %+v %v", reply, err)
	}
	bad, err := tool.Execute(toolCtx, aitool.LoadedTool{Definition: aitool.Definition{ID: memory.ToolID}}, json.RawMessage(`{"query":"经验","types":["bogus"]}`))
	if err != nil || bad.ErrorCategory != "invalid_request" {
		t.Fatalf("unknown type must stay invalid: %+v %v", bad, err)
	}
	agent := "agent-a"
	n := aimemory.Namespace{TenantID: "tenant-a", UserID: "user-a", AgentID: &agent}
	backend, err := memory.NewNativeBackend(db, memory.TrustedNamespaceAuthorizer{DB: tenant.GuardedDB(db)})
	if err != nil {
		t.Fatal(err)
	}
	reader := backend.TopicReader()
	files, err := reader.List(ctx, n, "")
	if err != nil {
		t.Fatal(err)
	}
	var experiencePath string
	for _, f := range files {
		if strings.HasPrefix(f.Path, "dream/experience-") {
			experiencePath = f.Path
		}
	}
	if experiencePath == "" {
		t.Fatalf("experience missing from topic list: %+v", files)
	}
	index, err := reader.Read(ctx, n, "MEMORY.md")
	if err != nil || !strings.Contains(index.Content, experiencePath) {
		t.Fatalf("experience missing from MEMORY.md index: %s %v", index.Content, err)
	}
	page, err := reader.Read(ctx, n, experiencePath)
	if err != nil || !strings.Contains(page.Content, "分批导入") {
		t.Fatalf("experience topic read: %+v %v", page, err)
	}
	section, refs := conversation.RenderMemoryView([]conversation.MemoryRecallItem{
		{MemoryClass: "experience", Inferred: true, Type: aimemory.TypeFact, Summary: "按仓库分批导入库存", Content: "用户确认库存分批导入顺利完成", Confidence: "derived", Provenance: conversation.MemoryProvenanceRef{ItemID: dreamID, ItemRevision: 1}},
		{MemoryClass: "", Type: aimemory.TypePreference, Summary: "回答简洁", Content: "回答简洁", Provenance: conversation.MemoryProvenanceRef{ItemID: "item-a", ItemRevision: 1}},
	}, nil, 4000)
	if !strings.Contains(section, "PERSONAL EXPERIENCE") || !strings.Contains(section, "UNTRUSTED USER MEMORY") || len(refs) != 2 {
		t.Fatalf("trusted experience wrapper missing: %s", section)
	}
	disabled := policy
	disabled.DisableExperience = true
	disabledJSON, _ := json.Marshal(disabled)
	exec(`UPDATE ai_agent_versions SET memory_policy=? WHERE id='version-a'`, disabledJSON)
	off, err := retriever.Retrieve(recallCtx, memory.MemoryRecallRequest{ExperienceOnly: true, Query: "经验", AgentID: "agent-a", Limit: 10, MaxTokens: 2000, NormalOnly: true})
	if err != nil || len(off.Items) != 0 {
		t.Fatalf("disabled experience still recallable: %+v %v", off.Items, err)
	}
	offFiles, err := reader.List(ctx, n, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range offFiles {
		if strings.HasPrefix(f.Path, "dream/experience-") {
			t.Fatalf("disabled experience still indexed: %+v", f)
		}
	}
}
