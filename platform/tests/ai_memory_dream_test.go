package tests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aiagentruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	einomodel "github.com/yzxingtu2026/ainp/platform/framework/einoadapter/model"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/prompt"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/memory"
	"gorm.io/gorm"
)

type dreamGenerator struct {
	calls  int
	output string
	before func() error
	live   einoadapter.ChatModel
	usage  aimodelruntime.Usage
}

func (g *dreamGenerator) Generate(ctx context.Context, r aimodelruntime.GenerateRequest) (any, error) {
	g.calls++
	if r.ModelAlias != "dream-test" || !strings.Contains(strings.ToLower(r.Instructions), "dream") || r.StructuredOutput == nil || !json.Valid(r.StructuredOutput.Schema) || len(r.Tools) > 0 || strings.Contains(r.Messages[0].Content[0].Text, "private-sentinel") {
		return nil, errors.New("unexpected dream input")
	}
	if g.before != nil {
		if err := g.before(); err != nil {
			return nil, err
		}
	}
	if g.live != nil {
		result, err := g.live.Generate(ctx, r)
		if err == nil {
			g.usage = result.Usage
		}
		return result, err
	}
	return aimodelruntime.GenerateResponse{FinishReason: aimodelruntime.FinishCompleted, Output: []aimodelruntime.OutputItem{{Type: aimodelruntime.PartOutputText, Text: g.output}}}, nil
}

