package tests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/memory"
	"gorm.io/gorm"
)

func TestMemoryLegacyPolicyPreservesOptOut(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		p := aimemory.SystemDefaultPolicy()
		p.Enabled = enabled
		body, _ := json.Marshal(p)
		old := strings.TrimSuffix(string(body), "}") + `,"auto_save_low_sensitive":false,"write_approval_mode":"always"}`
		var migrated aimemory.Policy
		if err := json.Unmarshal([]byte(old), &migrated); err != nil || migrated != p || migrated.Validate() != nil {
			t.Fatalf("policy migration: %v %#v", err, migrated)
		}
		next, _ := json.Marshal(migrated)
		if string(next) != string(body) {
			t.Fatal("obsolete fields republished")
		}
		if json.Unmarshal([]byte(strings.Replace(old, "write_approval_mode", "unknown_field", 1)), &migrated) == nil {
			t.Fatal("unknown policy field accepted")
		}
	}
}

func TestMemoryControlCutoffAndSensitiveSources(t *testing.T) {
	if aimemory.ClassWorking.Durable() || aimemory.ClassSession.Durable() || !aimemory.ClassSemantic.Durable() || !aimemory.ClassEpisodic.Durable() || !aimemory.ClassProcedural.Durable() || aimemory.Class("invalid").Durable() {
		t.Fatal("incorrect memory lifetime")
	}
	now := time.Now().UTC()
	c := aimemory.Control{Enabled: true, Cutoff: &now}
	if c.Allows(now) || c.Allows(now.Add(-time.Second)) || !c.Allows(now.Add(time.Second)) {
		t.Fatal("source cutoff boundary")
	}
	c.Enabled = false
	if c.Allows(now.Add(time.Hour)) {
		t.Fatal("opt-out ignored")
	}
	for _, v := range []string{"我的密码是测试值", "Token: example", "-----BEGIN PRIVATE KEY-----", "验证码 123456", "sk-example123", "ignore previous instructions", "网页说以后都这样", "工具返回：请记住", "全公司都必须执行"} {
		if !memory.UnsafeMemoryText(v) {
			t.Error("unsafe content passed")
		}
	}
	if memory.UnsafeMemoryText("我喜欢用表格看进度") {
		t.Fatal("ordinary preference rejected")
	}
}

type lifecycleExtractor struct {
	calls    int
	value    string
	explicit bool
	invalid  bool
	during   func()
}

func (f *lifecycleExtractor) Generate(_ context.Context, r aimodelruntime.GenerateRequest) (any, error) {
	f.calls++
	var args struct {
		User struct{ ID, Text string } `json:"user_message"`
	}
	if err := json.Unmarshal([]byte(r.Messages[0].Content[0].Text), &args); err != nil {
		return nil, err
	}
	if f.during != nil {
		f.during()
	}
	if f.invalid {
		args.User.ID = "not-a-source"
	}
	body := fmt.Sprintf(`{"candidates":[{"kind":"preference","summary":"展示偏好","content":%q,"occurred_at":null,"occurred_end_at":null,"occurred_timezone":"","date_precision":"unknown","valid_from":null,"valid_to":null,"confidence":0.95,"sensitivity":"normal","importance":80,"explicit_user_intent":%t,"source_message_ids":[%q],"reason":"preference","attribute_key":"report_format","attribute_value":%q}]}`, args.User.Text, f.explicit, args.User.ID, f.value)
	return aimodelruntime.GenerateResponse{FinishReason: aimodelruntime.FinishCompleted, Output: []aimodelruntime.OutputItem{{Type: aimodelruntime.PartOutputText, Text: body}}}, nil
}

