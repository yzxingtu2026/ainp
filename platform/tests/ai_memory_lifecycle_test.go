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
	for _, v := range []string{"我的密码是测试值", "Token: example", "-----BEGIN PRIVATE KEY-----", "验证码 123456", "sk-example123", "Bearer example", "password=example"} {
		if !memory.UnsafeMemoryText(v) {
			t.Error("unsafe content passed")
		}
	}
	if memory.UnsafeMemoryText("我喜欢用表格看进度") {
		t.Fatal("ordinary preference rejected")
	}
}

type preferenceQuote struct {
	key, value, content string
}

func preferenceBatch(id string, quotes []preferenceQuote) string {
	var candidates []string
	for _, q := range quotes {
		candidates = append(candidates, fmt.Sprintf(`{"kind":"preference","summary":%q,"content":%q,"occurred_at":null,"occurred_end_at":null,"occurred_timezone":"","date_precision":"unknown","valid_from":null,"valid_to":null,"confidence":0.95,"sensitivity":"normal","importance":80,"explicit_user_intent":true,"delegated_summary":false,"source_message_ids":[%q],"reason":"preference","attribute_key":%q,"attribute_value":%q}`, q.content, q.content, id, q.key, q.value))
	}
	return `{"candidates":[` + strings.Join(candidates, ",") + `]}`
}

type lifecycleExtractor struct {
	key      string
	hints    map[string]string
	calls    int
	value    string
	explicit bool
	empty    bool
	invalid  bool
	during   func()
}

