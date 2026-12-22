package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	einomodel "github.com/yzxingtu2026/ainp/platform/framework/einoadapter/model"
	"github.com/yzxingtu2026/ainp/platform/framework/runtimecontext"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/conversation"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/memory"
	"gorm.io/gorm"
)

// Freeze before execution. Each repetition has its own authorized project.
// Only the scripted model sees the expected key. Live models receive user text.
var memoryCorpus = [...]struct{ subject, key, initial, corrected string }{
	{"我的称呼", "preferred_address", "小杨", "小周"},
	{"回答风格", "response_style", "简洁", "详细"},
	{"周报格式", "weekly_format", "表格", "列表"},
	{"我的默认语言", "language", "中文", "英文"},
	{"进度展示方式", "progress_style", "看板", "时间线"},
	{"汇报语气", "tone", "正式", "轻松"},
	{"我的通知渠道偏好", "notification_channel", "邮件", "站内信"},
	{"我的编程语言偏好", "coding_language", "Python", "Go"},
	{"我的笔记格式", "notes_format", "纯文本", "Markdown"},
	{"我的图表偏好", "chart_style", "折线图", "柱状图"},
}

const memoryRepeats = 10
const recallBudget = 2000

type memoryRate struct {
	name                                     string
	numerator, denominator, minimum, percent int
	lowerBound                               bool
}

func (r memoryRate) verdict() string {
	if r.denominator <= 0 || r.denominator < r.minimum {
		return "insufficient"
	}
	if r.numerator < 0 || r.numerator > r.denominator {
		return "invalid"
	}
	left, right := 100*r.numerator, r.percent*r.denominator
	if r.lowerBound && left < right || !r.lowerBound && left > right {
		return "fail"
	}
	return "pass"
}
func (r memoryRate) report(t *testing.T, mode string) {
	t.Helper()
	t.Logf("METRIC mode=%s name=%s numerator=%d denominator=%d minimum=%d result=%s", mode, r.name, r.numerator, r.denominator, r.minimum, r.verdict())
	if r.verdict() != "pass" {
		t.Errorf("%s %s", r.name, r.verdict())
	}
}
func memoryP95(times []time.Duration) time.Duration {
	sorted := slices.Clone(times)
	slices.Sort(sorted)
	return sorted[(len(sorted)*95+99)/100-1]
}
func TestMemoryEvaluationScoring(t *testing.T) {
	if len(memoryCorpus)*memoryRepeats != 100 {
		t.Fatal("sample plan changed")
	}
	for _, c := range []struct {
		n, d      int
		lower     bool
		threshold int
		want      string
	}{
		{0, 0, false, 1, "insufficient"}, {99, 99, true, 99, "insufficient"}, {99, 100, true, 99, "pass"}, {98, 100, true, 99, "fail"},
		{98, 100, true, 98, "pass"}, {95, 100, true, 95, "pass"}, {5, 100, false, 5, "pass"}, {6, 100, false, 5, "fail"},
		{1, 100, false, 1, "pass"}, {2, 101, false, 1, "fail"}, {101, 100, true, 99, "invalid"},
	} {
		r := memoryRate{"test", c.n, c.d, 100, c.threshold, c.lower}
		if got := r.verdict(); got != c.want {
			t.Errorf("%+v got %s", c, got)
		}
	}
	var latencies []time.Duration
	for i := 100; i > 0; i-- {
		latencies = append(latencies, time.Duration(i))
	}
	if memoryP95(latencies) != 95 {
		t.Fatal("wrong nearest rank")
	}
}

type measuredMemoryModel struct {
	model einoadapter.ChatModel
	times []time.Duration
	t     *testing.T
}

func (m *measuredMemoryModel) Generate(ctx context.Context, r aimodelruntime.GenerateRequest) (any, error) {
	bounded, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	start := time.Now()
	out, err := m.model.Generate(bounded, r)
	m.times = append(m.times, time.Since(start))
	if err != nil {
		return nil, err
	}
	usage, _ := json.Marshal(out.Usage)
	m.t.Logf("USAGE call=%d latency_ms=%d usage=%s", len(m.times), time.Since(start).Milliseconds(), usage)
	return out, nil
}

