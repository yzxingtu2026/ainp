package tests

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/capability"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/memory"
)

func memoryTimeCandidateBody(runID, occurred, confidence string) string {
	return fmt.Sprintf(`{"candidates":[{"kind":"event","summary":"会议时间","content":"用户确认会议在12月23日晚七点","occurred_at":%s,"occurred_end_at":null,"occurred_timezone":"","date_precision":"unknown","valid_from":null,"valid_to":null,"confidence":%s,"sensitivity":"normal","importance":60,"explicit_user_intent":true,"delegated_summary":false,"source_message_ids":[%q],"reason":"event","attribute_key":"","attribute_value":""}]}`, occurred, confidence, runID)
}

// 模型日期格式抖动不应 permanently 杀掉整轮自动学习：常见宽松写法归一化接受，
// 仍无法解析时按可重试错误交给 job 重试上限兜底；结构性违规保持永久拒绝。
func memoryTimeExtractionApp(t *testing.T, writer *memory.MemoryExtractionService) job.Handler {
	t.Helper()
	capabilities := capability.NewRegistry()
	if err := capabilities.Register(capability.Capability{ID: "ai", Name: "AI"}); err != nil {
		t.Fatal(err)
	}
	a := &app.App{Actions: action.NewRegistry(nil, nil), Capabilities: capabilities, Jobs: &job.Runtime{Registry: job.NewRegistry(), Enqueuer: &dreamQueue{}, Enabled: true}, Outbox: &outbox.Runtime{Definitions: outbox.NewDefinitionRegistry(), Handlers: outbox.NewHandlerRegistry()}}
	if err := memory.RegisterMemoryExtraction(a, writer, nil); err != nil {
		t.Fatal(err)
	}
	worker, ok := a.Jobs.Registry.Handler(memory.MemoryExtractionJobType)
	if !ok {
		t.Fatal("missing extraction worker")
	}
	return worker
}

func TestMemoryExtractionTimeFormatToleranceAndRetryClass(t *testing.T) {
	db, ctx := memoryFixture0110(t)
	evaluationExec(t, db, `INSERT INTO ai_memory_project_grants(tenant_id,user_id,project_id) VALUES('tenant-a','user-a','scope')`)

	lenientCtx := evaluationRun(t, db, ctx, "time-lenient", "scope", "记住会议时间")
	lenientWriter := memory.NewMemoryExtractionService(db, fixedCandidateExtractor{body: memoryTimeCandidateBody("time-lenient", `"2026-12-23 19:09:00"`, "0.8")})
	saved, err := lenientWriter.Immediate(lenientCtx, "time-lenient")
	if err != nil || !saved {
		t.Fatalf("common space-separated datetime must be accepted: %t %v", saved, err)
	}
	var occurredNull bool
	if err := db.Raw(`SELECT occurred_at IS NULL FROM ai_memory_items WHERE evaluation_id=(SELECT id FROM ai_memory_evaluations WHERE run_id='time-lenient')`).Scan(&occurredNull).Error; err != nil || occurredNull {
		t.Fatalf("lenient datetime must persist as occurred time: %t %v", occurredNull, err)
	}

	badCtx := evaluationRun(t, db, ctx, "time-bad", "scope", "记住会议时间")
	evaluationExec(t, db, `UPDATE ai_agent_runs SET status='completed' WHERE id='time-bad'`)
	evaluationExec(t, db, `INSERT INTO ai_messages(id,tenant_id,conversation_id,role,status,sequence,content,idempotency_key,committed_at,run_id) VALUES(?,'tenant-a',?,'assistant','committed',2,'[{"type":"output_text","text":"好的，已记住会议时间"}]',?,clock_timestamp(),?)`, "time-bad-reply", "time-bad", "time-bad-reply", "time-bad")
	badWriter := memory.NewMemoryExtractionService(db, fixedCandidateExtractor{body: memoryTimeCandidateBody("time-bad", `"2026年12月23日"`, "0.8")})
	worker := memoryTimeExtractionApp(t, badWriter)
	payload := json.RawMessage(`{"run_id":"time-bad"}`)
	err = worker.Handle(badCtx, job.Envelope{}, payload, testTaskReporter{})
	if err == nil || job.IsPermanent(err) {
		t.Fatalf("unparseable model date must stay retryable, got permanent=%v err=%v", job.IsPermanent(err), err)
	}

	structuralCtx := evaluationRun(t, db, ctx, "time-structural", "scope", "记住会议时间")
	evaluationExec(t, db, `UPDATE ai_agent_runs SET status='completed' WHERE id='time-structural'`)
	evaluationExec(t, db, `INSERT INTO ai_messages(id,tenant_id,conversation_id,role,status,sequence,content,idempotency_key,committed_at,run_id) VALUES(?,'tenant-a',?,'assistant','committed',2,'[{"type":"output_text","text":"好的，已记住会议时间"}]',?,clock_timestamp(),?)`, "time-structural-reply", "time-structural", "time-structural-reply", "time-structural")
	structuralWriter := memory.NewMemoryExtractionService(db, fixedCandidateExtractor{body: memoryTimeCandidateBody("time-structural", "null", "2")})
	structuralWorker := memoryTimeExtractionApp(t, structuralWriter)
	err = structuralWorker.Handle(structuralCtx, job.Envelope{}, json.RawMessage(`{"run_id":"time-structural"}`), testTaskReporter{})
	if err == nil || !job.IsPermanent(err) {
		t.Fatalf("structural candidate violation must stay permanent: %v", err)
	}
}
