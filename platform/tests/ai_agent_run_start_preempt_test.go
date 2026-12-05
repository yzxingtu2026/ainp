package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/pagecontext"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
)

func TestAgentRunStartPreemptionIsAtomicPostgres(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	for _, tc := range []struct {
		name          string
		pageContext   bool
		rejectInsert  bool
		wantStartFail bool
	}{
		{name: "successful preemption"},
		{name: "page context resolution rejected", pageContext: true, wantStartFail: true},
		{name: "new run insert rejected", rejectInsert: true, wantStartFail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			admin, err := database.Open(dsn)
			if err != nil {
				t.Fatal(err)
			}
			schema := "ainp_start_preempt_" + strings.ReplaceAll(uuid.NewString(), "-", "")
			if err := admin.Exec(fmt.Sprintf(`CREATE SCHEMA %q`, schema)).Error; err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = admin.Exec(fmt.Sprintf(`DROP SCHEMA %q CASCADE`, schema)).Error })
			db, err := database.Open(dsn + " search_path=" + schema)
			if err != nil {
				t.Fatal(err)
			}
			if err := ai.AutoMigrate(db); err != nil {
				t.Fatal(err)
			}
			fixtureDB, err := tenantdata.MigrationDB(db)
			if err != nil {
				t.Fatal(err)
			}
			conversation := ai.Conversation{ID: "conversation-a", TenantID: "tenant-a", OwnerUserID: "user-a", Title: "Preemption", AgentID: "agent-a", AgentVersionID: "version-a", Purpose: ai.ConversationPurposeWorkspace, Visibility: "private", Status: "active", Revision: 1}
			trigger := ai.ConversationMessage{ID: "message-a", TenantID: "tenant-a", ConversationID: conversation.ID, Role: "user", Status: "committed", Sequence: 1, Content: json.RawMessage(`[]`), IdempotencyKey: "message-a"}
			old := ai.AgentRun{ID: "old-run", TenantID: "tenant-a", UserID: "user-a", ConversationID: conversation.ID, ConversationRevision: 1, TriggerMessageID: trigger.ID, AgentVersionID: "version-a", Status: "queued", BudgetJSON: json.RawMessage(`{}`), IdempotencyKey: "old-run", Revision: 1}
			if err := fixtureDB.Create(&conversation).Error; err != nil {
				t.Fatal(err)
			}
			if err := fixtureDB.Exec(`INSERT INTO ai_messages
				(id, tenant_id, conversation_id, role, status, sequence, content, idempotency_key)
				VALUES (?, ?, ?, ?, ?, ?, ?::jsonb, ?)`, trigger.ID, trigger.TenantID, trigger.ConversationID,
				trigger.Role, trigger.Status, trigger.Sequence, string(trigger.Content), trigger.IdempotencyKey).Error; err != nil {
				t.Fatal(err)
			}
			if err := fixtureDB.Exec(`INSERT INTO ai_agent_runs
				(id, tenant_id, user_id, conversation_id, conversation_revision, trigger_message_id,
				 agent_version_id, auth_version, status, budget_json, idempotency_key, revision)
				VALUES (?, ?, ?, ?, ?, ?, ?, 1, ?, ?::jsonb, ?, ?)`, old.ID, old.TenantID, old.UserID,
				old.ConversationID, old.ConversationRevision, old.TriggerMessageID, old.AgentVersionID,
				old.Status, string(old.BudgetJSON), old.IdempotencyKey, old.Revision).Error; err != nil {
				t.Fatal(err)
			}
			if tc.rejectInsert {
				if err := fixtureDB.Exec(`ALTER TABLE ai_agent_runs ADD CONSTRAINT ck_reject_new_run CHECK (idempotency_key <> 'new-run')`).Error; err != nil {
					t.Fatal(err)
				}
			}
			ctx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, TenantID: "tenant-a", PrincipalID: "user-a", Realm: auth.RealmTenant, IdempotencyKey: "new-run"})
			service := ai.NewAgentRuntimeService(db, ai.NewConversationService(db, nil), nil, nil, nil, nil, nil, nil)
			request := ai.AgentRunStartRequest{ConversationID: conversation.ID, TriggerMessageID: trigger.ID}
			if tc.pageContext {
				request.PageContext = &pagecontext.Envelope{SchemaVersion: pagecontext.SchemaVersion, PageType: "demo.orders", RouteName: "demo_orders", Mode: "list"}
			}
			result, startErr := service.Start(ctx, request)
			if (startErr != nil) != tc.wantStartFail {
				t.Fatalf("Start error=%v, want failure=%v", startErr, tc.wantStartFail)
			}
			if !tc.wantStartFail {
				newRun, ok := result.(ai.AgentRun)
				if !ok || newRun.Status != "queued" || newRun.ID == old.ID {
					t.Fatalf("new run=%#v", result)
				}
			}
			tdb, err := tenantdata.TenantDB(ctx, db)
			if err != nil {
				t.Fatal(err)
			}
			runs, err := tenantdata.TenantRaw[ai.AgentRun](tdb, `SELECT * FROM ai_agent_runs WHERE tenant_id=? AND conversation_id=? ORDER BY id`, conversation.ID)
			if err != nil {
				t.Fatal(err)
			}
			var savedOld *ai.AgentRun
			for i := range runs {
				if runs[i].ID == old.ID {
					savedOld = &runs[i]
				}
			}
			oldEvents, err := tenantdata.TenantRaw[ai.AgentRunEvent](tdb, `SELECT * FROM ai_agent_run_events WHERE tenant_id=? AND run_id=?`, old.ID)
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantStartFail {
				if len(runs) != 1 || savedOld == nil || savedOld.Status != "queued" || savedOld.Revision != 1 || len(oldEvents) != 0 {
					t.Fatalf("failed start changed old run: runs=%#v events=%#v", runs, oldEvents)
				}
			} else if len(runs) != 2 || savedOld == nil || savedOld.Status != "cancelled" || savedOld.Revision != 2 || len(oldEvents) != 1 || oldEvents[0].Type != "run.cancelled" {
				t.Fatalf("successful preemption incomplete: runs=%#v events=%#v", runs, oldEvents)
			}
		})
	}
}
