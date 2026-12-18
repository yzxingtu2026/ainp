package tests

import (
	"context"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/modules/ai/conversation"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/memory"
)

func TestMemoryRetirementPostgres(t *testing.T) {
	db, ctx := memoryFixture0110(t)
	exec := func(sql string) {
		t.Helper()
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	check := func(sql string) {
		t.Helper()
		var ok bool
		if err := db.Raw(sql).Row().Scan(&ok); err != nil || !ok {
			t.Fatalf("integrity check failed: %s (%v)", sql, err)
		}
	}
	exec(`INSERT INTO ai_memory_consolidation_batches(id,tenant_id,user_id,status,attempts,plan_json)
 VALUES('batch','tenant-a','user-a','completed',3,'{"summary":"test"}');
 INSERT INTO ai_memory_items(id,tenant_id,user_id,type,status,summary,content,confidence,sensitivity,importance,revision,date_precision,observed_at,recorded_at,created_at,updated_at,prior_review_status)
 VALUES('old','tenant-a','user-a','fact','expired','historic','historic',1,'normal',1,3,'unknown',now(),now(),now(),now(),'rejected'),
 ('live','tenant-a','user-a','fact','active','kept','kept',1,'normal',1,2,'unknown',now(),now(),now(),now(),NULL);
 INSERT INTO ai_memory_namespaces(tenant_id,user_id,scope_key) VALUES('tenant-a','user-a','old');
 INSERT INTO ai_memory_coordination(tenant_id,user_id,scope_key,key,value)
 VALUES ('tenant-a','user-a','old','kv:native-run:run-a',convert_to('completed','UTF8'));
 INSERT INTO ai_memory_governance_decisions(id,tenant_id,user_id,item_id,item_revision,action,reason,policy_version,idempotency_key)
 VALUES ('historic','tenant-a','user-a','old',2,'reject','historic','1','historic')`)
	const up = "0111_memory_retirement.sql"
	const down = "down/" + up
	const unchanged = `SELECT
 (SELECT count(*)=2 FROM ai_messages WHERE conversation_id='conversation-a')
 AND EXISTS(SELECT 1 FROM ai_memory_items WHERE id='live' AND status='active' AND revision=2 AND content='kept')
 AND EXISTS(SELECT 1 FROM ai_memory_items WHERE id='old' AND status='expired' AND revision=3 AND content='historic')
 AND EXISTS(SELECT 1 FROM ai_memory_governance_decisions WHERE id='historic' AND action='reject')
 AND NOT EXISTS(SELECT 1 FROM ai_memory_coordination WHERE key='kv:native-run:run-a')
 AND (SELECT count(*)=1 FROM ai_memory_evaluations WHERE run_id='run-a' AND status='completed')`
	for cycle := 0; cycle < 2; cycle++ {
		applyTestMigration(t, db, up)
		applyTestMigration(t, db, up) // A previously auto-migrated schema can enter the numbered runner.
		check(unchanged)
		check(`SELECT to_regclass('ai_memory_consolidation_batches') IS NULL AND (SELECT count(*)=2 FROM ai_memory_0111_archive)`)
		if err := db.Exec(`UPDATE ai_memory_governance_decisions SET action='pending_review' WHERE id='historic'`).Error; err == nil {
			t.Fatal("retired decision accepted")
		}
		fake := &fakeMemoryExtractor{outputs: []string{`{"candidates":[]}`}}
		if err := memory.NewMemoryExtractionService(db, fake).EvaluateRun(ctx, "run-a"); err != nil || fake.calls != 0 {
			t.Fatalf("legacy run replayed: %v", err)
		}
		if cycle == 1 {
			exec(`UPDATE ai_memory_items SET status='deleted',revision=revision+1 WHERE id='live'; SELECT ai_memory_erase('tenant-a','user-a',ARRAY['live'])`)
			check(`SELECT content='' AND forgotten_at IS NOT NULL FROM ai_memory_items WHERE id='live'`)
		}
		applyTestMigration(t, db, down)
		check(`SELECT prior_review_status='rejected' FROM ai_memory_items WHERE id='old'`)
		if cycle == 0 {
			check(unchanged)
			check(`SELECT attempts=3 AND plan_json->>'summary'='test' FROM ai_memory_consolidation_batches WHERE id='batch'`)
		} else {
			check(`SELECT plan_json='{}' AND (SELECT content='' FROM ai_memory_items WHERE id='live') FROM ai_memory_consolidation_batches WHERE id='batch'`)
		}
	}
}

type unavailableLearning struct{ calls int }

func (h *unavailableLearning) FlushBeforeCompaction(context.Context, string, uint64, uint64) error {
	h.calls++
	return context.DeadlineExceeded
}
func TestMemoryFlushIsolationPostgres(t *testing.T) {
	db, ctx := memoryFixture0110(t)
	applyTestMigration(t, db, "0111_memory_retirement.sql")
	service := conversation.NewContextCompactionService(db, conversation.NewConversationService(db, nil), nil)
	hook := &unavailableLearning{}
	service.SetMemoryFlushHook(hook)
	if err := service.FlushBeforeSummarization(ctx, "conversation-a"); err != nil || hook.calls != 1 {
		t.Fatalf("failed learning blocked summary: %v calls=%d", err, hook.calls)
	}
	if err := service.FlushBeforeSummarization(ctx, "missing"); err == nil || hook.calls != 1 {
		t.Fatal("unavailable session bypassed authorization")
	}
}
