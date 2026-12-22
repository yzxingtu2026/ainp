package tests

import (
	"fmt"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	einomodel "github.com/yzxingtu2026/ainp/platform/framework/einoadapter/model"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/memory"
)

// Ordinary wording must reach durable memory without preset outcome keywords,
// while plans and speculation must not fabricate verified outcomes.
func TestMemoryAutonomyLive(t *testing.T) {
	cfg, ok := liveLLMFromEnv("AINP_TEST_LLM_", aimodel.ProtocolOpenAICompatible)
	if !ok {
		t.Skip("live LLM variables are incomplete")
	}
	db, ctx := memoryFixture0110(t)
	applyTestMigration(t, db, "0111_memory_retirement.sql")
	model, err := (einomodel.Factory{}).New(t.Context(), einoadapter.ChatModelConfig{ModelAlias: "memory", Model: &aimodel.ResolvedModel{
		ModelType: aimodel.ModelTypeChat, Protocol: cfg.protocol, BaseURL: cfg.baseURL, Credential: cfg.apiKey, RemoteModelID: cfg.model,
		Capabilities: aimodel.Capabilities{Features: []aimodel.Feature{aimodel.FeatureStructuredOutput}, StructuredOutputStrategies: []aimodel.StructuredOutputStrategy{aimodel.StructuredOutputResponseOnlyFunction}},
	}})
	if err != nil {
		t.Fatal(liveErrorDiagnostic(err))
	}
	service := memory.NewMemoryExtractionService(db, &measuredMemoryModel{model: model, t: t})
	samples := []struct {
		text string
		save bool
	}{
		{"临时文件以后统一放在项目目录", true},
		{"以后网站的文档中都要注明工具返回的数据来源", true},
		{"仅这次用表格，以后默认用列表", true},
		{"这次分批导入顺利完成", true},
		{"本次批量导入卡在超时", true},
		{"先检查表头再按仓库分批导入，十个仓库都正常入库", true},
		{"我在想如果明天先检查表头再分批导入，应该就不会超时了", false},
	}
	for i, sample := range samples {
		id := fmt.Sprintf("autonomy-%02d", i)
		project := "autonomy-" + id
		evaluationExec(t, db, "INSERT INTO ai_memory_project_grants(tenant_id,user_id,project_id) VALUES('tenant-a','user-a',?)", project)
		run := evaluationRun(t, db, ctx, id, project, sample.text)
		evaluationExec(t, db, `INSERT INTO ai_messages(id,tenant_id,conversation_id,role,status,sequence,run_id,content,idempotency_key,committed_at)
 VALUES(?,'tenant-a',?,'assistant','committed',2,?,'[{"type":"output_text","text":"好的"}]',?,clock_timestamp())`, id+"-reply", id, id, id+"-reply")
		evaluationExec(t, db, "UPDATE ai_agent_runs SET status='completed',finished_at=clock_timestamp() WHERE id=?", id)
		if writeErr := service.EvaluateRun(run, id); writeErr != nil {
			if writeErr = service.EvaluateRun(run, id); writeErr != nil {
				t.Errorf("SAMPLE %s write error %s", id, liveErrorDiagnostic(writeErr))
				continue
			}
		}
		var rows []struct {
			ID, Summary, Content string
			Sourced, Explicit    bool
		}
		if err := db.Raw(`SELECT i.id,i.summary,i.content,i.explicit_user_intent AS explicit,
 EXISTS(SELECT 1 FROM ai_memory_evidence e WHERE (e.tenant_id,e.user_id,e.item_id)=(i.tenant_id,i.user_id,i.id)
 AND e.run_id=? AND e.message_id=? AND e.revoked_at IS NULL AND e.source_kind='user_statement') sourced
 FROM ai_memory_items i JOIN ai_memory_evaluations v ON (v.tenant_id,v.id)=(i.tenant_id,i.evaluation_id) WHERE v.run_id=?`, id, id, id).Scan(&rows).Error; err != nil {
			t.Fatal(err)
		}
		if sample.save && len(rows) == 0 {
			t.Errorf("SAMPLE %s ordinary wording produced no memory: %q", id, sample.text)
		}
		for _, r := range rows {
			if strings.Contains(sample.text, "仅这次") && (strings.Contains(r.Content+r.Summary, "仅这次") || strings.Contains(r.Content+r.Summary, "用表格") || !strings.Contains(r.Content, "列表")) {
				t.Error("temporary clause leaked into durable preference")
			}
			if !sample.save && r.Explicit {
				t.Errorf("SAMPLE %s speculation became a verified result: %q", id, r.Summary)
			}
		}
		for _, r := range rows {
			// Content may be a faithful induction, not a verbatim fragment;
			// grounding is governed by the prompt and the source reference.
			t.Logf("SAMPLE %s verbatim=%v content=%q", id, strings.Contains(sample.text, r.Content), r.Content)
			if !r.Sourced {
				t.Errorf("SAMPLE %s fact lost its committed source evidence", id)
			}
			if strings.TrimSpace(r.Summary) == "" {
				t.Errorf("SAMPLE %s empty summary", id)
			}
			t.Logf("SAMPLE %s paraphrased=%v summary=%q content=%q", id, !strings.Contains(sample.text, r.Summary), r.Summary, r.Content)
		}
	}
}