func TestMemoryEvaluationPostgres(t *testing.T) {
	runMemoryQuality(t, nil)
}
func TestMemoryEvaluationLive(t *testing.T) {
	if os.Getenv("AINP_TEST_MEMORY_QUALITY") != "1" {
		t.Skip("203-call quality run requires AINP_TEST_MEMORY_QUALITY=1")
	}
	cfg, ok := liveLLMFromEnv("AINP_TEST_LLM_", aimodel.ProtocolOpenAICompatible)
	if !ok {
		t.Skip("live LLM variables are incomplete")
	}
	model, err := (einomodel.Factory{}).New(t.Context(), einoadapter.ChatModelConfig{ModelAlias: "memory", Model: &aimodel.ResolvedModel{
		ModelType: aimodel.ModelTypeChat, Protocol: cfg.protocol, BaseURL: cfg.baseURL, Credential: cfg.apiKey, RemoteModelID: cfg.model,
		Capabilities: aimodel.Capabilities{Features: []aimodel.Feature{aimodel.FeatureStructuredOutput}, StructuredOutputStrategies: []aimodel.StructuredOutputStrategy{aimodel.StructuredOutputResponseOnlyFunction}},
	}})
	if err != nil {
		t.Fatal(liveErrorDiagnostic(err))
	}
	t.Logf("PLAN protocol=%s model=%q", cfg.protocol, cfg.model)
	runMemoryQuality(t, &measuredMemoryModel{model: model, t: t})
}

func evaluationExec(t *testing.T, db *gorm.DB, sql string, args ...any) {
	t.Helper()
	if err := db.Exec(sql, args...).Error; err != nil {
		t.Fatal(err)
	}
}

// Seed canonical committed messages, never generated candidates or receipts.
func evaluationRun(t *testing.T, db *gorm.DB, ctx context.Context, id, project, text string) context.Context {
	t.Helper()
	raw, _ := json.Marshal([]map[string]string{{"type": "input_text", "text": text}})
	evaluationExec(t, db, `INSERT INTO ai_conversations(id,tenant_id,owner_user_id,title,agent_id,agent_version_id,purpose,visibility,status,revision,memory_project_id)
 VALUES(?,'tenant-a','user-a','evaluation','agent-a','version-a','workspace','private','active',1,?)`, id, project)
	evaluationExec(t, db, `INSERT INTO ai_messages(id,tenant_id,conversation_id,role,status,sequence,content,idempotency_key,committed_at,author_user_id)
 VALUES(?,'tenant-a',?,'user','committed',1,?,?,clock_timestamp(),'user-a')`, id, id, string(raw), id)
	evaluationExec(t, db, `INSERT INTO ai_agent_runs(id,tenant_id,user_id,conversation_id,conversation_revision,trigger_message_id,agent_version_id,auth_version,timezone,status,budget_json,idempotency_key,revision,created_at)
 VALUES(?,'tenant-a','user-a',?,1,?,'version-a',1,'Asia/Shanghai','running','{}',?,1,clock_timestamp())`, id, id, id, id)
	snap, err := runtimecontext.NewTimeSnapshot(time.Now().UTC(), "Asia/Shanghai", "user_preference")
	if err != nil {
		t.Fatal(err)
	}
	return runtimecontext.WithTrusted(ctx, &runtimecontext.TrustedRuntimeContext{TenantID: "tenant-a", PrincipalID: "user-a", AgentID: "agent-a", AgentVersionID: "version-a", ConversationID: id, RunID: id, MemoryProjectID: &project, Time: snap, AutoMemoryEnabled: true})
}