func dreamSchema(t *testing.T) (*gorm.DB, context.Context, aimemory.Namespace) {
	t.Helper()
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	if err := prompt.LoadDir("../prompts"); err != nil {
		t.Fatal(err)
	}
	if err := memory.RegisterTenantModels(); err != nil {
		t.Fatal(err)
	}
	admin, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	name := "ainp_dream_" + uuid.NewString()[:8]
	if err := admin.Exec("CREATE SCHEMA " + name).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Exec("DROP SCHEMA " + name + " CASCADE").Error })
	db, err := database.Open(dsn + " search_path=" + name)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&memory.MemoryItem{}, &memory.MemoryEvidence{}, &memory.MemoryRelation{}, &memory.MemoryGovernanceDecision{}); err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if err := db.Exec(q, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TABLE tenant_accounts(tenant_id text,id text,status text,auth_version bigint,memory_epoch bigint,memory_cutoff timestamptz,memory_access_cutoff timestamptz,memory_write_cutoff timestamptz,memory_history_cutoff timestamptz,PRIMARY KEY(tenant_id,id));
 CREATE TABLE tenant_setting_values(tenant_id text,setting_key text,value_json jsonb);
 CREATE TABLE user_setting_values(tenant_id text,account_id text,setting_key text,value_json jsonb);
 CREATE TABLE ai_agents(tenant_id text,id text,owner_user_id text,status text,visibility text,PRIMARY KEY(tenant_id,id));
 CREATE TABLE ai_conversations(tenant_id text,id text,owner_user_id text,agent_id text,agent_version_id text,status text,purpose text,temporary bool,memory_project_id text);
 CREATE TABLE ai_agent_versions(tenant_id text,id text,agent_id text,memory_policy jsonb);
 CREATE TABLE ai_messages(tenant_id text,id text,conversation_id text,role text,status text,author_user_id text,committed_at timestamptz,run_id text,sequence bigint,content jsonb NOT NULL DEFAULT '[]'::jsonb);
 CREATE TABLE ai_agent_runs(tenant_id text,id text,user_id text,conversation_id text,agent_version_id text,trigger_message_id text,status text,auth_version bigint,workflow_run_id text,conversation_revision bigint NOT NULL DEFAULT 1,completion_reason text NOT NULL DEFAULT '',terminal_reason text NOT NULL DEFAULT '',safe_summary text NOT NULL DEFAULT '',PRIMARY KEY(tenant_id,id));
 CREATE TABLE ai_tool_invocations(tenant_id text,id text,principal_id text,agent_run_id text,tool_call_id text,tool_id text,source text,status text,error_category text NOT NULL DEFAULT '',started_at timestamptz NOT NULL DEFAULT now(),finished_at timestamptz,duration_ms bigint,result_json jsonb NOT NULL DEFAULT '{}'::jsonb,confirmation_id text,auto_approved bool NOT NULL DEFAULT false,risk text NOT NULL DEFAULT '',side_effect text NOT NULL DEFAULT '',PRIMARY KEY(tenant_id,id));
 CREATE TABLE ai_tool_confirmations(tenant_id text,id text,invocation_id text,arguments_json jsonb NOT NULL DEFAULT '{}'::jsonb,PRIMARY KEY(tenant_id,id));
 CREATE TABLE ai_memory_forget_receipts(tenant_id text,user_id text,run_id text,deleted_count bigint,created_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(tenant_id,user_id,run_id));
 INSERT INTO tenant_accounts VALUES('t','u','enabled',1,0,NULL),('t','other','enabled',1,0,NULL);
 INSERT INTO ai_agents VALUES('t','a','u','enabled','private');`)
	exec(`INSERT INTO ai_agent_versions VALUES('t','v','a',?)`, dreamPolicyJSON(t))
	applyTestMigration(t, db, "0106_native_memory.sql")
	applyTestMigration(t, db, "0109_memory_dream.sql")
	applyTestMigration(t, db, "0112_memory_task_trace.sql")
	return db, auth.WithContext(context.Background(), &auth.Context{Realm: auth.RealmTenant, TenantID: "t", PrincipalID: "u", Authenticated: true}), aimemory.Namespace{TenantID: "t", UserID: "u"}
}

func dreamPolicyJSON(t *testing.T) []byte {
	t.Helper()
	p := aimemory.SystemDefaultPolicy()
	p.Enabled = true
	p.ConsolidationModelAlias = "dream-test"
	policy, _ := json.Marshal(p)
	return policy
}

func dreamDB(t *testing.T) (*gorm.DB, context.Context, aimemory.Namespace) {
	t.Helper()
	db, ctx, n := dreamSchema(t)
	exec := func(q string, args ...any) {
		t.Helper()
		if err := db.Exec(q, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	policy := dreamPolicyJSON(t)
	for i, text := range []string{"库存整批导入跑到一半就停了，卡在超时。", "先检查表头再按仓库分批导入，十个仓库都正常入库。", "汇报导入进度时用看板", "private-sentinel"} {
		id := fmt.Sprintf("item-%d", i+1)
		exec(`INSERT INTO ai_memory_items(tenant_id,user_id,id,type,status,summary,content,confidence,sensitivity,importance,revision,date_precision,observed_at,recorded_at,explicit_user_intent,policy_json) VALUES('t','u',?,?,'active',?,?,0.99,'normal',90,1,'unknown',now(),now(),true,?)`, id, []string{"event", "event", "preference", "fact"}[i], text, text, policy)
		for j := 0; j < []int{1, 2, 2, 1}[i]; j++ {
			source := fmt.Sprintf("ref-%d-%d", i, j)
			exec(`INSERT INTO ai_conversations VALUES('t',?,'u','a','v','active','workspace',?,NULL)`, source, i == 3)
			exec(`INSERT INTO ai_messages(tenant_id,id,conversation_id,role,status,author_user_id,committed_at) VALUES('t',?,?,'user','committed','u',now())`, source, source)
			exec(`INSERT INTO ai_agent_runs(tenant_id,id,user_id,conversation_id,agent_version_id,trigger_message_id,status,auth_version) VALUES('t',?,'u',?,'v',?,'completed',1)`, source, source, source)
			exec(`INSERT INTO ai_memory_evidence(tenant_id,user_id,id,item_id,source_kind,actor_user_id,agent_id,agent_version_id,conversation_id,message_id,run_id,source_revision,content_hash,created_at) VALUES('t','u',?,?,'user_statement','u','a','v',?,?,?,1,?,now())`, source, id, source, source, source, aimemory.ContentHash(text))
		}
	}
	return db, ctx, n
}

func TestMemoryDreamPostgres(t *testing.T) {
	db, ctx, n := dreamDB(t)
	query := func(want int, q string) {
		t.Helper()
		var got int
		if err := db.Raw(q).Scan(&got).Error; err != nil || got != want {
			t.Fatalf("count got %d want %d (%v): %s", got, want, err, q)
		}
	}
	exec := func(q string) {
		t.Helper()
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	body, err := os.ReadFile("testdata/memory/dream.json")
	if err != nil {
		t.Fatal(err)
	}
	g := &dreamGenerator{output: string(body)}
	service := memory.NewMemoryConsolidationService(db, g)
	g.before = func() error { return context.DeadlineExceeded }
	if err := service.Consolidate(ctx, n.UserID); err == nil || g.calls != 1 {
		t.Fatalf("timeout should not commit: calls=%d err=%v", g.calls, err)
	}
	query(0, "SELECT count(*) FROM ai_memory_dream_cursors")
	g.before = nil
	g.before = func() error {
		other := memory.NewMemoryConsolidationService(db, g)
		if !errors.Is(other.Consolidate(ctx, n.UserID), aimemory.ErrLeaseUnavailable) {
			return errors.New("second worker acquired same space")
		}
		return nil
	}
	if err := service.Consolidate(ctx, n.UserID); err != nil {
		t.Fatal(err)
	}
	g.before = nil
	restarted := memory.NewMemoryConsolidationService(db, g)
	if err := restarted.Consolidate(ctx, n.UserID); err != nil || g.calls != 2 {
		t.Fatalf("replay: %v, calls=%d", err, g.calls)
	}
	query(3, "SELECT count(*) FROM ai_memory_dream_cursors")
	query(7, "SELECT count(*) FROM ai_memory_dream_notes")
	query(6, "SELECT count(*) FROM ai_memory_evidence")
	query(2, "SELECT count(*) FROM ai_memory_dream_topics")
	backend, err := memory.NewNativeBackend(db, memory.TrustedNamespaceAuthorizer{DB: tenant.GuardedDB(db)})
	if err != nil {
		t.Fatal(err)
	}
	reader := backend.TopicReader()
	files, err := reader.List(ctx, n, "")
	if err != nil || len(files) != 6 {
		t.Fatalf("native index count=%d err=%v", len(files), err)
	}
	experiences, plain := 0, 0
	for _, file := range files {
		if strings.HasPrefix(file.Path, "dream/experience-") {
			experiences++
		}
		if strings.HasPrefix(file.Path, "memory/") {
			plain++
		}
		full, err := reader.Read(ctx, n, file.Path)
		if err != nil || full.ItemRevision != 1 || full.ItemID == "" || full.ContentHash != aimemory.ContentHash(full.Content) {
			t.Fatalf("invalid topic source: %v", err)
		}
	}
	if experiences != 2 || plain != 2 {
		t.Fatalf("experience index entries=%d plain=%d", experiences, plain)
	}

	rows, err := restarted.Results(ctx, n)
	if err != nil || len(rows) != 7 {
		t.Fatalf("result count=%d err=%v", len(rows), err)
	}
	for _, r := range rows {
		if len(r.Sources) == 0 || r.Sources[0].Revision != 1 || len(r.Sources[0].Evidence) == 0 {
			t.Fatal("missing provenance")
		}
		switch r.Kind {
		case "failure":
			if r.Confidence != "observed" || r.ExpiresAt == nil {
				t.Fatal("one failure became permanent")
			}
		case "success", "preference":
			if r.Confidence != "confirmed" || len(r.Sources[0].Evidence) != 2 {
				t.Fatal("cross-session experience not confirmed")
			}
		}
	}
	other := n
	other.UserID = "other"
	if _, err := service.Results(ctx, other); !errors.Is(err, aimemory.ErrUnauthorized) {
		t.Fatal("cross-user read")
	}
	exec("UPDATE ai_memory_items SET revision=revision+1 WHERE id='item-1'")
	g.output = `{"operations":[{"operation":"summary","kind":"topic","title":"超时","summary":"整批导入超时","sources":[1]},{"operation":"summary","kind":"stage","title":"首次试运行","summary":"首次试运行失败","sources":[1]}]}`
	g.before = func() error {
		return db.Exec("UPDATE ai_memory_items SET status='revoked',forgotten_at=now(),revision=revision+1 WHERE id='item-1'").Error
	}
	if err := service.Consolidate(ctx, n.UserID); !errors.Is(err, aimemory.ErrRevisionConflict) {
		t.Fatalf("in-flight revoke: %v", err)
	}
	query(7, "SELECT count(*) FROM ai_memory_dream_notes")
	query(0, "SELECT count(*) FROM ai_memory_dream_topics")
	rows, err = service.Results(ctx, n)
	if err != nil || len(rows) != 3 {
		t.Fatalf("forgotten source leaked: %d %v", len(rows), err)
	}
	exec("UPDATE ai_agents SET status='disabled'")
	if rows, err = service.Results(ctx, n); err != nil || len(rows) != 0 {
		t.Fatal("revoked agent leaked")
	}
	exec("UPDATE ai_agents SET status='enabled'; UPDATE ai_memory_items SET status='observing',expires_at=now()-interval '1 day' WHERE id='item-2'")
	if err := service.Consolidate(ctx, n.UserID); err != nil {
		t.Fatal(err)
	}
	query(1, "SELECT count(*) FROM ai_memory_items WHERE status='expired'")
	query(1, "SELECT count(*) FROM ai_memory_items WHERE id='item-3' AND status='active'")
	exec("UPDATE tenant_accounts SET memory_epoch=memory_epoch+1,memory_cutoff=now()")
	if rows, err = service.Results(ctx, n); err != nil || len(rows) != 0 {
		t.Fatal("cutoff leaked")
	}
	applyTestMigration(t, db, "down/0112_memory_task_trace.sql")
	applyTestMigration(t, db, "down/0109_memory_dream.sql")
	query(6, "SELECT count(*) FROM ai_memory_evidence")
	query(4, "SELECT count(*) FROM ai_memory_items")
}

func TestMemoryDreamLive(t *testing.T) {
	cfg, ok := liveLLMFromEnv("AINP_TEST_LLM_", aimodel.ProtocolOpenAICompatible)
	if !ok {
		t.Skip("live LLM variables are incomplete")
	}
	const maxAttempts = 3
	misses := 0
	var lastKinds map[string]bool
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		db, ctx, n := dreamDB(t)
		m, err := (einomodel.Factory{}).New(ctx, einoadapter.ChatModelConfig{ModelAlias: "dream-test", Model: &aimodel.ResolvedModel{ModelType: aimodel.ModelTypeChat, Protocol: cfg.protocol, BaseURL: cfg.baseURL, Credential: cfg.apiKey, RemoteModelID: cfg.model, Capabilities: aimodel.Capabilities{Features: []aimodel.Feature{aimodel.FeatureStructuredOutput}, StructuredOutputStrategies: []aimodel.StructuredOutputStrategy{aimodel.StructuredOutputResponseOnlyFunction}}}})
		if err != nil {
			t.Fatal("live model unavailable")
		}
		g := &dreamGenerator{live: m}
		svc := memory.NewMemoryConsolidationService(db, g)
		start := time.Now()
		if err := svc.Consolidate(ctx, n.UserID); err != nil {
			misses++
			lastErr = err
			continue
		}
		if err := svc.Consolidate(ctx, n.UserID); err != nil || g.calls != 1 {
			t.Fatal("unchanged replay")
		}
		rows, err := svc.Results(ctx, n)
		if err != nil {
			t.Fatal(err)
		}
		kinds := map[string]bool{}
		for _, r := range rows {
			if len(r.Sources) > 0 && strings.Contains(r.Title+r.Summary, "导入") {
				kinds[r.Kind] = true
			}
		}
		usage, _ := json.Marshal(g.usage)
		t.Logf("dream attempt=%d calls=%d elapsed=%s notes=%d kinds=%v usage=%s", attempt, g.calls, time.Since(start), len(rows), kinds, usage)
		if kinds["topic"] && kinds["stage"] && kinds["success"] && kinds["failure"] {
			t.Logf("dream miss-rate=%d/%d", misses, attempt)
			return
		}
		misses++
		lastKinds = kinds
	}
	if lastErr != nil {
		t.Fatalf("dream consolidation did not produce a valid plan after %d attempts (miss-rate=%d/%d): %v", maxAttempts, misses, maxAttempts, lastErr)
	}
	t.Fatalf("ordinary outcome language did not produce grounded topic, stage and experience kinds after %d attempts (miss-rate=%d/%d): %v", maxAttempts, misses, maxAttempts, lastKinds)
}

type dreamQueue struct{ jobs []job.EnqueueInput }

func (q *dreamQueue) Enqueue(_ context.Context, input job.EnqueueInput) (*job.Run, error) {
	q.jobs = append(q.jobs, input)
	return &job.Run{}, nil
}

func dreamRuntime(t *testing.T, db *gorm.DB, g *dreamGenerator) (outbox.Handler, job.Handler, *dreamQueue) {
	t.Helper()
	q := &dreamQueue{}
	a := &app.App{Jobs: &job.Runtime{Registry: job.NewRegistry(), Enqueuer: q, Enabled: true}, Outbox: &outbox.Runtime{Definitions: outbox.NewDefinitionRegistry(), Handlers: outbox.NewHandlerRegistry()}}
	svc := memory.NewMemoryConsolidationService(db, g)
	if err := memory.RegisterMemoryGovernance(a, nil, svc); err != nil {
		t.Fatal(err)
	}
	consumer, ok := a.Outbox.Handlers.Get("ai.enqueue_memory_dream")
	if !ok {
		t.Fatal("missing outbox consumer")
	}
	worker, ok := a.Jobs.Registry.Handler(memory.MemoryConsolidationJobType)
	if !ok {
		t.Fatal("missing worker")
	}
	return consumer, worker, q
}

func TestMemoryDreamSchedule(t *testing.T) {
	consumer, _, q := dreamRuntime(t, nil, &dreamGenerator{})
	e := outbox.Envelope{ID: "event-1", TenantID: "t", ActorID: "u", Realm: auth.RealmTenant, EventType: memory.MemoryItemChangedEvent, Payload: json.RawMessage(`{"user_id":"u","summary":"private-sentinel"}`)}
	for i := 0; i < 2; i++ {
		if err := consumer.Handle(context.Background(), e); err != nil {
			t.Fatal(err)
		}
	}
	if len(q.jobs) != 6 {
		t.Fatalf("schedule count %d", len(q.jobs))
	}
	for i, trigger := range []string{"threshold", "idle", "deep"} {
		in := q.jobs[i]
		raw, _ := json.Marshal(in.Payload)
		if in.Type != memory.MemoryConsolidationJobType || in.IdempotencyKey != q.jobs[i+3].IdempotencyKey || !strings.Contains(string(raw), trigger) || strings.Contains(string(raw), "private-sentinel") {
			t.Fatal("unexpected scheduled payload or replay key")
		}
	}
	if q.jobs[0].ProcessIn != 0 || q.jobs[1].ProcessIn < 30*time.Second || q.jobs[1].ProcessIn > 5*time.Minute || q.jobs[2].ProcessIn <= 0 || q.jobs[2].ProcessIn > 24*time.Hour {
		t.Fatal("unbounded dream window")
	}
	e.ActorID = "wrong"
	if err := consumer.Handle(context.Background(), e); err != nil || len(q.jobs) != 6 {
		t.Fatal("cross-user scheduling")
	}
}

func TestMemoryProjectionRebuildsAfterRunTerminal(t *testing.T) {
	q := &dreamQueue{}
	a := &app.App{Jobs: &job.Runtime{Registry: job.NewRegistry(), Enqueuer: q, Enabled: true}, Outbox: &outbox.Runtime{Definitions: outbox.NewDefinitionRegistry(), Handlers: outbox.NewHandlerRegistry()}}
	if err := memory.RegisterMemoryGovernance(a, nil, nil); err != nil {
		t.Fatal(err)
	}
	consumer, ok := a.Outbox.Handlers.Get("ai.enqueue_memory_projection")
	if !ok {
		t.Fatal("missing projection consumer")
	}
	ctx := context.Background()
	terminal := outbox.Envelope{ID: "ev-term", TenantID: "t", ActorID: "u", Realm: auth.RealmTenant, EventType: aiagentruntime.EventRunTerminal, AggregateType: "ai_agent_run", AggregateID: "run-1", Payload: json.RawMessage(`{"run_id":"run-1","status":"completed"}`)}
	if err := consumer.Handle(ctx, terminal); err != nil || len(q.jobs) != 1 {
		t.Fatalf("completed run must rebuild projection: %d %v", len(q.jobs), err)
	}
	if q.jobs[0].Type != memory.MemoryProjectionJobType {
		t.Fatalf("unexpected job type %s", q.jobs[0].Type)
	}
	raw, _ := json.Marshal(q.jobs[0].Payload)
	if !strings.Contains(string(raw), `"u"`) {
		t.Fatalf("projection payload must carry the run owner: %s", raw)
	}
	terminal.ID = "ev-failed"
	terminal.Payload = json.RawMessage(`{"run_id":"run-1","status":"failed"}`)
	if err := consumer.Handle(ctx, terminal); err != nil || len(q.jobs) != 1 {
		t.Fatalf("failed run must not rebuild projection: %d %v", len(q.jobs), err)
	}
	evidence := outbox.Envelope{ID: "ev-evidence", TenantID: "t", ActorID: "u", Realm: auth.RealmTenant, EventType: memory.MemoryItemChangedEvent, AggregateType: "ai_memory_evidence", Payload: json.RawMessage(`{"user_id":"u","item_id":"i"}`)}
	if err := consumer.Handle(ctx, evidence); err != nil || len(q.jobs) != 1 {
		t.Fatalf("evidence aggregate must not double-enqueue projection: %d %v", len(q.jobs), err)
	}
	changed := outbox.Envelope{ID: "ev-changed", TenantID: "t", ActorID: "u", Realm: auth.RealmTenant, EventType: memory.MemoryItemChangedEvent, AggregateType: "ai_memory_item", Payload: json.RawMessage(`{"user_id":"u","item_id":"i"}`)}
	if err := consumer.Handle(ctx, changed); err != nil || len(q.jobs) != 2 {
		t.Fatalf("item change must keep enqueueing projection: %d %v", len(q.jobs), err)
	}
}

func TestMemoryDreamJobPostgres(t *testing.T) {
	db, ctx, n := dreamDB(t)
	body, err := os.ReadFile("testdata/memory/dream.json")
	if err != nil {
		t.Fatal(err)
	}
	g := &dreamGenerator{output: string(body)}
	consumer, worker, q := dreamRuntime(t, db, g)
	e := outbox.Envelope{ID: "change", TenantID: "t", ActorID: "u", Realm: auth.RealmTenant, EventType: memory.MemoryItemChangedEvent, Payload: json.RawMessage(`{"user_id":"u","item_id":"item-1"}`)}
	if err := consumer.Handle(ctx, e); err != nil || len(q.jobs) != 3 {
		t.Fatalf("outbox scheduling: %v", err)
	}
	run := func(i int) error {
		raw, _ := json.Marshal(q.jobs[i].Payload)
		return worker.Handle(ctx, job.Envelope{}, raw, testTaskReporter{})
	}
	// The event-driven wake consolidates any pending change immediately;
	// idle finds nothing left, deep keeps its own acknowledged stream.
	if run(0) != nil || g.calls != 1 {
		t.Fatalf("event trigger calls=%d", g.calls)
	}
	if run(1) != nil || g.calls != 1 {
		t.Fatal("idle redelivery reprocessed")
	}
	if run(2) != nil || g.calls != 2 {
		t.Fatalf("deep first pass calls=%d", g.calls)
	}
	if run(2) != nil || g.calls != 2 {
		t.Fatal("deep redelivery reprocessed")
	}
	// Both cursors must be invalidated on evidence reinforcement without a
	// change to the item revision.
	if err := db.Exec("UPDATE ai_memory_evidence SET source_revision=source_revision+1 WHERE item_id='item-1'").Error; err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.Raw("SELECT count(*) FROM ai_memory_dream_cursors WHERE item_id='item-1'").Scan(&count).Error; err != nil || count != 0 {
		t.Fatal("stale cursors")
	}
	g.output = `{"operations":[{"operation":"summary","kind":"topic","title":"导入检查","summary":"整批导入超时。","sources":[1]},{"operation":"summary","kind":"stage","title":"首次检查","summary":"已记录首次失败。","sources":[1]}]}`
	g.before = func() error {
		return db.Exec("UPDATE ai_memory_coordination SET expires_at=now()-interval '1 second' WHERE key='lease:dream'").Error
	}
	if err := run(0); err == nil {
		t.Fatal("expired lease committed")
	}
	g.before = nil
	if err := run(0); err != nil || g.calls != 4 {
		t.Fatalf("lease recovery calls=%d err=%v", g.calls, err)
	}
	svc := memory.NewMemoryConsolidationService(db, g)
	if err := db.Exec("INSERT INTO user_setting_values VALUES('t','u','profile.runtime_preferences','{\"auto_memory_enabled\":false}')").Error; err != nil {
		t.Fatal(err)
	}
	if err := run(2); err != nil || g.calls != 4 {
		t.Fatal("disabled dream invoked")
	}
	if _, err := svc.Results(ctx, n); !errors.Is(err, aimemory.ErrUnauthorized) {
		t.Fatal("disabled read")
	}
}

func TestMemoryDreamAdapter(t *testing.T) {
	backend := &readFixture{}
	calls := 0
	cfg := einoadapter.NativeMemoryConfig{Namespace: aimemory.Namespace{TenantID: "t", UserID: "u"}, SessionID: "s", Backend: backend, Store: backend}
	body, err := einoadapter.RunDreamPlan(context.Background(), cfg, func(_ context.Context, instructions string) (string, error) {
		calls++
		if !strings.Contains(instructions, "/ainp-memory/") {
			return "", errors.New("missing Eino Dream namespace")
		}
		return "structured plan", nil
	})
	if err != nil || calls != 1 || body != "structured plan" {
		t.Fatalf("native Dream: %v calls=%d", err, calls)
	}
}

func TestMemoryDreamProjectPostgres(t *testing.T) {
	db, ctx, n := dreamDB(t)
	exec := func(q string) {
		t.Helper()
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO ai_memory_project_grants(tenant_id,user_id,project_id) VALUES('t','u','p');
 UPDATE ai_conversations SET memory_project_id='p';
 UPDATE ai_memory_items SET agent_id='a',project_id='p'`)
	body, err := os.ReadFile("testdata/memory/dream.json")
	if err != nil {
		t.Fatal(err)
	}
	g := &dreamGenerator{output: string(body)}
	s := memory.NewMemoryConsolidationService(db, g)
	g.before = func() error { return db.Exec("UPDATE ai_memory_project_grants SET revoked_at=now()").Error }
	if err := s.Consolidate(ctx, "u"); !errors.Is(err, aimemory.ErrRevisionConflict) {
		t.Fatalf("in-flight project revocation %v", err)
	}
	if err := s.Consolidate(ctx, "u"); err != nil || g.calls != 1 {
		t.Fatal("model call after revocation")
	}
	// Simulate recovery of an expired crashed worker's lease.
	exec("UPDATE ai_memory_coordination SET expires_at=now()-interval '1 second'; UPDATE ai_memory_project_grants SET revoked_at=NULL")
	g.before = nil
	if err := s.Consolidate(ctx, "u"); err != nil {
		t.Fatal(err)
	}
	if rows, err := s.Results(ctx, n); err != nil || len(rows) > 0 {
		t.Fatal("private facts in global profile")
	}
	agent, project := "a", "p"
	n.AgentID = &agent
	n.ProjectID = &project
	if rows, err := s.Results(ctx, n); err != nil || len(rows) != 7 {
		t.Fatalf("project result: %d %v", len(rows), err)
	}
	exec("UPDATE ai_memory_project_grants SET revoked_at=now()")
	if _, err := s.Results(ctx, n); !errors.Is(err, aimemory.ErrUnauthorized) {
		t.Fatal("project grant bypass")
	}
}