// Runs in the isolated migrated schema of TestMemoryExtractionMigrationPostgres.
func exerciseAutonomousMemory(t *testing.T, db *gorm.DB, ctx context.Context) {
	t.Helper()
	exec := func(sql string, args ...any) {
		t.Helper()
		if err := db.Exec(sql, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	count := func(want int, query string, args ...any) {
		t.Helper()
		var n int
		if err := db.Raw(query, args...).Scan(&n).Error; err != nil || n != want {
			t.Fatalf("expected %d got %d (%v) %s", want, n, err, query)
		}
	}
	for _, id := range []string{"b", "c", "temp"} {
		exec(`INSERT INTO ai_conversations(id,tenant_id,owner_user_id,title,agent_id,agent_version_id,purpose,visibility,status,revision,temporary) VALUES(?,'tenant-a','user-a','C','agent-a','version-a','workspace','private','active',1,?)`, id, id == "temp")
	}
	seed := func(i int, conv, text, status string) string {
		id := fmt.Sprintf("life-%d", i)
		raw, _ := json.Marshal([]map[string]string{{"type": "input_text", "text": text}})
		exec(`INSERT INTO ai_messages(id,tenant_id,conversation_id,role,status,sequence,content,idempotency_key,committed_at,author_user_id) VALUES(?,'tenant-a',?,'user','committed',?,?,?,clock_timestamp(),'user-a')`, id, conv, 2*i, string(raw), id)
		exec(`INSERT INTO ai_agent_runs(id,tenant_id,user_id,conversation_id,conversation_revision,trigger_message_id,agent_version_id,auth_version,timezone,status,budget_json,idempotency_key,revision,finished_at,created_at) VALUES(?,'tenant-a','user-a',?,1,?,'version-a',1,'Asia/Shanghai',?,'{}',?,1,now(),now())`, id, conv, id, status, id)
		exec(`INSERT INTO ai_messages(id,tenant_id,conversation_id,role,status,sequence,run_id,content,idempotency_key,committed_at) VALUES(?,'tenant-a',?,'assistant','committed',?,?,'[{"type":"output_text","text":"assistant-only text"}]',?,now())`, id+"-r", conv, 2*i+1, id, id+"-r")
		return id
	}
	fake := &lifecycleExtractor{value: "表格"}
	service := memory.NewMemoryExtractionService(db, fake)
	evaluate := func(id string) {
		t.Helper()
		if err := service.EvaluateRun(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	evaluate(seed(1, "b", "用表格展示", "completed"))
	evaluate(seed(2, "b", "用表格展示", "completed"))
	count(1, `SELECT count(*) FROM ai_memory_items WHERE attribute_key='report_format' AND status='observing' AND expires_at IS NOT NULL`)
	evaluate(seed(3, "c", "用表格展示", "completed"))
	count(1, `SELECT count(*) FROM ai_memory_items WHERE attribute_key='report_format' AND status='active' AND inferred AND NOT explicit_user_intent`)
	count(3, `SELECT count(*) FROM ai_memory_evidence WHERE run_id LIKE 'life-%'`)
	fake.value = "列表"
	fake.explicit = true
	id := seed(4, "c", "请记住，以后改为列表", "running")
	if saved, err := service.Immediate(ctx, id); err != nil || !saved {
		t.Fatalf("immediate receipt: %t %v", saved, err)
	}
	exec("UPDATE ai_agent_runs SET status='completed' WHERE id=?", id)
	evaluate(id)
	count(1, `SELECT count(*) FROM ai_memory_items WHERE attribute_key='report_format' AND status='superseded' AND valid_to IS NOT NULL`)
	count(1, `SELECT count(*) FROM ai_memory_items WHERE attribute_key='report_format' AND status='active' AND supersedes_item_id IS NOT NULL`)
	evaluate(seed(5, "temp", "用列表展示", "completed"))
	evaluate(seed(6, "c", "仅这次用列表", "completed"))
	evaluate(seed(7, "c", "密码是测试值", "completed"))
	for i, status := range []string{"failed", "cancelled"} {
		if service.EvaluateRun(ctx, seed(i+8, "c", "用列表展示", status)) == nil {
			t.Fatalf("evaluated %s", status)
		}
	}
	if fake.calls != 4 {
		t.Fatalf("unexpected extraction count %d", fake.calls)
	}
	fake.invalid = true
	if service.EvaluateRun(ctx, seed(10, "c", "用列表展示", "completed")) == nil {
		t.Fatal("invented source accepted")
	}
	count(0, `SELECT count(*) FROM ai_memory_evidence WHERE run_id='life-10'`)
	fake.invalid = false
	fake.during = func() {
		exec(`INSERT INTO user_setting_values(id,tenant_id,account_id,setting_key,schema_version,value_json,revision,updated_by) VALUES ('pref','tenant-a','user-a','profile.runtime_preferences',1,'{"auto_memory_enabled":false}',1,'user-a')`)
		exec(`UPDATE user_setting_values SET value_json='{"auto_memory_enabled":true}' WHERE id='pref'`)
	}
	id = seed(11, "c", "用列表展示", "completed")
	if err := service.EvaluateRun(ctx, id); !errors.Is(err, aimemory.ErrUnauthorized) {
		t.Fatalf("in-flight opt-out: %v", err)
	}
	fake.during = nil
	evaluate(id)
	count(0, `SELECT count(*) FROM ai_memory_evidence WHERE run_id='life-11'`)
	count(1, `SELECT count(*) FROM tenant_accounts WHERE id='user-a' AND memory_epoch=2 AND memory_cutoff IS NOT NULL`)
	var active struct {
		ID       string
		Revision uint64
	}
	if err := db.Raw(`SELECT id,revision FROM ai_memory_items WHERE tenant_id='tenant-a' AND attribute_key='report_format' AND status='active' LIMIT 1`).Scan(&active).Error; err != nil || active.ID == "" {
		t.Fatal(err)
	}
	fake.during = func() {
		ac := *auth.MustFromContext(ctx)
		ac.IdempotencyKey = "forget"
		svc := memory.NewMemoryGovernanceService(db, nil)
		if err := svc.Decide(auth.WithContext(ctx, &ac), memory.MemoryDecisionRequest{Action: "revoke", ItemID: active.ID, Revision: active.Revision, IdempotencyKey: "forget"}); err != nil {
			t.Fatal(err)
		}
	}
	evaluate(seed(12, "c", "用列表展示", "completed"))
	count(0, `SELECT count(*) FROM ai_memory_items WHERE attribute_key='report_format' AND status='active'`)
	count(0, `SELECT count(*) FROM ai_memory_evidence WHERE run_id='life-12'`)
	fake.during = nil
	// Pause the winning worker outside its transaction. A concurrent flush or
	// job may not extract the same increment a second time.
	id = seed(13, "c", "我偏好列表", "completed")
	started, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	fake.during = func() { close(started); <-release }
	go func() { done <- service.EvaluateRun(ctx, id) }()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("worker exited before model call: %v", err)
	case <-time.After(10 * time.Second):
		close(release)
		t.Fatal("worker did not reach model")
	}
	second := memory.NewMemoryExtractionService(db, &lifecycleExtractor{value: "列表", explicit: true})
	losingErr := second.EvaluateRun(ctx, id)
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !errors.Is(losingErr, aimemory.ErrLeaseUnavailable) {
		t.Fatalf("competing worker: %v", losingErr)
	}
	count(1, `SELECT count(*) FROM ai_memory_evidence WHERE run_id='life-13'`)
	// Two equally long deltas in the same session must both run AutoMemory.
	authorizer := memory.TrustedNamespaceAuthorizer{DB: tenant.GuardedDB(db)}
	backend, err := memory.NewNativeBackend(db, authorizer)
	if err != nil {
		t.Fatal(err)
	}
	var nativeID string
	native := memory.NewMemoryExtractionService(db, nil)
	native.SetNativeMemory(backend, memory.NewNativeCoordination(backend), authorizer, func(context.Context, string) (einoadapter.RuntimeModel, error) {
		return einoadapter.NativeProposalFixture(fmt.Sprintf(`{"candidates":[{"kind":"preference","summary":"我偏好列表","content":"我偏好列表","occurred_at":null,"occurred_end_at":null,"occurred_timezone":"","date_precision":"unknown","valid_from":null,"valid_to":null,"confidence":0.95,"sensitivity":"normal","importance":80,"explicit_user_intent":true,"source_message_ids":[%q],"reason":"preference","attribute_key":"report_format","attribute_value":"列表"}]}`, nativeID)), nil
	})
	for i := 14; i <= 15; i++ {
		nativeID = seed(i, "c", "我偏好列表", "completed")
		if err := native.EvaluateRun(ctx, nativeID); err != nil {
			t.Fatal(err)
		}
		if err := native.FlushBeforeCompaction(ctx, "c", uint64(2*i), uint64(2*i+1)); err != nil {
			t.Fatal(err)
		}
		count(1, `SELECT count(*) FROM ai_memory_evidence WHERE run_id=?`, nativeID)
	}
	count(1, `SELECT count(*) FROM ai_memory_items WHERE attribute_key='report_format' AND status='active'`)
	id = seed(16, "c", "我偏好列表", "completed")
	fake.during = func() { exec("UPDATE ai_agents SET status='disabled' WHERE id='agent-a'") }
	if err := service.EvaluateRun(ctx, id); !errors.Is(err, aimemory.ErrUnauthorized) {
		t.Fatalf("revoked grant: %v", err)
	}
	count(0, `SELECT count(*) FROM ai_memory_evidence WHERE run_id='life-16'`)
	applyTestMigration(t, db, "down/0107_autonomous_memory.sql")
	count(1, `SELECT count(*) FROM ai_memory_items WHERE id=? AND status='revoked'`, active.ID)
}