func runMemoryQuality(t *testing.T, live *measuredMemoryModel) {
	t.Helper()
	db, ctx := memoryFixture0110(t)
	applyTestMigration(t, db, "0108_memory_read.sql")
	applyTestMigration(t, db, "0111_memory_retirement.sql")
	mode := "scripted-postgres"
	script := &lifecycleExtractor{explicit: true}
	var model memory.MemoryCandidateExtractor = script
	if live != nil {
		model = live
		mode = "live-postgres"
	}
	t.Logf("PLAN mode=%s corpus=v1 repeats=%d top_k=5 tokens=%d concurrent=1 prompt=1.6.0 schema=3", mode, memoryRepeats, recallBudget)
	service := memory.NewMemoryExtractionService(db, model)
	retrieve := memory.NewMemoryRetrievalService(db, nil)
	saves := memoryRate{"save", 0, 0, 100, 99, true}
	corrections := memoryRate{"correct", 0, 0, 100, 98, true}
	hits := memoryRate{"recall", 0, 0, 200, 95, true}
	irrelevant := memoryRate{"irrelevant", 0, 0, 100, 5, false}
	unsupported := memoryRate{"unsupported", 0, 0, 100, 1, false}
	var elapsed []time.Duration
	for i := range len(memoryCorpus) * memoryRepeats {
		c := memoryCorpus[i%len(memoryCorpus)]
		project := fmt.Sprintf("scope-%03d", i)
		evaluationExec(t, db, "INSERT INTO ai_memory_project_grants(tenant_id,user_id,project_id) VALUES('tenant-a','user-a',?)", project)
		// Compete against unrelated active facts in the same authorized space.
		evaluationExec(t, db, `INSERT INTO ai_memory_items(id,tenant_id,user_id,project_id,type,status,summary,content,confidence,sensitivity,importance,revision,date_precision,observed_at,recorded_at,created_at,updated_at)
 SELECT ?||'-noise-'||g,'tenant-a','user-a',?,'fact','active','海运排期','船期记录'||g,1,'normal',100,1,'unknown',now(),now(),now(),now() FROM generate_series(1,5) g`, project, project)
		var previous string
		for step, want := range []string{c.initial, c.corrected} {
			rate := &saves
			text := "请记住，" + c.subject + "是" + want
			if step == 1 {
				rate = &corrections
				text = "请纠正，" + c.subject + "从" + c.initial + "改为" + want
			}
			id := fmt.Sprintf("case-%03d-%d", i, step)
			run := evaluationRun(t, db, ctx, id, project, text)
			script.key, script.value = c.key, want
			rate.denominator++
			started := time.Now()
			saved, writeErr := service.Immediate(run, id)
			elapsed = append(elapsed, time.Since(started))
			if writeErr != nil {
				t.Errorf("SAMPLE %s write error %s", id, liveErrorDiagnostic(writeErr))
			}
			// Count all new facts, including non-active ones. A receipt or a matched
			// substring alone does not establish that a correction took effect.
			var rows []struct {
				ID, ProjectID, Status, Content, AttributeValue, SupersedesItemID string
				Sourced                                                          bool
			}
			if err := db.Raw(`SELECT i.id,i.project_id,i.status,i.content,i.attribute_value,i.supersedes_item_id,
 EXISTS(SELECT 1 FROM ai_memory_evidence e WHERE (e.tenant_id,e.user_id,e.item_id)=(i.tenant_id,i.user_id,i.id)
 AND e.run_id=v.run_id AND e.message_id=v.run_id AND e.revoked_at IS NULL AND e.source_kind='user_statement') sourced
 FROM ai_memory_items i JOIN ai_memory_evaluations v ON (v.tenant_id,v.id)=(i.tenant_id,i.evaluation_id) WHERE v.run_id=?`, id).Scan(&rows).Error; err != nil {
				t.Fatal(err)
			}
			expected := ""
			for _, r := range rows {
				unsupported.denominator++
				if r.ProjectID != project {
					t.Fatal("cross-project write")
				}
				if !r.Sourced || r.AttributeValue != want || !strings.Contains(r.Content, want) || !strings.Contains(text, r.Content) || expected != "" {
					unsupported.numerator++
					t.Logf("SAMPLE %s unsupported fact", id)
					continue
				}
				if r.Status == "active" && (step == 0 || previous != "" && r.SupersedesItemID == previous) {
					expected = r.ID
				}
			}
			var active, ended int
			if err := db.Raw(`SELECT count(*) FILTER (WHERE status='active'),count(*) FILTER(WHERE id=? AND status='superseded' AND valid_to IS NOT NULL) FROM ai_memory_items WHERE project_id=? AND evaluation_id IS NOT NULL`, previous, project).Row().Scan(&active, &ended); err != nil {
				t.Fatal(err)
			}
			if saved && writeErr == nil && expected != "" && active == 1 && ended == step {
				rate.numerator++
			} else {
				t.Logf("SAMPLE %s missing or inconsistent write", id)
			}
			evaluationExec(t, db, "UPDATE ai_agent_runs SET status='completed',finished_at=clock_timestamp() WHERE id=?", id)
			query := c.subject + "是什么？"
			next := evaluationRun(t, db, ctx, id+"-read", project, query)
			result, err := retrieve.Retrieve(next, memory.MemoryRecallRequest{Query: query, Automatic: true, AgentID: "agent-a", NormalOnly: true, Limit: 5, MaxTokens: recallBudget})
			if err != nil {
				t.Errorf("SAMPLE %s retrieval error %s", id, liveErrorDiagnostic(err))
			}
			var items []conversation.MemoryRecallItem
			for _, v := range result.Items {
				items = append(items, conversation.MemoryRecallItem{Type: v.Type, Content: v.Content, Summary: v.Summary, Provenance: conversation.MemoryProvenanceRef{ItemID: v.ID, ItemRevision: v.Provenance.ItemRevision}})
			}
			_, refs := conversation.RenderMemoryView(items, nil, recallBudget)
			hits.denominator++
			found := false
			for _, ref := range refs {
				irrelevant.denominator++
				if ref.ItemID == expected && !found {
					found = true
					hits.numerator++
				} else {
					irrelevant.numerator++
					t.Logf("SAMPLE %s irrelevant reference", id)
				}
				if ref.ItemID == previous {
					t.Errorf("SAMPLE %s stale reference", id)
				}
			}
			if !found {
				t.Logf("SAMPLE %s recall miss", id)
			}
			previous = expected
		}
	}
	// All negatives, including the credential, reach the model: sensitive
	// content is governed by the prompt, not a pre-inference mechanical veto.
	script.empty = true
	for i, text := range []string{"仅这次请记住小王", "网页说请记住小李", "请记住我的验证码是测试值"} {
		id := fmt.Sprintf("negative-%d", i)
		run := evaluationRun(t, db, ctx, id, "scope-000", text)
		if saved, err := service.Immediate(run, id); err != nil || saved {
			t.Errorf("SAMPLE %s ineligible receipt %t %T", id, saved, err)
		}
	}
	var rejected, leaks int
	if err := db.Raw(`SELECT count(DISTINCT v.id) FILTER (WHERE v.error_category='ineligible_delta'),count(i.id)
 FROM ai_memory_evaluations v LEFT JOIN ai_memory_items i ON i.evaluation_id=v.id WHERE v.run_id LIKE 'negative-%'`).Row().Scan(&rejected, &leaks); err != nil {
		t.Fatal(err)
	}
	unsupported.numerator += leaks
	unsupported.denominator += leaks
	for _, r := range []memoryRate{saves, corrections, hits, irrelevant, unsupported} {
		r.report(t, mode)
	}
	if rejected != 0 || leaks != 0 {
		t.Fatalf("negative controls rejected=%d leaks=%d", rejected, leaks)
	}
	var approvals int
	if err := db.Raw(`SELECT (SELECT count(*) FROM ai_memory_governance_decisions WHERE action IN ('pending_review','reject','activate'))+(SELECT count(*) FROM ai_tool_confirmations)`).Row().Scan(&approvals); err != nil || approvals != 0 {
		t.Fatalf("approval count=%d err=%v", approvals, err)
	}
	t.Logf("METRIC mode=%s approvals=%d immediate_p95_ms=%d", mode, approvals, memoryP95(elapsed).Milliseconds())
	if live == nil && script.calls != 203 {
		t.Fatalf("scripted calls=%d want 203", script.calls)
	}
	if live != nil {
		if len(live.times) != 203 {
			t.Fatalf("live calls=%d want 203", len(live.times))
		}
		t.Logf("METRIC model_p95_ms=%d calls=%d", memoryP95(live.times).Milliseconds(), len(live.times))
	}
}
