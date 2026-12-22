package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/capability"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/runtimecontext"
	"github.com/yzxingtu2026/ainp/platform/framework/status"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/system"
	"github.com/yzxingtu2026/ainp/platform/modules/system/model"
)

type recallEmbedding struct{ fail bool }

func (e recallEmbedding) Embed(_ context.Context, r aimodelruntime.EmbeddingRequest) (*aimodelruntime.EmbeddingResponse, error) {
	if e.fail {
		return nil, fmt.Errorf("embedding unavailable")
	}
	vectors := make([]aimodelruntime.EmbeddingVector, len(r.Inputs))
	for i, input := range r.Inputs {
		vectors[i] = aimodelruntime.EmbeddingVector{ID: input.ID, Index: i, Vector: []float32{1, 0}}
	}
	return &aimodelruntime.EmbeddingResponse{Model: aimodelruntime.ModelSummary{DeploymentID: "dep-memory"}, Vectors: vectors, Dimensions: 2}, nil
}

func TestMemoryHybridRecallHardFiltersAndDegrades(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	admin, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "ainp_memory_recall_" + uuid.NewString()[:8]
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
	for _, m := range []string{"0106_native_memory.sql", "0107_autonomous_memory.sql", "0109_memory_dream.sql", "0110_memory_controls.sql", "0111_memory_retirement.sql"} {
		applyTestMigration(t, db, m)
	}
	migration, err := os.ReadFile("../migrations/0035_memory_hybrid_recall.sql")
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Exec(string(migration)).Error; err != nil {
		t.Fatal(err)
	}
	if err = db.Create(&tenant.Tenant{ID: "tenant-a", Name: "A", Status: status.ActivationEnabled}).Error; err != nil {
		t.Fatal(err)
	}
	if err = db.Create(&tenant.Tenant{ID: "tenant-b", Name: "B", Status: status.ActivationEnabled}).Error; err != nil {
		t.Fatal(err)
	}
	for _, u := range []model.TenantAccount{{ID: "user-a", TenantID: "tenant-a", Username: "alice", PasswordHash: "x", Status: status.ActivationEnabled}, {ID: "user-b", TenantID: "tenant-a", Username: "bob", PasswordHash: "x", Status: status.ActivationEnabled}} {
		if err = db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err = db.Create(&model.TenantAccount{ID: "user-c", TenantID: "tenant-b", Username: "carol", PasswordHash: "x", Status: status.ActivationEnabled}).Error; err != nil {
		t.Fatal(err)
	}
	if err = db.Exec(`INSERT INTO ai_agents(id,tenant_id,owner_user_id,code,name,description,source,visibility,status,current_version,revision) VALUES('agent-a','tenant-a','user-a','a','A','','personal','private','enabled',1,1)`).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 7, 19, 10, 0, 0, 0, time.UTC)
	day := time.Date(2026, 7, 18, 0, 0, 0, 0, time.UTC)
	future := now.Add(24 * time.Hour)
	insert := func(id, user, state, content string, local *time.Time) {
		if err := db.Exec(`INSERT INTO ai_memory_items(id,tenant_id,user_id,type,status,summary,content,confidence,sensitivity,importance,revision,occurred_timezone,local_date,date_precision,observed_at,recorded_at,policy_json,created_at,updated_at) VALUES (?,?,?,'event',?,?,?,0.9,'normal',80,1,'Asia/Shanghai',?,'exact_day',?,?, '{}'::jsonb,?,?)`, id, "tenant-a", user, state, content, content, local, now, now, now, now).Error; err != nil {
			t.Fatal(err)
		}
	}
	insert("active", "user-a", "active", "上海会议", &day)
	insert("revoked", "user-a", "revoked", "上海会议已撤销", &day)
	insert("other", "user-b", "active", "上海会议他人", &day)
	insert("future", "user-a", "active", "上海会议未来", nil)
	for _, row := range []struct {
		id, state string
		local     time.Time
	}{{"expired-a", "expired", day}, {"expired-b", "expired", day}, {"active-delete", "active", day.Add(-72 * time.Hour)}} {
		if err = db.Exec(`INSERT INTO ai_memory_items(id,tenant_id,user_id,type,status,summary,content,confidence,sensitivity,importance,revision,occurred_timezone,local_date,date_precision,observed_at,recorded_at,policy_json,created_at,updated_at) VALUES (?,'tenant-a','user-a','event',?,?,'并发测试',0.9,'normal',80,2,'Asia/Shanghai',?,'exact_day',?,?, '{}'::jsonb,?,?)`, row.id, row.state, row.id, row.local, now, now, now, now).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err = db.Exec(`INSERT INTO ai_memory_evidence(id,tenant_id,user_id,item_id,source_kind,citation,content_hash,source_revision,created_at) VALUES ('e-active','tenant-a','user-a','active','user_statement','sensitive citation','hash',1,?)`, now).Error; err != nil {
		t.Fatal(err)
	}
	if err = db.Exec(`INSERT INTO ai_memory_items(id,tenant_id,user_id,type,status,summary,content,confidence,sensitivity,importance,revision,occurred_timezone,local_date,date_precision,observed_at,recorded_at,policy_json,created_at,updated_at) VALUES ('tenant-b-memory','tenant-b','user-c','event','active','其他租户','其他租户',0.9,'normal',80,1,'Asia/Shanghai',?,'exact_day',?,?, '{}'::jsonb,?,?)`, day, now, now, now, now).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`UPDATE ai_memory_items SET valid_from=? WHERE id IN ('future','active-delete')`, future).Error; err != nil {
		t.Fatal(err)
	}
	vector, _ := json.Marshal([]float32{1, 0})
	if err := db.Exec(`INSERT INTO ai_memory_projections(id,tenant_id,user_id,item_id,kind,status,item_revision,content_hash,model_alias,deployment_id,dimensions,vector_json,created_at,updated_at) VALUES ('p1','tenant-a','user-a','active','vector','ready',1,'hash','default','dep-memory',2,?,?,?)`, vector, now, now).Error; err != nil {
		t.Fatal(err)
	}
	ctx := auth.WithContext(context.Background(), &auth.Context{TenantID: "tenant-a", PrincipalID: "user-a", Realm: auth.RealmTenant, Authenticated: true})
	snap, _ := runtimecontext.NewTimeSnapshot(now, "Asia/Shanghai", "user_preference")
	ctx = runtimecontext.WithTrusted(ctx, &runtimecontext.TrustedRuntimeContext{TenantID: "tenant-a", PrincipalID: "user-a", AgentID: "agent-a", RunID: "run-a", AutoMemoryEnabled: true, Time: snap})
	from := time.Date(2026, 7, 17, 16, 0, 0, 0, time.UTC)
	to := time.Date(2026, 7, 18, 16, 0, 0, 0, time.UTC)
	retriever := ai.NewMemoryRetrievalService(db, recallEmbedding{})
	result, err := retriever.Retrieve(ctx, ai.MemoryRecallRequest{Query: "上海会议", AgentID: "agent-a", DateFrom: &from, DateTo: &to, Limit: 10, MaxTokens: 1000, NormalOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 3 {
		t.Fatalf("date-range recall set: %#v", result)
	}
	ids := map[string]ai.MemoryRecallItem{}
	for _, item := range result.Items {
		ids[item.ID] = item
	}
	for _, id := range []string{"active", "revoked", "expired-a"} {
		if _, ok := ids[id]; !ok {
			t.Fatalf("status/expiry must not exclude %s: %#v", id, result)
		}
	}
	if ids["revoked"].Status != "revoked" || ids["expired-a"].Status != "expired" {
		t.Fatalf("status metadata missing: %#v", result)
	}
	for _, id := range []string{"other", "tenant-b-memory", "future", "active-delete", "expired-b"} {
		if _, ok := ids[id]; ok {
			t.Fatalf("hard filters leaked %s: %#v", id, result)
		}
	}
	degraded, err := ai.NewMemoryRetrievalService(db, recallEmbedding{fail: true}).Retrieve(ctx, ai.MemoryRecallRequest{Query: "上海会议", AgentID: "agent-a", Limit: 10, MaxTokens: 1000, NormalOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if !degraded.Degraded || degraded.DegradeReason != "embedding_provenance" || len(degraded.Items) != 3 {
		t.Fatalf("unsafe degradation: %#v", degraded)
	}
	// Self-service history has a different boundary from a runtime tool.
	ctx = auth.WithContext(context.Background(), auth.MustFromContext(ctx))
	governance := ai.NewMemoryGovernanceService(db, nil)
	management := ai.NewMemoryManagementService(db, governance, nil)
	capabilities := capability.NewRegistry()
	if err = capabilities.Register(capability.Capability{ID: "ai", Name: "AI"}); err != nil {
		t.Fatal(err)
	}
	application := &app.App{Actions: action.NewRegistry(nil, nil), Capabilities: capabilities}
	if err = ai.RegisterMemoryManagement(application, management); err != nil {
		t.Fatal(err)
	}
	detail, err := application.Actions.Invoke(ctx, ai.ActionMemoryGet, json.RawMessage(`{"id":"active"}`))
	if err != nil {
		t.Fatal(err)
	}
	detailView := detail.(ai.MemoryItemView)
	if detailView.ID != "active" || len(detailView.Evidence) != 1 || detailView.Evidence[0].Citation != "" {
		t.Fatalf("memory detail was incomplete or leaked evidence: %#v", detailView)
	}
	if _, err = application.Actions.Invoke(ctx, ai.ActionMemoryGet, json.RawMessage(`{"id":"other"}`)); errorCode(err) != errs.CodeNotFound {
		t.Fatalf("cross-user detail did not fail closed: %v", err)
	}
	if _, err = application.Actions.Invoke(ctx, ai.ActionMemoryGet, json.RawMessage(`{"id":"tenant-b-memory"}`)); errorCode(err) != errs.CodeNotFound {
		t.Fatalf("cross-tenant detail did not fail closed: %v", err)
	}
	for _, actionID := range []string{ai.ActionMemoryDelete} {
		if _, err = application.Actions.Invoke(ctx, actionID, json.RawMessage(`{"id":"active"}`)); errorCode(err) != errs.CodeValidation {
			t.Fatalf("mutation %s accepted missing revision: %v", actionID, err)
		}
	}
	staleMutations := []struct{ actionID, itemID string }{{ai.ActionMemoryDelete, "active-delete"}}
	for _, mutation := range staleMutations {
		staleCtx := auth.WithContext(context.Background(), &auth.Context{TenantID: "tenant-a", PrincipalID: "user-a", Realm: auth.RealmTenant, Authenticated: true, IdempotencyKey: "stale-" + mutation.actionID})
		input := json.RawMessage(fmt.Sprintf(`{"id":%q,"revision":1}`, mutation.itemID))
		if _, err = application.Actions.Invoke(staleCtx, mutation.actionID, input); errorCode(err) != errs.CodeConflict {
			t.Fatalf("stale revision for %s did not fail closed: %v", mutation.actionID, err)
		}
	}
	listed, err := management.List(ctx, ai.MemoryListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	listResult := listed.(ai.MemoryListResult)
	if listResult.Total != 6 {
		t.Fatalf("self list leaked or omitted rows: %#v", listed)
	}
	if _, err = management.Get(ctx, ai.MemoryGetRequest{ID: "other"}); err == nil {
		t.Fatal("cross-user detail read was allowed")
	}
	foreignMutationCtx := auth.WithContext(context.Background(), &auth.Context{TenantID: "tenant-a", PrincipalID: "user-a", Realm: auth.RealmTenant, Authenticated: true, IdempotencyKey: "foreign-delete"})
	if _, err = management.Decision(foreignMutationCtx, ai.MemoryMutationRequest{ID: "other", Revision: 1}, "revoke"); err == nil {
		t.Fatal("cross-user mutation was allowed")
	}
	correctCtx := auth.WithContext(context.Background(), &auth.Context{TenantID: "tenant-a", PrincipalID: "user-a", Realm: auth.RealmTenant, Authenticated: true, IdempotencyKey: "correct-1"})
	created, err := management.Correct(correctCtx, ai.MemoryCorrectRequest{ID: "active", Revision: 1, Summary: "上海会议已改期", Content: "上海会议已改期", LocalDate: "2026-07-18", DatePrecision: aimemory.DateExactDay})
	if err != nil {
		t.Fatal(err)
	}
	if created.(ai.MemoryItem).SupersedesItemID == nil {
		t.Fatal("correction did not preserve history")
	}
	clearCtx := auth.WithContext(context.Background(), &auth.Context{TenantID: "tenant-a", PrincipalID: "user-a", Realm: auth.RealmTenant, Authenticated: true, IdempotencyKey: "clear-1"})
	if _, err = management.Clear(clearCtx, ai.MemoryClearRequest{Scope: "all", RevisionToken: listResult.RevisionToken}); err == nil {
		t.Fatal("stale clear revision token was accepted")
	}
	refreshed, err := management.List(ctx, ai.MemoryListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = management.Clear(clearCtx, ai.MemoryClearRequest{Scope: "all", RevisionToken: refreshed.(ai.MemoryListResult).RevisionToken}); err != nil {
		t.Fatal(err)
	}
	var residue int64
	if err := db.Raw("SELECT count(*) FROM ai_memory_items WHERE user_id='user-a' AND status='deleted' AND (content<>'' OR summary<>'' OR attribute_value<>'')").Scan(&residue).Error; err != nil || residue != 0 {
		t.Fatalf("retained content count=%d err=%v", residue, err)
	}
	if err := db.Raw("SELECT count(*) FROM ai_memory_items WHERE user_id='user-b' AND status='active' AND content='上海会议他人'").Scan(&residue).Error; err != nil || residue != 1 {
		t.Fatal("clear affected another owner")
	}
	emptied, err := management.List(ctx, ai.MemoryListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if emptied.(ai.MemoryListResult).Total != 0 {
		t.Fatalf("erased tombstones remained listed: %#v", emptied)
	}
	ctx = runtimecontext.WithTrusted(ctx, &runtimecontext.TrustedRuntimeContext{TenantID: "tenant-a", PrincipalID: "user-a", AgentID: "agent-a", RunID: "run-a", AutoMemoryEnabled: true, Time: snap})
	afterClear, err := retriever.Retrieve(ctx, ai.MemoryRecallRequest{Query: "上海会议", AgentID: "agent-a", Limit: 10, MaxTokens: 1000, NormalOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(afterClear.Items) != 0 {
		t.Fatalf("cleared memory remained recallable: %#v", afterClear)
	}
	applyTestMigration(t, db, "0108_memory_read.sql")
	exec := func(sql string, args ...any) {
		t.Helper()
		if err := db.Exec(sql, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO ai_memory_items(id,tenant_id,user_id,type,status,summary,content,confidence,sensitivity,importance,revision,date_precision,observed_at,recorded_at,policy_json,created_at,updated_at)
 SELECT 'popular-'||g,'tenant-a','user-a','event','active','热门记录','库存流水'||g,1,'normal',100,1,'unknown',now(),now(),'{}',now(),now() FROM generate_series(1,610) g`)
	insert("old", "user-a", "active", "青鸟计划开会确定使用蓝色方案", &day)
	exec(`UPDATE ai_memory_items SET importance=1,confidence=0.1,recorded_at=recorded_at-interval '3 years' WHERE id='old'`)
	last := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	insert("month", "user-a", "active", "展台布置", &last)
	insert("hidden", "user-a", "active", "青鸟计划开会", &day)
	exec(`UPDATE ai_memory_items SET forgotten_at=now() WHERE id='hidden'`)
	insert("expired", "user-a", "active", "青鸟计划开会", &day)
	exec(`UPDATE ai_memory_items SET expires_at=? WHERE id='expired'`, now)
	insert("sensitive", "user-a", "active", "青鸟计划开会", &day)
	exec(`UPDATE ai_memory_items SET sensitivity='sensitive' WHERE id='sensitive'`)
	insert("other-agent", "user-a", "active", "青鸟计划开会", &day)
	exec(`UPDATE ai_memory_items SET agent_id='other-agent' WHERE id='other-agent'`)
	insert("obs", "user-a", "observing", "青鸟计划开会观察中", &day)
	check := func(e aimodelruntime.EmbeddingRuntime, q, want string) ai.MemoryRecallResponse {
		t.Helper()
		got, err := ai.NewMemoryRetrievalService(db, e).Retrieve(ctx, ai.MemoryRecallRequest{Query: q, AgentID: "agent-a", Limit: 5})
		if err != nil {
			t.Fatal(err)
		}
		if want == "" && len(got.Items) != 0 || want != "" && (len(got.Items) != 1 || got.Items[0].ID != want) {
			t.Fatalf("query %s wanted %q, returned %d", q, want, len(got.Items))
		}
		return got
	}
	checkSet := func(q string, want ...string) ai.MemoryRecallResponse {
		t.Helper()
		got, err := ai.NewMemoryRetrievalService(db, nil).Retrieve(ctx, ai.MemoryRecallRequest{Query: q, AgentID: "agent-a", Limit: 5})
		if err != nil {
			t.Fatal(err)
		}
		ids := map[string]bool{}
		for _, item := range got.Items {
			ids[item.ID] = true
		}
		for _, id := range want {
			if !ids[id] {
				t.Fatalf("query %s missing %s: %+v", q, id, got.Items)
			}
		}
		for _, item := range got.Items {
			if item.ID == "expired" && !item.Expired {
				t.Fatalf("expired item not marked: %+v", item)
			}
			if item.ID == "obs" && item.Status != "observing" {
				t.Fatalf("observing item not marked: %+v", item)
			}
			if item.ID == "hidden" || item.ID == "sensitive" || item.ID == "other-agent" {
				t.Fatalf("governed item recalled: %+v", item)
			}
		}
		return got
	}
	checkSet("青鸟计划", "old", "expired", "obs")
	checkSet("开会", "old", "expired")
	checkSet("昨天", "old", "expired", "obs")
	check(nil, "上月", "month")
	check(nil, "天文望远镜", "")
	exec(`INSERT INTO ai_memory_projections(id,tenant_id,user_id,item_id,kind,status,item_revision,content_hash,model_alias,deployment_id,dimensions,vector_json,created_at,updated_at)
 SELECT 'semantic',tenant_id,user_id,id,'vector','ready',revision,encode(sha256(convert_to(summary||chr(10)||content,'UTF8')),'hex'),'default','semantic-dep',2,'[1,0]',now(),now() FROM ai_memory_items WHERE id='old'`)
	embed := semanticEmbedding{"default", "semantic-dep"}
	if got := check(embed, "向量独有命中", "old"); got.Degraded {
		t.Fatalf("valid vector degraded: %s", got.DegradeReason)
	}
	for _, bad := range []semanticEmbedding{{"stale", "semantic-dep"}, {"default", "wrong"}} {
		if got := check(bad, "向量独有命中", ""); !got.Degraded || got.DegradeReason != "embedding_provenance" {
			t.Fatal("provenance mismatch not diagnosed")
		}
	}
	exec(`UPDATE ai_memory_projections SET item_revision=99 WHERE id='semantic'`)
	check(embed, "向量独有命中", "")
	exec(`UPDATE ai_memory_projections SET item_revision=1,dimensions=3 WHERE id='semantic'`)
	check(embed, "向量独有命中", "")
	applyTestMigration(t, db, "down/0108_memory_read.sql")
	checkSet("青鸟计划", "old", "expired", "obs")

}

type semanticEmbedding struct{ alias, deployment string }

func (e semanticEmbedding) Embed(_ context.Context, r aimodelruntime.EmbeddingRequest) (*aimodelruntime.EmbeddingResponse, error) {
	if r.ModelAlias != "default" || r.Dimensions == nil || *r.Dimensions != 2 || r.Purpose != aimodelruntime.EmbeddingPurposeMemory || r.Preprocessing != aimodelruntime.EmbeddingPreprocessingCosineNorm {
		return nil, fmt.Errorf("wrong memory embedding request")
	}
	return &aimodelruntime.EmbeddingResponse{Model: aimodelruntime.ModelSummary{Alias: e.alias, DeploymentID: e.deployment}, Dimensions: 2, Vectors: []aimodelruntime.EmbeddingVector{{ID: "query", Vector: []float32{1, 0}}}}, nil
}