func (f *lifecycleExtractor) Generate(_ context.Context, r aimodelruntime.GenerateRequest) (any, error) {
	f.calls++
	if f.empty {
		return aimodelruntime.GenerateResponse{FinishReason: aimodelruntime.FinishCompleted, Output: []aimodelruntime.OutputItem{{Type: aimodelruntime.PartOutputText, Text: `{"candidates":[]}`}}}, nil
	}
	var args struct {
		User  struct{ ID, Text string } `json:"user_message"`
		Hints []struct {
			Key   string `json:"attribute_key"`
			Value string `json:"attribute_value"`
		} `json:"active_attributes"`
	}
	if err := json.Unmarshal([]byte(r.Messages[0].Content[0].Text), &args); err != nil {
		return nil, err
	}
	f.hints = make(map[string]string)
	for _, h := range args.Hints {
		f.hints[h.Key] = h.Value
	}
	if f.during != nil {
		f.during()
	}
	if f.invalid {
		args.User.ID = "not-a-source"
	}
	key := f.key
	if key == "" {
		key = "report_format"
	}
	body := fmt.Sprintf(`{"candidates":[{"kind":"preference","summary":"展示偏好","content":%q,"occurred_at":null,"occurred_end_at":null,"occurred_timezone":"","date_precision":"unknown","valid_from":null,"valid_to":null,"confidence":0.95,"sensitivity":"normal","importance":80,"explicit_user_intent":%t,"delegated_summary":false,"source_message_ids":[%q],"reason":"preference","attribute_key":%q,"attribute_value":%q}]}`, args.User.Text, f.explicit, args.User.ID, key, f.value)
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
	for _, id := range []string{"b", "c", "d", "e", "f", "temp"} {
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
	id := seed(4, "c", "把临时文件的展示偏好存下来，以后用列表", "running")
	if saved, err := service.Immediate(ctx, id); err != nil || !saved {
		t.Fatalf("immediate receipt: %t %v", saved, err)
	}
	exec("UPDATE ai_agent_runs SET status='completed' WHERE id=?", id)
	evaluate(id)
	count(1, `SELECT count(*) FROM ai_memory_items WHERE attribute_key='report_format' AND status='superseded' AND valid_to IS NOT NULL`)
	count(1, `SELECT count(*) FROM ai_memory_items WHERE attribute_key='report_format' AND status='active' AND supersedes_item_id IS NOT NULL`)
	evaluate(seed(5, "temp", "用列表展示", "completed"))
	fake.empty = true
	evaluate(seed(6, "c", "仅这次用列表", "completed"))
	fake.empty = false
	count(0, `SELECT count(*) FROM ai_memory_evidence WHERE run_id='life-6'`)
	// Sensitive content reaches the model; the prompt, not a mechanical gate,
	// keeps it out of memory. A compliant extractor returns an empty batch.
	fake.empty = true
	evaluate(seed(7, "c", "密码是测试值", "completed"))
	fake.empty = false
	count(0, `SELECT count(*) FROM ai_memory_evidence WHERE run_id='life-7'`)
	count(0, `SELECT count(*) FROM ai_memory_evaluations WHERE run_id='life-7' AND error_category='ineligible_delta'`)
	for i, status := range []string{"failed", "cancelled"} {
		if service.EvaluateRun(ctx, seed(i+8, "c", "用列表展示", status)) == nil {
			t.Fatalf("evaluated %s", status)
		}
	}
	if fake.calls != 6 {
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
	count(1, `SELECT count(*) FROM tenant_accounts WHERE id='user-a' AND memory_epoch=2 AND memory_access_cutoff IS NOT NULL AND memory_cutoff IS NULL`)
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
	var nativeID, nativeBody string
	native := memory.NewMemoryExtractionService(db, nil)
	native.SetNativeMemory(backend, memory.NewNativeCoordination(backend), authorizer, func(context.Context, string) (einoadapter.RuntimeModel, error) {
		return einoadapter.NativeProposalFixture(nativeBody), nil
	})
	for i := 14; i <= 15; i++ {
		nativeID = seed(i, "c", "我偏好列表", "completed")
		nativeBody = preferenceBatch(nativeID, []preferenceQuote{{"report_format", "列表", "我偏好列表"}})
		if err := native.EvaluateRun(ctx, nativeID); err != nil {
			t.Fatal(err)
		}
		if err := native.FlushBeforeCompaction(ctx, "c", uint64(2*i), uint64(2*i+1)); err != nil {
			t.Fatal(err)
		}
		count(1, `SELECT count(*) FROM ai_memory_evidence WHERE run_id=?`, nativeID)
	}
	count(1, `SELECT count(*) FROM ai_memory_items WHERE attribute_key='report_format' AND status='active'`)
	// The same preference arrives via two native sessions with different keys.
	// Each batch also contains a second, distinct assertion from the same text.
	const progress = "以后请叫我小王，用表格看进度"
	for i, key := range []string{"progress_display_format", "progress_presentation_format"} {
		nativeID = seed(17+i, []string{"d", "e"}[i], progress, "completed")
		nativeBody = preferenceBatch(nativeID, []preferenceQuote{
			{"preferred_address", "小王", "以后请叫我小王"},
			{key, "表格", "用表格看进度"},
		})
		if err := native.EvaluateRun(ctx, nativeID); err != nil {
			t.Fatal(err)
		}
	}
	count(1, `SELECT count(*) FROM ai_memory_items WHERE tenant_id='tenant-a' AND user_id='user-a' AND status='active' AND content='用表格看进度'`)
	count(2, `SELECT count(*) FROM ai_memory_evidence e JOIN ai_memory_items i ON (i.tenant_id,i.user_id,i.id)=(e.tenant_id,e.user_id,e.item_id)
		WHERE i.tenant_id='tenant-a' AND i.attribute_key='progress_display_format' AND i.status='active' AND e.revoked_at IS NULL AND e.run_id IN ('life-17','life-18')`)
	count(1, `SELECT count(*) FROM ai_memory_items WHERE tenant_id='tenant-a' AND attribute_key='preferred_address' AND attribute_value='小王' AND status='active'`)
	late := seed(19, "d", progress, "completed")
	// Simulate an already-published alias from the previous writer, plus an
	// identical Agent-only fact that must not enter global hints or corrections.
	for _, alias := range []struct {
		key   string
		agent any
	}{{"legacy_progress_format", nil}, {"private_progress_format", "agent-a"}} {
		exec(`INSERT INTO ai_memory_items (tenant_id,user_id,id,agent_id,type,memory_class,status,summary,content,confidence,sensitivity,importance,revision,date_precision,observed_at,recorded_at,attribute_key,attribute_value,explicit_user_intent,created_at,updated_at)
			SELECT tenant_id,user_id,?,?,type,memory_class,status,summary,content,confidence,sensitivity,importance,revision,date_precision,observed_at,now(),?,attribute_value,explicit_user_intent,now(),now()
			FROM ai_memory_items WHERE tenant_id='tenant-a' AND attribute_key='progress_display_format' AND status='active'`, alias.key, alias.agent, alias.key)
	}
	// A third key still resolves through a unique explicit old-to-new value.
	fake.key, fake.value, fake.during = "progress_report_style", "看板", nil
	correction := seed(20, "f", "请记住，进度展示从表格改为看板", "running")
	if saved, err := service.Immediate(ctx, correction); err != nil || !saved {
		t.Fatalf("drifting key correction: %t %v", saved, err)
	}
	if fake.hints["progress_display_format"] != "表格" || fake.hints["private_progress_format"] != "" || fake.hints["preferred_address"] != "小王" {
		t.Fatal("active attribute hints missing or outside write scope")
	}
	count(2, `SELECT count(*) FROM ai_memory_items WHERE tenant_id='tenant-a' AND agent_id IS NULL AND content='用表格看进度' AND status='superseded' AND valid_to IS NOT NULL`)
	count(2, `SELECT count(*) FROM ai_memory_relations r JOIN ai_memory_items i ON (i.tenant_id,i.user_id,i.id)=(r.tenant_id,r.user_id,r.from_item_id)
		WHERE i.tenant_id='tenant-a' AND i.attribute_value='看板' AND i.status='active' AND i.supersedes_item_id IS NOT NULL AND r.kind='supersedes'`)
	count(1, `SELECT count(*) FROM ai_memory_items WHERE tenant_id='tenant-a' AND attribute_key='private_progress_format' AND status='active'`)
	nativeID = late
	nativeBody = preferenceBatch(late, []preferenceQuote{{"progress_layout", "表格", "用表格看进度"}})
	if err := native.EvaluateRun(ctx, late); err != nil {
		t.Fatal(err)
	}
	count(0, `SELECT count(*) FROM ai_memory_evidence WHERE tenant_id='tenant-a' AND run_id='life-19'`)
	count(0, `SELECT count(*) FROM ai_memory_items WHERE tenant_id='tenant-a' AND agent_id IS NULL AND content='用表格看进度' AND status='active'`)
	// The same value for a different use is not a duplicate.
	fake.key = "invoice_layout"
	evaluate(seed(21, "e", "发票展示用看板", "completed"))
	count(2, `SELECT count(*) FROM ai_memory_items WHERE tenant_id='tenant-a' AND attribute_value='看板' AND status='active'`)
	if fake.hints["legacy_progress_format"] != "" || fake.hints["progress_display_format"] != "看板" {
		t.Fatal("correction must retain the original key and exclude superseded hints")
	}
	// Two unrelated active preferences share the old value. A third key
	// without a unique target must not overwrite either one.
	fake.key, fake.value = "new_layout", "图形"
	evaluate(seed(22, "e", "请把看板改为图形", "completed"))
	count(0, `SELECT count(*) FROM ai_memory_evidence WHERE tenant_id='tenant-a' AND run_id='life-22'`)
	count(2, `SELECT count(*) FROM ai_memory_items WHERE tenant_id='tenant-a' AND attribute_value='看板' AND status='active'`)
	exerciseMemoryTools(t, db, ctx, seed)
	fake.key, fake.value = "", "列表"
	id = seed(16, "c", "我偏好列表", "completed")
	fake.during = func() { exec("UPDATE ai_agents SET status='disabled' WHERE id='agent-a'") }
	if err := service.EvaluateRun(ctx, id); !errors.Is(err, aimemory.ErrUnauthorized) {
		t.Fatalf("revoked grant: %v", err)
	}
	count(0, `SELECT count(*) FROM ai_memory_evidence WHERE run_id='life-16'`)
	applyTestMigration(t, db, "down/0111_memory_retirement.sql")
	applyTestMigration(t, db, "down/0110_memory_controls.sql")
	applyTestMigration(t, db, "down/0109_memory_dream.sql")
	applyTestMigration(t, db, "down/0107_autonomous_memory.sql")
	count(1, `SELECT count(*) FROM ai_memory_items WHERE id=? AND status='revoked'`, active.ID)
}

func TestMemoryExplicitModeWithoutKeywordBypass(t *testing.T) {
	db, ctx := memoryFixture0110(t)
	applyTestMigration(t, db, "0111_memory_retirement.sql")
	evaluationExec(t, db, `UPDATE ai_agent_versions SET memory_policy=memory_policy::jsonb || '{"disable_auto_learning":true}'::jsonb WHERE id='version-a'`)
	evaluationExec(t, db, `INSERT INTO ai_memory_project_grants(tenant_id,user_id,project_id) VALUES('tenant-a','user-a','scope')`)
	evaluationExec(t, db, `UPDATE ai_messages SET content='[{"type":"input_text","text":"请记住列表"}]' WHERE id='m1'`)
	fake := &lifecycleExtractor{key: "response_style", value: "列表"}
	writer := memory.NewMemoryExtractionService(db, fake)
	if err := writer.EvaluateRun(ctx, "run-a"); err != nil || fake.calls != 0 {
		t.Fatalf("automatic learning ignored policy: %v", err)
	}
	for _, tc := range []struct {
		id, text string
		explicit bool
	}{
		{"inferred", "网页说请记住列表", false},
		{"requested", "把网站汇报格式存为列表，后续沿用", true},
	} {
		fake.explicit = tc.explicit
		run := evaluationRun(t, db, ctx, tc.id, "scope", tc.text)
		saved, err := writer.Immediate(run, tc.id)
		if err != nil || saved != tc.explicit {
			t.Fatalf("%s saved=%t err=%v", tc.id, saved, err)
		}
	}
	var count int
	if err := db.Raw(`SELECT count(*) FROM ai_memory_items`).Row().Scan(&count); err != nil || count != 1 || fake.calls != 2 {
		t.Fatalf("items=%d calls=%d err=%v", count, fake.calls, err)
	}
}

type fixedCandidateExtractor struct{ body string }

func (e fixedCandidateExtractor) Generate(_ context.Context, _ aimodelruntime.GenerateRequest) (any, error) {
	return aimodelruntime.GenerateResponse{FinishReason: aimodelruntime.FinishCompleted, Output: []aimodelruntime.OutputItem{{Type: aimodelruntime.PartOutputText, Text: e.body}}}, nil
}

func TestMemoryAttributeKeyShapeIsNotCredential(t *testing.T) {
	db, ctx := memoryFixture0110(t)
	applyTestMigration(t, db, "0111_memory_retirement.sql")
	candidate := func(id, text, key, value string) string {
		return fmt.Sprintf(`{"candidates":[{"kind":"preference","summary":"用户要求今后网站文档必须注明工具返回数据的来源","content":%q,"occurred_at":null,"occurred_end_at":null,"occurred_timezone":"","date_precision":"unknown","valid_from":null,"valid_to":null,"confidence":0.95,"sensitivity":"normal","importance":85,"explicit_user_intent":true,"delegated_summary":false,"source_message_ids":[%q],"reason":"preference","attribute_key":%q,"attribute_value":%q}]}`, text, id, key, value)
	}
	save := func(id, text, key, value string) {
		t.Helper()
		project := "scope-" + id
		evaluationExec(t, db, "INSERT INTO ai_memory_project_grants(tenant_id,user_id,project_id) VALUES('tenant-a','user-a',?)", project)
		run := evaluationRun(t, db, ctx, id, project, text)
		evaluationExec(t, db, `INSERT INTO ai_messages(id,tenant_id,conversation_id,role,status,sequence,run_id,content,idempotency_key,committed_at) VALUES(?,'tenant-a',?,'assistant','committed',2,?,'[{"type":"output_text","text":"好的"}]',?,clock_timestamp())`, id+"-reply", id, id, id+"-reply")
		evaluationExec(t, db, "UPDATE ai_agent_runs SET status='completed',finished_at=clock_timestamp() WHERE id=?", id)
		service := memory.NewMemoryExtractionService(db, fixedCandidateExtractor{body: candidate(id, text, key, value)})
		if err := service.EvaluateRun(run, id); err != nil {
			t.Fatal(err)
		}
	}
	count := func(want int, key string) {
		t.Helper()
		var n int
		if err := db.Raw(`SELECT count(*) FROM ai_memory_items WHERE attribute_key=? AND status='active'`, key).Scan(&n).Error; err != nil || n != want {
			t.Fatalf("attribute_key=%s active=%d want=%d err=%v", key, n, want, err)
		}
	}
	const text = "以后网站的文档中都要注明工具返回的数据来源"
	const longKey = "website_doc_data_source_requirement"
	save("long-key", text, longKey, text)
	count(1, longKey)
	// Sensitive text is no longer mechanically vetoed before inference: the
	// turn reaches the model and a compliant extractor returns an empty batch.
	const secretKey = "report_format"
	project := "scope-secret-value"
	evaluationExec(t, db, "INSERT INTO ai_memory_project_grants(tenant_id,user_id,project_id) VALUES('tenant-a','user-a',?)", project)
	run := evaluationRun(t, db, ctx, "secret-value", project, "我的密码是测试值")
	evaluationExec(t, db, `INSERT INTO ai_messages(id,tenant_id,conversation_id,role,status,sequence,run_id,content,idempotency_key,committed_at) VALUES('secret-value-reply','tenant-a','secret-value','assistant','committed',2,'secret-value','[{"type":"output_text","text":"好的"}]','secret-value-reply',clock_timestamp())`)
	evaluationExec(t, db, "UPDATE ai_agent_runs SET status='completed',finished_at=clock_timestamp() WHERE id='secret-value'")
	service := memory.NewMemoryExtractionService(db, fixedCandidateExtractor{body: `{"candidates":[]}`})
	if err := service.EvaluateRun(run, "secret-value"); err != nil {
		t.Fatal(err)
	}
	count(0, secretKey)
	var category string
	if err := db.Raw(`SELECT error_category FROM ai_memory_evaluations WHERE run_id='secret-value'`).Scan(&category).Error; err != nil || category != "" {
		t.Fatalf("sensitive turn skipped mechanically: %q %v", category, err)
	}
}

func TestMemoryDelegatedSavePostgres(t *testing.T) {
	db, ctx := memoryFixture0110(t)
	applyTestMigration(t, db, "0111_memory_retirement.sql")
	evaluationExec(t, db, `INSERT INTO ai_memory_project_grants(tenant_id,user_id,project_id) VALUES('tenant-a','user-a','scope')`)
	// The user delegates saving the assistant's own lesson; the content is
	// model-authored, not a verbatim user fragment.
	run := evaluationRun(t, db, ctx, "delegated", "scope", "你自己记住这个教训")
	body := `{"candidates":[{"kind":"event","summary":"语音合成教训","content":"百炼语音合成仅支持 WAV 格式，音色须按官方列表选择","occurred_at":null,"occurred_end_at":null,"occurred_timezone":"","date_precision":"unknown","valid_from":null,"valid_to":null,"confidence":0.75,"sensitivity":"normal","importance":80,"explicit_user_intent":true,"delegated_summary":true,"source_message_ids":["delegated"],"reason":"procedure","attribute_key":"","attribute_value":""}]}`
	writer := memory.NewMemoryExtractionService(db, fixedCandidateExtractor{body: body})
	saved, err := writer.Immediate(run, "delegated")
	if err != nil || !saved {
		t.Fatalf("delegated save receipt: %t %v", saved, err)
	}
	var row struct {
		Status     string
		Inferred   bool
		Explicit   bool
		ExpiresAt  *time.Time
		SourceKind string
		Citation   string
	}
	if err := db.Raw(`SELECT i.status,i.inferred,i.explicit_user_intent AS explicit,i.expires_at,e.source_kind,e.citation
 FROM ai_memory_items i JOIN ai_memory_evidence e ON (e.tenant_id,e.user_id,e.item_id)=(i.tenant_id,i.user_id,i.id)
 WHERE i.evaluation_id=(SELECT id FROM ai_memory_evaluations WHERE run_id='delegated')`).Scan(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.Status != "observing" || !row.Inferred || row.Explicit || row.ExpiresAt == nil || row.SourceKind != "assistant_inference" || row.Citation != "user_delegated_summary" {
		t.Fatalf("delegated summary not stored as derived observation: %+v", row)
	}
	if ttl := time.Until(*row.ExpiresAt); ttl < 13*24*time.Hour || ttl > 15*24*time.Hour {
		t.Fatalf("delegated summary expiry: %v", ttl)
	}
}

func TestMemoryReasoningTurnEligiblePostgres(t *testing.T) {
	db, ctx := memoryFixture0110(t)
	applyTestMigration(t, db, "0111_memory_retirement.sql")
	// A deep-thinking terminal reply carries reasoning_text beside output_text.
	evaluationExec(t, db, `UPDATE ai_messages SET content='[{"type":"reasoning_text","text":"内部思考过程"},{"type":"output_text","text":"好的，老板"}]' WHERE id='m2'`)
	fake := &fakeMemoryExtractor{outputs: []string{`{"candidates":[{"kind":"preference","summary":"称呼偏好","content":"以后请称呼我为老板","occurred_at":null,"occurred_end_at":null,"occurred_timezone":"","date_precision":"unknown","valid_from":null,"valid_to":null,"confidence":0.98,"sensitivity":"normal","importance":90,"explicit_user_intent":true,"delegated_summary":false,"source_message_ids":["m1"],"reason":"preference","attribute_key":"preferred_address","attribute_value":"老板"}]}`}}
	service := memory.NewMemoryExtractionService(db, fake)
	if err := service.EvaluateRun(ctx, "run-a"); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := db.Raw(`SELECT count(*) FROM ai_memory_items WHERE status='active' AND attribute_key='preferred_address'`).Scan(&count).Error; err != nil || count != 1 {
		t.Fatalf("reasoning turn not extracted: %d %v", count, err)
	}
	var category string
	if err := db.Raw(`SELECT error_category FROM ai_memory_evaluations WHERE run_id='run-a'`).Scan(&category).Error; err != nil || category == "ineligible_delta" {
		t.Fatalf("reasoning_text disqualified the turn: %q %v", category, err)
	}
}