func TestMemoryDreamPreferenceCorrectionPostgres(t *testing.T) {
	db, ctx, n := dreamDB(t)
	body, err := os.ReadFile("testdata/memory/dream.json")
	if err != nil {
		t.Fatal(err)
	}
	g := &dreamGenerator{output: string(body)}
	svc := memory.NewMemoryConsolidationService(db, g)
	if err := svc.Consolidate(ctx, n.UserID); err != nil {
		t.Fatal(err)
	}
	exec := func(q string) {
		t.Helper()
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	// A preference reinforcement bumps the item revision; it is the only
	// changed source in the next batch (superseded items never enter the
	// dream source view).
	exec("UPDATE ai_memory_items SET revision=revision+1 WHERE id='item-3'")
	g.output = `{"operations":[{"operation":"summary","kind":"preference","title":"进度看板","summary":"汇报导入进度时用看板。","sources":[1]}]}`
	if err := svc.Consolidate(ctx, n.UserID); err != nil {
		t.Fatalf("preference-only plan rejected: %v", err)
	}
	var count int
	if err := db.Raw("SELECT count(*) FROM ai_memory_dream_cursors WHERE item_id='item-3' AND item_revision=2").Scan(&count).Error; err != nil || count != 1 {
		t.Fatalf("correction cursor not acknowledged: %d %v", count, err)
	}
	calls := g.calls
	if err := svc.Consolidate(ctx, n.UserID); err != nil || g.calls != calls {
		t.Fatalf("unchanged replay: %v calls=%d", err, g.calls)
	}
	// An empty plan is accepted: the model judged nothing worth noting, and
	// the correction cursor is acknowledged without a note.
	exec("UPDATE ai_memory_items SET revision=revision+1 WHERE id='item-3'")
	g.output = `{"operations":[]}`
	if err := svc.Consolidate(ctx, n.UserID); err != nil {
		t.Fatalf("empty plan rejected: %v", err)
	}
	var acked int
	if err := db.Raw("SELECT count(*) FROM ai_memory_dream_cursors WHERE item_id='item-3' AND item_revision=3").Scan(&acked).Error; err != nil || acked != 1 {
		t.Fatalf("empty plan cursor not acknowledged: %d %v", acked, err)
	}
	// Topic/stage coverage is prompt guidance now, not a hard plan contract.
	exec("UPDATE ai_memory_items SET revision=revision+1 WHERE id='item-1'")
	g.output = `{"operations":[{"operation":"summary","kind":"stage","title":"导入","summary":"整批导入超时。","sources":[1]}]}`
	if err := svc.Consolidate(ctx, n.UserID); err != nil {
		t.Fatalf("stage-only plan rejected: %v", err)
	}
	// Plan parse failures are retryable, never a permanent queue block.
	exec("UPDATE ai_memory_items SET revision=revision+1 WHERE id='item-1'")
	exec("UPDATE ai_memory_evidence SET created_at=created_at-interval '10 minutes'")
	g.output = `{"operations":[`
	_, worker, _ := dreamRuntime(t, db, g)
	raw, _ := json.Marshal(map[string]string{"user_id": n.UserID, "trigger": "idle"})
	err = worker.Handle(ctx, job.Envelope{}, raw, testTaskReporter{})
	if err == nil || !job.IsRetryable(err) {
		t.Fatalf("malformed plan must be retryable: %v", err)
	}
	if category, _, _ := job.ErrorFacts(err); category != "dream_plan" {
		t.Fatalf("category %q", category)
	}
}

func TestMemoryDreamDayProfilePostgres(t *testing.T) {
	db, ctx, _ := dreamDB(t)
	if err := db.AutoMigrate(&memory.MemoryDaySummary{}, &memory.MemoryCurrentProfile{}, &memory.MemoryProjection{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE ai_memory_items SET attribute_key='progress_display',attribute_value='看板' WHERE id='item-3'").Error; err != nil {
		t.Fatal(err)
	}
	projection := memory.NewMemoryProjectionService(db)
	if err := projection.Rebuild(ctx, "u"); err != nil {
		t.Fatal(err)
	}
	var day string
	if err := db.Raw(`SELECT summary FROM ai_memory_day_summaries WHERE tenant_id='t' AND user_id='u' AND date_group='unknown'`).Scan(&day).Error; err != nil || !strings.Contains(day, "表头") || strings.Contains(day, "private-sentinel") {
		t.Fatalf("day contents or grouping invalid %v", err)
	}
	var count int
	if err := db.Raw(`SELECT count(*) FROM ai_memory_current_profiles WHERE tenant_id='t' AND user_id='u' AND profile_json->'preferences'->>'progress_display'='看板' AND jsonb_array_length(source_items_json)=3`).Scan(&count).Error; err != nil || count != 1 {
		t.Fatal("profile not grounded")
	}
}

type scriptedDreamGenerator struct {
	outputs []string
	calls   int
}

func (g *scriptedDreamGenerator) Generate(_ context.Context, _ aimodelruntime.GenerateRequest) (any, error) {
	text := g.outputs[min(g.calls, len(g.outputs)-1)]
	g.calls++
	return aimodelruntime.GenerateResponse{FinishReason: aimodelruntime.FinishCompleted, Output: []aimodelruntime.OutputItem{{Type: aimodelruntime.PartOutputText, Text: text}}}, nil
}

// Hallucinated ordinals, unknown kinds and under-grounded duplicate pairs
// skip individually; the remaining operations still commit.
func TestMemoryDreamLenientApplyPostgres(t *testing.T) {
	db, ctx, n := dreamDB(t)
	g := &dreamGenerator{output: `{"operations":[
		{"operation":"summary","kind":"topic","title":"库存导入","summary":"先校验表头，再分批导入。","sources":[1,2]},
		{"operation":"summary","kind":"stage","title":"幻觉来源","summary":"编号越界。","sources":[0,99]},
		{"operation":"summary","kind":"bogus","title":"非法类型","summary":"非法类型。","sources":[1]},
		{"operation":"duplicate","kind":"topic","title":"重复","summary":"缺少两份事实。","sources":[1,99]},
		{"operation":"summary","kind":"stage","title":"试运行","summary":"全量导入失败后分批校验。","sources":[1]}]}`}
	svc := memory.NewMemoryConsolidationService(db, g)
	if err := svc.Consolidate(ctx, n.UserID); err != nil {
		t.Fatalf("lenient apply rejected the plan: %v", err)
	}
	var notes int64
	if err := db.Raw(`SELECT count(*) FROM ai_memory_dream_notes`).Scan(&notes).Error; err != nil || notes != 2 {
		t.Fatalf("skipped operations leaked or good operations lost: %d %v", notes, err)
	}
	rows, err := svc.Results(ctx, n)
	if err != nil || len(rows) != 2 {
		t.Fatalf("results=%d err=%v", len(rows), err)
	}
}

// A malformed plan at the queue head skips its batch only; later groups
// still commit, and the failed batch stays unacknowledged for the next wake.
func TestMemoryDreamQueueFaultTolerancePostgres(t *testing.T) {
	db, ctx, n := dreamDB(t)
	if err := db.Exec(`UPDATE ai_memory_items SET policy_json=policy_json||'{"experience_ttl_days":7}'::jsonb WHERE id='item-1'`).Error; err != nil {
		t.Fatal(err)
	}
	g := &scriptedDreamGenerator{outputs: []string{
		`{"operations":[`,
		`{"operations":[{"operation":"summary","kind":"topic","title":"导入","summary":"分批导入。","sources":[1,2]},{"operation":"summary","kind":"stage","title":"过程","summary":"过程。","sources":[1]}]}`,
	}}
	svc := memory.NewMemoryConsolidationService(db, g)
	err := svc.Consolidate(ctx, n.UserID)
	if err == nil || g.calls != 2 {
		t.Fatalf("queue head blocked the tail: calls=%d err=%v", g.calls, err)
	}
	var notes, headCursors, tailCursors int64
	db.Raw(`SELECT count(*) FROM ai_memory_dream_notes`).Scan(&notes)
	db.Raw(`SELECT count(*) FROM ai_memory_dream_cursors WHERE item_id='item-1'`).Scan(&headCursors)
	db.Raw(`SELECT count(*) FROM ai_memory_dream_cursors WHERE item_id IN ('item-2','item-3')`).Scan(&tailCursors)
	if notes != 2 || headCursors != 0 || tailCursors != 2 {
		t.Fatalf("notes=%d head=%d tail=%d", notes, headCursors, tailCursors)
	}
	// The failed batch retries on the next wake and then acknowledges.
	retry := memory.NewMemoryConsolidationService(db, &dreamGenerator{output: `{"operations":[{"operation":"summary","kind":"stage","title":"超时","summary":"整批导入超时。","sources":[1]}]}`})
	if err := retry.Consolidate(ctx, n.UserID); err != nil {
		t.Fatalf("failed batch did not recover: %v", err)
	}
	db.Raw(`SELECT count(*) FROM ai_memory_dream_cursors WHERE item_id='item-1'`).Scan(&headCursors)
	if headCursors != 1 {
		t.Fatalf("recovered batch cursor=%d", headCursors)
	}
}

// Frozen snapshots carrying fields removed by later policy versions must
// still load their traces and facts instead of silently dropping them.
func TestMemoryLegacySnapshotLoadsPostgres(t *testing.T) {
	db, ctx, _ := dreamSchema(t)
	insertImportTrajectory(t, db, "run-task", "conv-task", false)
	insertFeedbackFact(t, db, "fb-1", "run-fb", "conv-fb", "这次分批导入顺利完成")
	exec := traceExec(t, db)
	legacy := `{"write_approval_mode":"always","auto_save_low_sensitive":false,"retired_review_flag":true}`
	exec(`UPDATE ai_agent_versions SET memory_policy=memory_policy||?::jsonb WHERE id='v'`, legacy)
	exec(`UPDATE ai_memory_items SET policy_json=policy_json||?::jsonb WHERE id='fb-1'`, legacy)
	n := aimemory.Namespace{TenantID: "t", UserID: "u", AgentID: tracePtr("a")}
	g := &traceGenerator{output: `{"operations":[
		{"operation":"summary","kind":"topic","title":"库存导入","summary":"跨会话关注分批导入","sources":[1]},
		{"operation":"summary","kind":"stage","title":"导入过程","summary":"超时后分批完成","sources":[2]},
		{"operation":"summary","kind":"success","title":"分批导入","summary":"用户确认分批导入顺利完成","sources":[1,2]}]}`}
	svc := memory.NewMemoryConsolidationService(db, g)
	if err := svc.Consolidate(ctx, "u"); err != nil || g.calls != 1 {
		t.Fatalf("legacy snapshot dropped sources: calls=%d err=%v", g.calls, err)
	}
	rows, err := svc.Results(ctx, n)
	if err != nil || len(rows) != 3 {
		t.Fatalf("legacy snapshot results=%d err=%v", len(rows), err)
	}
}
