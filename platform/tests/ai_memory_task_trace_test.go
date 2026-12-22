package tests

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/prompt"
	"github.com/yzxingtu2026/ainp/platform/framework/runtimecontext"
	"github.com/yzxingtu2026/ainp/platform/framework/status"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/memory"
	"github.com/yzxingtu2026/ainp/platform/modules/system"
	"github.com/yzxingtu2026/ainp/platform/modules/system/model"
	"gorm.io/gorm"
)

type traceGenerator struct {
	calls  int
	inputs []string
	output string
	before func() error
}

func (g *traceGenerator) Generate(_ context.Context, r aimodelruntime.GenerateRequest) (any, error) {
	g.calls++
	g.inputs = append(g.inputs, r.Messages[0].Content[0].Text)
	if g.before != nil {
		if err := g.before(); err != nil {
			return nil, err
		}
	}
	return aimodelruntime.GenerateResponse{FinishReason: aimodelruntime.FinishCompleted, Output: []aimodelruntime.OutputItem{{Type: aimodelruntime.PartOutputText, Text: g.output}}}, nil
}

func traceExec(t *testing.T, db *gorm.DB) func(string, ...any) {
	t.Helper()
	return func(q string, args ...any) {
		t.Helper()
		if err := db.Exec(q, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func traceParts(t *testing.T, parts ...aimodelruntime.ContentPart) string {
	t.Helper()
	body, err := json.Marshal(parts)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func tracePtr(value string) *string { return &value }

// insertImportTrajectory builds one completed task with a failed bulk call,
// a corrected retry, an unrelated lookup and a final observable state.
func insertImportTrajectory(t *testing.T, db *gorm.DB, runID, convID string, temporary bool) {
	t.Helper()
	exec := traceExec(t, db)
	exec(`INSERT INTO ai_conversations VALUES('t',?,'u','a','v','active','workspace',?,NULL)`, convID, temporary)
	exec(`INSERT INTO ai_messages(tenant_id,id,conversation_id,role,status,author_user_id,committed_at,run_id,sequence,content) VALUES('t',?,?,'user','committed','u',now(),?,1,?)`,
		"trig-"+runID, convID, runID, traceParts(t, aimodelruntime.ContentPart{Type: aimodelruntime.PartInputText, Text: "帮我把库存表导入系统"}))
	exec(`INSERT INTO ai_agent_runs(tenant_id,id,user_id,conversation_id,agent_version_id,trigger_message_id,status,auth_version,conversation_revision,completion_reason,safe_summary) VALUES('t',?,'u',?,'v',?,'completed',1,3,'completed','导入完成')`,
		runID, convID, "trig-"+runID)
	msg := func(id string, seq int, role string, parts ...aimodelruntime.ContentPart) {
		exec(`INSERT INTO ai_messages(tenant_id,id,conversation_id,role,status,author_user_id,committed_at,run_id,sequence,content) VALUES('t',?,?,'assistant','committed',NULL,now(),?,?,?)`,
			id, convID, runID, seq, traceParts(t, parts...))
		if role == "tool" {
			exec(`UPDATE ai_messages SET role='tool' WHERE id=?`, id)
		}
	}
	msg("m-"+runID+"-1", 2, "assistant", aimodelruntime.ContentPart{Type: aimodelruntime.PartToolCall, ToolCallID: "call-1", ToolName: "warehouse.import", Arguments: json.RawMessage(`{"mode":"bulk"}`)})
	msg("m-"+runID+"-2", 3, "tool", aimodelruntime.ContentPart{Type: aimodelruntime.PartToolResult, ToolCallID: "call-1", Result: json.RawMessage(`{"error":"timeout"}`)})
	msg("m-"+runID+"-3", 4, "assistant", aimodelruntime.ContentPart{Type: aimodelruntime.PartToolCall, ToolCallID: "call-2", RetryOfToolCallID: "call-1", ToolName: "warehouse.import", Arguments: json.RawMessage(`{"mode":"batch","batch_size":10}`)})
	msg("m-"+runID+"-4", 5, "tool", aimodelruntime.ContentPart{Type: aimodelruntime.PartToolResult, ToolCallID: "call-2", Result: json.RawMessage(`{"imported":10}`)})
	msg("m-"+runID+"-5", 6, "assistant", aimodelruntime.ContentPart{Type: aimodelruntime.PartToolCall, ToolCallID: "call-3", ToolName: "catalog.search", Arguments: json.RawMessage(`{"q":"库存"}`)})
	msg("m-"+runID+"-6", 7, "tool", aimodelruntime.ContentPart{Type: aimodelruntime.PartToolResult, ToolCallID: "call-3", Result: json.RawMessage(`{"hits":2}`)})
	msg("m-"+runID+"-7", 8, "assistant", aimodelruntime.ContentPart{Type: aimodelruntime.PartOutputText, Text: "已按仓库分批导入完成"})
	inv := func(id, call, tool, state, category, result string) {
		exec(`INSERT INTO ai_tool_invocations(tenant_id,id,principal_id,agent_run_id,tool_call_id,tool_id,source,status,error_category,started_at,finished_at,duration_ms,result_json,risk,side_effect) VALUES('t',?,'u',?,?,?,'builtin',?,?,now(),now(),1000,?,'low','none')`,
			id, runID, call, tool, state, category, result)
	}
	inv("inv-"+runID+"-1", "call-1", "warehouse.import", "failed", "timeout", `{"error":"timeout"}`)
	inv("inv-"+runID+"-2", "call-2", "warehouse.import", "completed", "", `{"imported":10}`)
	inv("inv-"+runID+"-3", "call-3", "catalog.search", "completed", "", `{"hits":2}`)
}

func insertFeedbackFact(t *testing.T, db *gorm.DB, itemID, runID, convID, text string) {
	t.Helper()
	exec := traceExec(t, db)
	exec(`INSERT INTO ai_conversations VALUES('t',?,'u','a','v','active','workspace',false,NULL)`, convID)
	exec(`INSERT INTO ai_messages(tenant_id,id,conversation_id,role,status,author_user_id,committed_at,run_id,sequence,content) VALUES('t',?,?,'user','committed','u',now(),?,1,?)`,
		"trig-"+runID, convID, runID, traceParts(t, aimodelruntime.ContentPart{Type: aimodelruntime.PartInputText, Text: text}))
	exec(`INSERT INTO ai_agent_runs(tenant_id,id,user_id,conversation_id,agent_version_id,trigger_message_id,status,auth_version) VALUES('t',?,'u',?,'v',?,'completed',1)`, runID, convID, "trig-"+runID)
	exec(`INSERT INTO ai_memory_items(tenant_id,user_id,id,agent_id,type,status,summary,content,confidence,sensitivity,importance,revision,date_precision,observed_at,recorded_at,explicit_user_intent,policy_json) VALUES('t','u',?,'a','event','active',?,?,0.99,'normal',90,1,'unknown',now(),now(),true,?)`,
		itemID, text, text, dreamPolicyJSON(t))
	exec(`INSERT INTO ai_memory_evidence(tenant_id,user_id,id,item_id,source_kind,actor_user_id,agent_id,agent_version_id,conversation_id,message_id,run_id,source_revision,content_hash,created_at) VALUES('t','u',?,?,'user_statement','u','a','v',?,?,?,1,?,now())`,
		"ev-"+itemID, itemID, convID, "trig-"+runID, runID, aimemory.ContentHash(text))
}

func traceInputItems(t *testing.T, input string) []map[string]any {
	t.Helper()
	var parsed struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal([]byte(input), &parsed); err != nil {
		t.Fatalf("invalid dream input: %v", err)
	}
	return parsed.Items
}

func traceSteps(t *testing.T, item map[string]any) []map[string]any {
	t.Helper()
	raw, _ := json.Marshal(item["steps"])
	var steps []map[string]any
	if err := json.Unmarshal(raw, &steps); err != nil {
		t.Fatalf("invalid trace steps: %v", err)
	}
	return steps
}

func TestMemoryTaskTracePostgres(t *testing.T) {
	db, ctx, _ := dreamSchema(t)
	exec := traceExec(t, db)
	insertImportTrajectory(t, db, "run-task", "conv-task", false)
	insertFeedbackFact(t, db, "fb-1", "run-fb", "conv-fb", "这次分批导入顺利完成，十个仓库都正常入库")
	n := aimemory.Namespace{TenantID: "t", UserID: "u", AgentID: tracePtr("a")}
	g := &traceGenerator{output: `{"operations":[
		{"operation":"summary","kind":"topic","title":"库存导入","summary":"跨会话关注库存导入的可行做法","sources":[1]},
		{"operation":"summary","kind":"stage","title":"分批导入过程","summary":"整批导入超时后改为按仓库分批并完成","sources":[2]},
		{"operation":"summary","kind":"success","title":"按仓库分批导入","summary":"用户确认分批导入顺利完成；轨迹显示整批超时后改分批成功","sources":[1,2]}]}`}
	service := memory.NewMemoryConsolidationService(db, g)
	if err := service.Consolidate(ctx, "u"); err != nil {
		t.Fatal(err)
	}
	if g.calls != 1 {
		t.Fatalf("calls=%d want 1", g.calls)
	}
	items := traceInputItems(t, g.inputs[0])
	if len(items) != 2 || items[1]["type"] != "task_trace" {
		t.Fatalf("expected one fact and one task trace, got %v", items)
	}
	trace := items[1]
	if trace["run_id"] != "run-task" || trace["changed"] != true {
		t.Fatalf("trace identity: %v", trace)
	}
	final, _ := trace["final_state"].(map[string]any)
	if final["status"] != "completed" || final["completion_reason"] != "completed" {
		t.Fatalf("final state missing: %v", final)
	}
	steps := traceSteps(t, trace)
	calls := map[string]map[string]any{}
	results := map[string]map[string]any{}
	for _, step := range steps {
		switch step["kind"] {
		case "tool_call":
			calls[step["tool_call_id"].(string)] = step
		case "tool_result":
			results[step["tool_call_id"].(string)] = step
		}
	}
	if len(calls) != 3 || len(results) != 3 {
		t.Fatalf("trajectory filtered: calls=%d results=%d", len(calls), len(results))
	}
	if calls["call-1"]["status"] != "failed" || calls["call-1"]["error_category"] != "timeout" || calls["call-1"]["invocation_id"] != "inv-run-task-1" {
		t.Fatalf("failed call dropped or altered: %v", calls["call-1"])
	}
	if args, _ := calls["call-1"]["arguments"].(map[string]any); args["mode"] != "bulk" {
		t.Fatalf("call-1 arguments: %v", calls["call-1"]["arguments"])
	}
	if calls["call-2"]["retry_of_tool_call_id"] != "call-1" {
		t.Fatalf("retry link lost: %v", calls["call-2"])
	}
	if args, _ := calls["call-2"]["arguments"].(map[string]any); args["batch_size"] != float64(10) {
		t.Fatalf("corrected arguments: %v", calls["call-2"]["arguments"])
	}
	if calls["call-3"]["tool_name"] != "catalog.search" {
		t.Fatalf("unrelated tool filtered: %v", calls["call-3"])
	}
	if res, _ := results["call-1"]["result"].(map[string]any); res["error"] != "timeout" {
		t.Fatalf("failure result lost: %v", results["call-1"])
	}
	if res, _ := results["call-2"]["result"].(map[string]any); res["imported"] != float64(10) {
		t.Fatalf("success result lost: %v", results["call-2"])
	}
	rows, err := service.Results(ctx, n)
	if err != nil || len(rows) != 3 {
		t.Fatalf("results=%d err=%v", len(rows), err)
	}
	var success *memory.DreamResult
	for i := range rows {
		if rows[i].Kind == "success" {
			success = &rows[i]
		}
	}
	if success == nil || success.Confidence != "observed" || success.ExpiresAt == nil {
		t.Fatalf("success experience: %+v", success)
	}
	var traceRef *memory.DreamSource
	for i := range success.Sources {
		if success.Sources[i].Trace {
			traceRef = &success.Sources[i]
		}
	}
	if traceRef == nil || traceRef.ID != "run-task" || len(traceRef.Calls) != 3 {
		t.Fatalf("trace provenance: %+v", traceRef)
	}
	for _, call := range traceRef.Calls {
		var result string
		if err := db.Raw(`SELECT result_json FROM ai_tool_invocations WHERE id=?`, call.InvocationID).Scan(&result).Error; err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256([]byte(result))
		if call.ResultHash != hex.EncodeToString(sum[:]) {
			t.Fatalf("result hash mismatch for %s", call.InvocationID)
		}
	}
	var cursorCount int64
	db.Raw(`SELECT count(*) FROM ai_memory_dream_run_cursors`).Scan(&cursorCount)
	if cursorCount != 1 {
		t.Fatalf("run cursors=%d", cursorCount)
	}
	if err := service.Consolidate(ctx, "u"); err != nil || g.calls != 1 {
		t.Fatalf("replay reprocessed: calls=%d err=%v", g.calls, err)
	}
	// A new canonical snapshot (content plus revision) changes the trace hash
	// and reopens the run; the acknowledged revision alone never reprocesses.
	exec(`UPDATE ai_messages SET content=? WHERE id='m-run-task-7'`, traceParts(t, aimodelruntime.ContentPart{Type: aimodelruntime.PartOutputText, Text: "已按仓库分批导入完成，并复核了库存"}))
	exec(`UPDATE ai_agent_runs SET conversation_revision=4 WHERE id='run-task'`)
	g.output = `{"operations":[
		{"operation":"summary","kind":"topic","title":"库存导入","summary":"跨会话关注库存导入的可行做法","sources":[1,2]},
		{"operation":"summary","kind":"stage","title":"分批导入过程","summary":"整批导入超时后改为按仓库分批并完成","sources":[2]},
		{"operation":"summary","kind":"success","title":"按仓库分批导入","summary":"用户确认分批导入顺利完成；轨迹显示整批超时后改分批成功","sources":[1,2]}]}`
	if err := service.Consolidate(ctx, "u"); err != nil || g.calls != 2 {
		t.Fatalf("changed trace not reprocessed: calls=%d err=%v", g.calls, err)
	}
	// In-flight tampering between plan and commit must roll the batch back.
	exec(`UPDATE ai_messages SET content=? WHERE id='m-run-task-7'`, traceParts(t, aimodelruntime.ContentPart{Type: aimodelruntime.PartOutputText, Text: "再次修订"}))
	exec(`UPDATE ai_agent_runs SET conversation_revision=5 WHERE id='run-task'`)
	g.before = func() error {
		return db.Exec(`UPDATE ai_tool_invocations SET result_json='{"imported":11}' WHERE id='inv-run-task-2'`).Error
	}
	if err := service.Consolidate(ctx, "u"); err == nil {
		t.Fatal("in-flight trace change committed")
	}
	g.before = nil
	applyTestMigration(t, db, "down/0112_memory_task_trace.sql")
	var exists bool
	db.Raw(`SELECT to_regclass('ai_memory_dream_run_cursors') IS NOT NULL`).Scan(&exists)
	if exists {
		t.Fatal("down migration kept run cursors")
	}
	var notes int64
	db.Raw(`SELECT count(*) FROM ai_memory_dream_notes`).Scan(&notes)
	if notes == 0 {
		t.Fatal("down migration erased notes")
	}
}

func TestMemoryTaskTraceControlsPostgres(t *testing.T) {
	db, ctx, _ := dreamSchema(t)
	exec := traceExec(t, db)
	insertImportTrajectory(t, db, "run-task", "conv-task", false)
	insertFeedbackFact(t, db, "fb-1", "run-fb", "conv-fb", "这次分批导入顺利完成")
	n := aimemory.Namespace{TenantID: "t", UserID: "u", AgentID: tracePtr("a")}
	g := &traceGenerator{output: `{"operations":[
		{"operation":"summary","kind":"topic","title":"库存导入","summary":"跨会话主题","sources":[1]},
		{"operation":"summary","kind":"stage","title":"导入过程","summary":"超时后分批完成","sources":[2]},
		{"operation":"summary","kind":"success","title":"分批导入","summary":"用户确认分批导入完成","sources":[1,2]}]}`}
	service := memory.NewMemoryConsolidationService(db, g)
	if err := service.Consolidate(ctx, "u"); err != nil {
		t.Fatal(err)
	}
	count := func(want int) {
		t.Helper()
		rows, err := service.Results(ctx, n)
		if err != nil || len(rows) != want {
			t.Fatalf("results=%d want %d err=%v", len(rows), want, err)
		}
	}
	count(3)
	exec(`UPDATE ai_conversations SET temporary=true WHERE id='conv-task'`)
	count(1) // only the fact-anchored topic survives; trace notes fail closed
	exec(`UPDATE ai_conversations SET temporary=false WHERE id='conv-task'`)
	exec(`INSERT INTO ai_memory_forget_receipts(tenant_id,user_id,run_id,deleted_count) VALUES('t','u','run-task',0)`)
	count(1)
	exec(`DELETE FROM ai_memory_forget_receipts WHERE run_id='run-task'`)
	count(3)
	exec(`UPDATE tenant_accounts SET memory_cutoff=now() WHERE id='u'`)
	count(0)
	exec(`UPDATE tenant_accounts SET memory_cutoff=NULL WHERE id='u'`)
	exec(`INSERT INTO user_setting_values VALUES('t','u','profile.runtime_preferences','{"auto_memory_enabled":false}')`)
	if _, err := service.Results(ctx, n); err == nil {
		t.Fatal("disabled memory returned results")
	}
	exec(`DELETE FROM user_setting_values WHERE account_id='u'`)
	exec(`UPDATE ai_agents SET status='disabled' WHERE id='a'`)
	if _, err := service.Results(ctx, n); !isUnauthorized(err) {
		t.Fatalf("disabled agent: %v", err)
	}
	exec(`UPDATE ai_agents SET status='enabled' WHERE id='a'`)
	other := aimemory.Namespace{TenantID: "t", UserID: "other", AgentID: tracePtr("a")}
	if _, err := service.Results(ctx, other); !isUnauthorized(err) {
		t.Fatalf("cross-user read: %v", err)
	}
}

func isUnauthorized(err error) bool {
	return errors.Is(err, aimemory.ErrUnauthorized)
}

func TestMemoryTaskTraceOnlyPostgres(t *testing.T) {
	db, ctx, _ := dreamSchema(t)
	insertImportTrajectory(t, db, "run-task", "conv-task", false)
	n := aimemory.Namespace{TenantID: "t", UserID: "u", AgentID: tracePtr("a")}
	g := &traceGenerator{output: `{"operations":[{"operation":"summary","kind":"stage","title":"分批导入过程","summary":"整批超时后按仓库分批完成，可复用于同类导入","sources":[1]}]}`}
	service := memory.NewMemoryConsolidationService(db, g)
	if err := service.Consolidate(ctx, "u"); err != nil {
		t.Fatal(err)
	}
	rows, err := service.Results(ctx, n)
	if err != nil || len(rows) != 1 || rows[0].Kind != "stage" || rows[0].Confidence != "derived" {
		t.Fatalf("trace-only stage: %d %v %+v", len(rows), err, rows)
	}
	if !rows[0].Sources[0].Trace || len(rows[0].Sources[0].Calls) != 3 {
		t.Fatalf("trace-only provenance: %+v", rows[0].Sources[0])
	}
	// Lenient apply: semantic plan problems no longer reject the whole batch.
	// Unappliable operations skip individually; the rest still commits.
	for _, tc := range []struct {
		plan      string
		wantNotes int
	}{
		{`{"operations":[{"operation":"summary","kind":"topic","title":"主题","summary":"仅轨迹的主题","sources":[1]}]}`, 1},
		{`{"operations":[{"operation":"summary","kind":"stage","title":"阶段","summary":"阶段","sources":[1]},{"operation":"summary","kind":"preference","title":"偏好","summary":"偏好","sources":[1]}]}`, 2},
		{`{"operations":[{"operation":"summary","kind":"stage","title":"阶段","summary":"阶段","sources":[1]},{"operation":"duplicate","kind":"topic","title":"重复","summary":"重复","sources":[1,1]}]}`, 1},
		{`{"operations":[{"operation":"summary","kind":"stage","title":"阶段","summary":"阶段","sources":[99]}]}`, 0},
		{`{"operations":[]}`, 0},
	} {
		fresh, freshCtx, _ := dreamSchema(t)
		insertImportTrajectory(t, fresh, "run-task", "conv-task", false)
		svc := memory.NewMemoryConsolidationService(fresh, &traceGenerator{output: tc.plan})
		if err := svc.Consolidate(freshCtx, "u"); err != nil {
			t.Fatalf("lenient plan rejected: %s: %v", tc.plan, err)
		}
		var notes int64
		if err := fresh.Raw(`SELECT count(*) FROM ai_memory_dream_notes`).Scan(&notes).Error; err != nil || int(notes) != tc.wantNotes {
			t.Fatalf("plan %s notes=%d want %d (%v)", tc.plan, notes, tc.wantNotes, err)
		}
		var cursors int64
		if err := fresh.Raw(`SELECT count(*) FROM ai_memory_dream_run_cursors`).Scan(&cursors).Error; err != nil || cursors != 1 {
			t.Fatalf("plan %s did not acknowledge the trace: %d %v", tc.plan, cursors, err)
		}
	}
	// Observable trajectory evidence grounds self-reflection lessons without
	// user feedback: derived confidence with a bounded lifetime.
	for _, kind := range []string{"failure", "success"} {
		fresh, freshCtx, _ := dreamSchema(t)
		insertImportTrajectory(t, fresh, "run-task", "conv-task", false)
		plan := fmt.Sprintf(`{"operations":[{"operation":"summary","kind":%q,"title":"分批导入","summary":"整批导入超时后按仓库分批完成，同类导入应直接分批","sources":[1]}]}`, kind)
		svc := memory.NewMemoryConsolidationService(fresh, &traceGenerator{output: plan})
		if err := svc.Consolidate(freshCtx, "u"); err != nil {
			t.Fatalf("trace-only %s rejected: %v", kind, err)
		}
		rows, err := svc.Results(freshCtx, n)
		if err != nil || len(rows) != 1 || rows[0].Kind != kind || rows[0].Confidence != "derived" || rows[0].ExpiresAt == nil {
			t.Fatalf("trace-only %s note: %d %v %+v", kind, len(rows), err, rows)
		}
		if ttl := time.Until(*rows[0].ExpiresAt); ttl < 13*24*time.Hour || ttl > 15*24*time.Hour {
			t.Fatalf("default experience ttl: %v", ttl)
		}
	}
	fresh, freshCtx, _ := dreamSchema(t)
	insertImportTrajectory(t, fresh, "run-task", "conv-task", false)
	traceExec(t, fresh)(`UPDATE ai_agent_versions SET memory_policy=jsonb_set(memory_policy,'{experience_ttl_days}','3')`)
	svc := memory.NewMemoryConsolidationService(fresh, &traceGenerator{output: `{"operations":[{"operation":"summary","kind":"failure","title":"整批导入超时","summary":"整批导入超时，改分批后完成","sources":[1]}]}`})
	if err := svc.Consolidate(freshCtx, "u"); err != nil {
		t.Fatal(err)
	}
	rows, err = svc.Results(freshCtx, n)
	if err != nil || len(rows) != 1 || rows[0].ExpiresAt == nil {
		t.Fatalf("custom ttl note: %d %v", len(rows), err)
	}
	if ttl := time.Until(*rows[0].ExpiresAt); ttl < 2*24*time.Hour || ttl > 4*24*time.Hour {
		t.Fatalf("policy experience ttl not applied: %v", ttl)
	}
}

// Content filtering is gone: credential shapes and structural UUIDs in tool
// results no longer exclude a trace. Sensitive material is governed by the
// consolidation prompt, so the full trajectory must reach the model.
func TestMemoryTaskTraceNoContentExclusionPostgres(t *testing.T) {
	for _, tc := range []struct {
		name   string
		result string
		marker string
	}{
		{"credential_shape", `{"api_key":"sk-test-abc123"}`, "sk-test-abc123"},
		{"uuid", `{"task_id":"67c8a0c1-9c80-4070-825b-dcc21011591b"}`, "67c8a0c1-9c80-4070-825b-dcc21011591b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, ctx, _ := dreamSchema(t)
			exec := traceExec(t, db)
			exec(`INSERT INTO ai_conversations VALUES('t','conv-x','u','a','v','active','workspace',false,NULL)`)
			exec(`INSERT INTO ai_messages(tenant_id,id,conversation_id,role,status,author_user_id,committed_at,run_id,sequence,content) VALUES('t','trig-x','conv-x','user','committed','u',now(),'run-x',1,?)`,
				traceParts(t, aimodelruntime.ContentPart{Type: aimodelruntime.PartInputText, Text: "请处理任务"}))
			exec(`INSERT INTO ai_agent_runs(tenant_id,id,user_id,conversation_id,agent_version_id,trigger_message_id,status,auth_version) VALUES('t','run-x','u','conv-x','v','trig-x','completed',1)`)
			exec(`INSERT INTO ai_messages(tenant_id,id,conversation_id,role,status,committed_at,run_id,sequence,content) VALUES('t','m-x','conv-x','tool','committed',now(),'run-x',2,?)`,
				traceParts(t, aimodelruntime.ContentPart{Type: aimodelruntime.PartToolResult, ToolCallID: "call-x", Result: json.RawMessage(tc.result)}))
			exec(`INSERT INTO ai_tool_invocations(tenant_id,id,principal_id,agent_run_id,tool_call_id,tool_id,source,status,started_at,result_json,risk,side_effect) VALUES('t','inv-x','u','run-x','call-x','demo.tool','builtin','completed',now(),?,'low','none')`, tc.result)
			g := &traceGenerator{output: `{"operations":[{"operation":"summary","kind":"stage","title":"x","summary":"x","sources":[1]}]}`}
			service := memory.NewMemoryConsolidationService(db, g)
			if err := service.Consolidate(ctx, "u"); err != nil || g.calls != 1 {
				t.Fatalf("trace excluded from model: calls=%d err=%v", g.calls, err)
			}
			if !strings.Contains(g.inputs[0], tc.marker) {
				t.Fatalf("trajectory content filtered before model: %s", g.inputs[0])
			}
		})
	}
}

func TestMemoryTaskTraceTrimmingPostgres(t *testing.T) {
	db, ctx, _ := dreamSchema(t)
	exec := traceExec(t, db)
	insertImportTrajectory(t, db, "run-task", "conv-task", false)
	huge := `{"data":[` + strings.Repeat(`{"k":"v"},`, 30000) + `{"k":"v"}]}`
	exec(`UPDATE ai_messages SET content=? WHERE id='m-run-task-6'`,
		traceParts(t, aimodelruntime.ContentPart{Type: aimodelruntime.PartToolResult, ToolCallID: "call-3", Result: json.RawMessage(huge)}))
	exec(`UPDATE ai_tool_invocations SET result_json=? WHERE id='inv-run-task-3'`, huge)
	g := &traceGenerator{output: `{"operations":[{"operation":"summary","kind":"failure","title":"整批导入超时","summary":"整批导入超时，改分批后完成","sources":[1]}]}`}
	n := aimemory.Namespace{TenantID: "t", UserID: "u", AgentID: tracePtr("a")}
	svc := memory.NewMemoryConsolidationService(db, g)
	if err := svc.Consolidate(ctx, "u"); err != nil || g.calls != 1 {
		t.Fatalf("trimmed trace should reach model: calls=%d err=%v", g.calls, err)
	}
	input := g.inputs[0]
	if !strings.Contains(input, `"trimmed":true`) || strings.Contains(input, `{"k":"v"}`) {
		t.Fatal("skeleton markers missing or bulk result leaked")
	}
	if !strings.Contains(input, "retry_of_tool_call_id") || !strings.Contains(input, "timeout") {
		t.Fatal("failure/retry skeleton lost in trimming")
	}
	// jsonb normalizes stored JSON whitespace, so the durable provenance hash
	// is computed from the stored bytes, not the pre-insert literal.
	var storedResult string
	if err := db.Raw(`SELECT result_json FROM ai_tool_invocations WHERE id='inv-run-task-3'`).Scan(&storedResult).Error; err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(storedResult))
	wantHash := hex.EncodeToString(sum[:])
	rows, err := svc.Results(ctx, n)
	if err != nil || len(rows) != 1 || rows[0].Confidence != "derived" {
		t.Fatalf("trimmed trace note: %d %v", len(rows), err)
	}
	var preserved bool
	for _, call := range rows[0].Sources[0].Calls {
		if call.ToolCallID == "call-3" && call.ResultHash == wantHash {
			preserved = true
		}
	}
	if !preserved {
		t.Fatal("durable result provenance lost in trimming")
	}
	if err := svc.Consolidate(ctx, "u"); err != nil || g.calls != 1 {
		t.Fatalf("trimmed replay: calls=%d err=%v", g.calls, err)
	}
}

func TestMemoryTaskTraceRecallPostgres(t *testing.T) {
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
	schema := "ainp_trace_recall_" + uuid.NewString()[:8]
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
	conv := func(id string) {
		exec(`INSERT INTO ai_conversations(id,tenant_id,owner_user_id,title,agent_id,agent_version_id,purpose,visibility,status,revision) VALUES(?,'tenant-a','user-a','C','agent-a','version-a','workspace','private','active',1)`, id)
	}
	run := func(id, convID, trigger string) {
		exec(`INSERT INTO ai_agent_runs(id,tenant_id,user_id,conversation_id,conversation_revision,trigger_message_id,agent_version_id,auth_version,timezone,status,budget_json,idempotency_key,revision,finished_at,completion_reason,safe_summary) VALUES(?,'tenant-a','user-a',?,1,?,'version-a',1,'Asia/Shanghai','completed','{}',?,1,now(),'completed','完成')`, id, convID, trigger, id)
	}
	message := func(id, convID, runID, role string, seq int, parts ...aimodelruntime.ContentPart) {
		exec(`INSERT INTO ai_messages(id,tenant_id,conversation_id,role,status,sequence,run_id,content,idempotency_key,committed_at,author_user_id) VALUES(?,'tenant-a',?,?, 'committed',?,?,?, ?,now(),?)`,
			id, convID, role, seq, runID, traceParts(t, parts...), id, "user-a")
	}
	trajectory := func(runID, convID, tool, okResult string) {
		conv(convID)
		message("trig-"+runID, convID, runID, "user", 1, aimodelruntime.ContentPart{Type: aimodelruntime.PartInputText, Text: "请处理任务"})
		run(runID, convID, "trig-"+runID)
		message("a-"+runID, convID, runID, "assistant", 2, aimodelruntime.ContentPart{Type: aimodelruntime.PartToolCall, ToolCallID: "call-" + runID, ToolName: tool, Arguments: json.RawMessage(`{"mode":"batch"}`)})
		message("r-"+runID, convID, runID, "tool", 3, aimodelruntime.ContentPart{Type: aimodelruntime.PartToolResult, ToolCallID: "call-" + runID, Result: json.RawMessage(okResult)})
		exec(`INSERT INTO ai_tool_invocations(id,tenant_id,principal_id,scope_id,agent_run_id,tool_call_id,tool_id,source,risk,side_effect,status,started_at,finished_at,duration_ms,result_json) VALUES(?,'tenant-a','user-a','scope-1',?,?,?,'builtin','low','none','completed',now(),now(),100,?)`,
			"inv-"+runID, runID, "call-"+runID, tool, okResult)
	}
	trajectory("run-import", "conv-import", "warehouse.import", `{"imported":10}`)
	trajectory("run-video", "conv-video", "video.render", `{"frames":120}`)
	feedback := func(itemID, runID, convID, text string) {
		conv(convID)
		message("trig-"+runID, convID, runID, "user", 1, aimodelruntime.ContentPart{Type: aimodelruntime.PartInputText, Text: text})
		run(runID, convID, "trig-"+runID)
		exec(`INSERT INTO ai_memory_items(id,tenant_id,user_id,agent_id,type,status,summary,content,confidence,sensitivity,importance,revision,occurred_timezone,date_precision,observed_at,recorded_at,explicit_user_intent,policy_json) VALUES(?,'tenant-a','user-a','agent-a','event','active',?,?,0.99,'normal',90,1,'Asia/Shanghai','unknown',now(),now(),true,?)`,
			itemID, text, text, policyJSON)
		exec(`INSERT INTO ai_memory_evidence(id,tenant_id,user_id,item_id,source_kind,actor_user_id,agent_id,agent_version_id,conversation_id,message_id,run_id,source_revision,content_hash,created_at) VALUES(?,'tenant-a','user-a',?,'user_statement','user-a','agent-a','version-a',?,?,?,1,?,now())`,
			"ev-"+itemID, itemID, convID, "trig-"+runID, runID, aimemory.ContentHash(text))
	}
	feedback("fb-import", "run-fb-import", "conv-fb-import", "这次库存分批导入顺利完成")
	feedback("fb-video", "run-fb-video", "conv-fb-video", "这次视频渲染参数调好了")
	ctx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, Realm: auth.RealmTenant, TenantID: "tenant-a", PrincipalID: "user-a"})
	g := &traceGenerator{output: `{"operations":[
		{"operation":"summary","kind":"topic","title":"任务经验","summary":"跨会话任务经验","sources":[1,2]},
		{"operation":"summary","kind":"stage","title":"过程","summary":"过程","sources":[3]},
		{"operation":"summary","kind":"success","title":"按仓库分批导入库存","summary":"用户确认库存分批导入顺利完成","sources":[1,3]},
		{"operation":"summary","kind":"success","title":"视频渲染参数","summary":"用户确认视频渲染参数调好","sources":[2,4]}]}`}
	if err = memory.NewMemoryConsolidationService(db, g).Consolidate(ctx, "user-a"); err != nil {
		t.Fatal(err)
	}
	conv("conv-new")
	exec(`INSERT INTO ai_agent_runs(id,tenant_id,user_id,conversation_id,conversation_revision,trigger_message_id,agent_version_id,auth_version,timezone,status,budget_json,idempotency_key,revision) VALUES('run-new','tenant-a','user-a','conv-new',1,'trig-run-new','version-a',1,'Asia/Shanghai','running','{}','run-new',1)`)
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	snap, _ := runtimecontext.NewTimeSnapshot(now, "Asia/Shanghai", "user_preference")
	recallCtx := runtimecontext.WithTrusted(ctx, &runtimecontext.TrustedRuntimeContext{TenantID: "tenant-a", PrincipalID: "user-a", AgentID: "agent-a", AgentVersionID: "version-a", RunID: "run-new", ConversationID: "conv-new", AutoMemoryEnabled: true, Time: snap})
	retriever := ai.NewMemoryRetrievalService(db, recallEmbedding{})
	result, err := retriever.Retrieve(recallCtx, ai.MemoryRecallRequest{Automatic: true, IncludeExperience: true, Query: "库存分批导入怎么做", AgentID: "agent-a", Limit: 5, MaxTokens: 2000, NormalOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	var experience *ai.MemoryRecallItem
	for i := range result.Items {
		if result.Items[i].MemoryClass == "experience" && strings.Contains(result.Items[i].Content, "分批导入") {
			experience = &result.Items[i]
		}
	}
	if experience == nil || !strings.Contains(experience.Content, "分批导入") {
		t.Fatalf("semantic experience recall missing: %+v", result.Items)
	}
	if len(experience.Provenance.TraceRefs) == 0 || experience.Provenance.TraceRefs[0].RunID != "run-import" {
		t.Fatalf("trace provenance in recall: %+v", experience.Provenance)
	}
	video, err := retriever.Retrieve(recallCtx, ai.MemoryRecallRequest{Automatic: true, IncludeExperience: true, Query: "视频渲染参数", AgentID: "agent-a", Limit: 5, MaxTokens: 2000, NormalOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range video.Items {
		if item.MemoryClass == "experience" && strings.Contains(item.Content, "视频渲染") {
			found = true
		}
	}
	if !found {
		t.Fatalf("query did not select the matching experience: %+v", video.Items)
	}
}
