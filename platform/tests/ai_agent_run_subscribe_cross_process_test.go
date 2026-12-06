package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
)

// A standalone worker persists run events from another process; the API-side
// subscriber must tail the database instead of waiting on its in-process pipe.
func TestAgentRunSubscribeTailsEventsWrittenByAnotherProcess(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	admin, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "ainp_subscribe_cross_process_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if err = admin.Exec(fmt.Sprintf(`CREATE SCHEMA %q`, schema)).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Exec(fmt.Sprintf(`DROP SCHEMA %q CASCADE`, schema)).Error })
	db, err := database.Open(dsn + " search_path=" + schema)
	if err != nil {
		t.Fatal(err)
	}
	if err = ai.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	fixtureDB, err := tenantdata.MigrationDB(db)
	if err != nil {
		t.Fatal(err)
	}
	conversation := ai.Conversation{ID: "conversation-subscribe", TenantID: "tenant-a", OwnerUserID: "user-a", Title: "Subscribe", AgentID: "agent-a", AgentVersionID: "version-a", Purpose: ai.ConversationPurposeWorkspace, Visibility: "private", Status: "active", Revision: 1}
	if err = fixtureDB.Create(&conversation).Error; err != nil {
		t.Fatal(err)
	}
	run := ai.AgentRun{ID: "run-subscribe", TenantID: "tenant-a", UserID: "user-a", ConversationID: conversation.ID, ConversationRevision: conversation.Revision, TriggerMessageID: "message-a", AgentVersionID: "version-a", SessionID: "session-a", AuthVersion: 1, Status: "running", BudgetJSON: json.RawMessage(`{}`), IdempotencyKey: "run-subscribe", Revision: 1}
	runDB, err := tenantdata.MigrationDB(db)
	if err != nil {
		t.Fatal(err)
	}
	if err = runDB.Create(&run).Error; err != nil {
		t.Fatal(err)
	}
	ctx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, TenantID: "tenant-a", PrincipalID: "user-a", SessionID: "session-a", AuthVersion: 1, Realm: auth.RealmTenant})
	service := ai.NewAgentRuntimeService(db, nil, nil, nil, nil, nil, nil, nil)

	result, err := service.Subscribe(ctx, ai.AgentRunEventsRequest{ID: run.ID})
	if err != nil {
		t.Fatal(err)
	}
	stream, ok := result.(action.StreamResult)
	if !ok {
		t.Fatalf("subscribe must return a stream result, got %T", result)
	}
	defer stream.Cancel()

	// Simulate the worker process flushing deltas and the terminal event after
	// the subscription has already replayed an empty backlog.
	time.Sleep(300 * time.Millisecond)
	eventDB, err := tenantdata.MigrationDB(db)
	if err != nil {
		t.Fatal(err)
	}
	reasoning := ai.AgentRunEvent{ID: uuid.NewString(), TenantID: "tenant-a", RunID: run.ID, Sequence: 1, Type: "run.reasoning_delta", Payload: json.RawMessage(`{"delta":"先思考"}`), CreatedAt: time.Now().UTC()}
	if err = eventDB.Create(&reasoning).Error; err != nil {
		t.Fatal(err)
	}
	delta := ai.AgentRunEvent{ID: uuid.NewString(), TenantID: "tenant-a", RunID: run.ID, Sequence: 2, Type: "run.delta", Payload: json.RawMessage(`{"delta":"你好"}`), CreatedAt: time.Now().UTC()}
	if err = eventDB.Create(&delta).Error; err != nil {
		t.Fatal(err)
	}
	terminal := ai.AgentRunEvent{ID: uuid.NewString(), TenantID: "tenant-a", RunID: run.ID, Sequence: 3, Type: "run.completed", Payload: json.RawMessage(`{}`), CreatedAt: time.Now().UTC()}
	if err = eventDB.Create(&terminal).Error; err != nil {
		t.Fatal(err)
	}

	deadline := time.After(5 * time.Second)
	var got []string
	for len(got) < 3 {
		select {
		case event, open := <-stream.Events:
			if !open {
				t.Fatalf("stream closed before delivering persisted events, got %v", got)
			}
			got = append(got, event.Event)
		case <-deadline:
			t.Fatalf("timed out waiting for cross-process events, got %v", got)
		}
	}
	if got[0] != "run.reasoning_delta" || got[1] != "run.delta" || got[2] != "run.completed" {
		t.Fatalf("unexpected event order %v", got)
	}
	select {
	case _, open := <-stream.Events:
		if open {
			t.Fatal("stream must close after the terminal event")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stream did not close after the terminal event")
	}
}
