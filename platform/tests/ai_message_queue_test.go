package tests

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
)

func TestMessageQueueTransitionsPostgres(t *testing.T) {
	for _, tc := range []struct{ status, finish string }{
		{"queued", "fail"}, {"paused", "stop"}, {"waiting_confirmation", "stop"}, {"running", "supersede"},
	} {
		t.Run(tc.status, func(t *testing.T) {
			db := openConversationDocumentTestDB(t)
			if err := ai.AutoMigrate(db); err != nil {
				t.Fatal(err)
			}
			createConversationDocumentFixture(t, db, []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: "first"}})
			const conv = "conversation-document"
			actor := conversationDocumentContext("start")
			messages := ai.NewConversationService(db, nil)
			runtime := ai.NewAgentRuntimeService(db, messages, nil, nil, nil, nil, nil, nil)
			start, err := runtime.Start(actor, ai.AgentRunStartRequest{ConversationID: conv, TriggerMessageID: "message-document"})
			if err != nil {
				t.Fatal(err)
			}
			run := start.(ai.AgentRun)
			fixture, err := tenantdata.MigrationDB(db)
			if err != nil {
				t.Fatal(err)
			}
			if err := fixture.Model(&ai.AgentRun{}).Where("id=?", run.ID).Update("status", tc.status).Error; err != nil {
				t.Fatal(err)
			}
			send := func(key string) ai.ConversationMessage {
				t.Helper()
				mode := aitool.PermissionFull
				value, err := messages.CreateMessage(conversationDocumentContext(key), ai.MessageCreateRequest{ToolPermissionMode: &mode, ConversationID: conv, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: key}}})
				if err != nil {
					t.Fatal(err)
				}
				return value.(ai.ConversationMessage)
			}
			first, second, removed := send("one"), send("two"), send("withdraw")
			if first.Status != "queued" || first.CommittedAt != nil || first.Sequence >= second.Sequence || send("one").ID != first.ID {
				t.Fatal("queue lost order or idempotency")
			}
			cancel := ai.MessageGetRequest{ID: removed.ID}
			other := *auth.MustFromContext(actor)
			other.PrincipalID = "other"
			if _, err := messages.CancelQueuedMessage(auth.WithContext(context.Background(), &other), cancel); err == nil {
				t.Fatal("different author withdrew a message")
			}
			if _, err := messages.CancelQueuedMessage(actor, cancel); err != nil {
				t.Fatal(err)
			}
			if _, err := messages.CancelQueuedMessage(actor, cancel); err == nil {
				t.Fatal("already withdrawn message cancelled twice")
			}
			if send("withdraw").Status != "cancelled" {
				t.Fatal("replay requeued a cancelled message")
			}
			if _, err := messages.InterjectQueuedMessage(auth.WithContext(context.Background(), &other), ai.MessageGetRequest{ID: first.ID}); err == nil {
				t.Fatal("different author marked a message for interjection")
			}
			marked, err := messages.InterjectQueuedMessage(actor, ai.MessageGetRequest{ID: first.ID})
			if err != nil || !marked.(ai.ConversationMessage).Interject {
				t.Fatalf("interject mark: %#v %v", marked, err)
			}
			if _, err := messages.InterjectQueuedMessage(actor, ai.MessageGetRequest{ID: first.ID}); err != nil {
				t.Fatalf("repeat interject mark: %v", err)
			}
			if _, err := messages.InterjectQueuedMessage(actor, ai.MessageGetRequest{ID: removed.ID}); err == nil {
				t.Fatal("withdrawn message marked for interjection")
			}
			list := func(status string) []ai.ConversationMessage {
				t.Helper()
				value, err := messages.ListMessages(actor, ai.MessageListRequest{ConversationID: conv, Status: status})
				if err != nil {
					t.Fatal(err)
				}
				return value.(map[string]any)["items"].([]ai.ConversationMessage)
			}
			if len(list("queued")) != 2 || len(list("committed")) != 1 {
				t.Fatal("pending queue leaked into history")
			}
			switch tc.finish {
			case "stop":
				_, err = runtime.Cancel(actor, ai.AgentRunIDRequest{ID: run.ID, Revision: run.Revision})
			case "fail":
				// A fresh worker fails authorization before reaching the first turn.
				err = runtime.Execute(actor, run.ID, "worker")
			case "supersede":
				_, err = runtime.Start(conversationDocumentContext("supersede"), ai.AgentRunStartRequest{ConversationID: conv, TriggerMessageID: second.ID})
			}
			if err != nil {
				t.Fatal(err)
			}
			wantQueued, wantCommitted := 1, 2
			if tc.finish == "supersede" {
				wantQueued, wantCommitted = 0, 3
			}
			if len(list("queued")) != wantQueued || len(list("committed")) != wantCommitted {
				t.Fatal("queue consumption did not take one message at a time")
			}
			if tc.finish != "supersede" {
				committed, queuedLeft := list("committed"), list("queued")
				if committed[len(committed)-1].Sequence <= queuedLeft[0].Sequence {
					t.Fatal("committed history did not move ahead of the remaining queue")
				}
			}
			tdb, err := tenantdata.TenantDB(actor, db)
			if err != nil {
				t.Fatal(err)
			}
			next, err := tenantdata.TenantRaw[ai.AgentRun](tdb, "SELECT * FROM ai_agent_runs WHERE tenant_id=? AND conversation_id=? AND status='queued'", conv)
			if err != nil || len(next) != 1 || next[0].ConversationRevision != 2 || next[0].ToolPermissionMode != aitool.PermissionFull {
				t.Fatalf("successor=%#v err=%v", next, err)
			}
			terminal, err := tenantdata.TenantRaw[ai.AgentRunEvent](tdb, "SELECT * FROM ai_agent_run_events WHERE tenant_id=? AND run_id=? ORDER BY sequence DESC LIMIT 1", run.ID)
			if err != nil || len(terminal) != 1 {
				t.Fatalf("terminal=%#v err=%v", terminal, err)
			}
			var link struct {
				ID string `json:"follow_up_run_id"`
			}
			if err = json.Unmarshal(terminal[0].Payload, &link); err != nil {
				t.Fatal(err)
			}
			if tc.finish == "supersede" {
				if link.ID != "" || next[0].TriggerMessageID != second.ID {
					t.Fatal("explicit start created an extra successor")
				}
			} else if link.ID != next[0].ID || next[0].TriggerMessageID != first.ID {
				t.Fatalf("queue successor is not linked from the terminal event: %#v", link)
			}
		})
	}
}
