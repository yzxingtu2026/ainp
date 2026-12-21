package tests

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aiconversation"
	rt "github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/conversation"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/tooling"
	"gorm.io/gorm"
)

// Approval checks the same pause watermark as task recovery. Only messages
// attributable to this run's completed tasks may advance the revision.
func TestAssistantAudioDeliveryPostgres(t *testing.T) {
	db := openConversationDocumentTestDB(t)
	if err := ai.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	createConversationDocumentFixture(t, db, []rt.ContentPart{{Type: rt.PartInputText, Text: "生成音频"}})
	fixture, err := tenantdata.MigrationDB(db)
	if err != nil {
		t.Fatal(err)
	}
	fixture = fixture.Session(&gorm.Session{})
	ctx := videoToolContext()
	run := ai.AgentRun{ID: "run-sound", TenantID: "tenant-a", UserID: "user-a", PrincipalKind: string(auth.PrincipalKindAccount), ClientSurface: auth.TenantConsoleSurface, Audience: auth.TenantAudience, SessionID: "session-a", AuthVersion: 1, ConversationID: "conversation-document", ConversationRevision: 1, TriggerMessageID: "message-document", AgentVersionID: "version-a", Status: "waiting_confirmation", BudgetJSON: json.RawMessage(`{}`), IdempotencyKey: "audio-source", Revision: 1}
	scope := tooling.ToolScope{ID: "audio-scope", TenantID: run.TenantID, PrincipalID: run.UserID, Realm: string(auth.RealmTenant), AgentRunID: &run.ID, ConversationID: &run.ConversationID, ExpiresAt: time.Now().Add(time.Hour)}
	event := ai.AgentRunEvent{ID: "audio-wait", TenantID: run.TenantID, RunID: run.ID, Sequence: 1, Type: "run.waiting_confirmation", Payload: json.RawMessage(`{"conversation_revision":1,"message_sequence":1}`)}
	for _, row := range []any{&run, &scope, &event} {
		if err := fixture.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	svc := ai.NewConversationService(db, nil)
	runtime := ai.NewAgentRuntimeService(db, svc, nil, nil, nil, nil, nil, nil)
	runtime.SetGeneratedAudioLookup(func(_ context.Context, id string) (*rt.ContentPart, error) { return testAudioPart(id), nil })
	check := func() error { return runtime.OnConfirmationApprove(ctx, &tooling.ToolConfirmation{ScopeID: scope.ID}) }
	for _, tc := range []struct{ taskType, mode, key string }{
		{rt.SpeechGenerationTaskType, conversation.TaskDeliveryWait, "generated-audio:"},
		{rt.AudioGenerationTaskType, conversation.TaskDeliveryDetached, "background-task:"},
	} {
		invocationID := "inv-" + tc.mode
		invocation := tooling.ToolInvocation{ID: invocationID, TenantID: run.TenantID, PrincipalID: run.UserID, ScopeID: scope.ID, AgentRunID: &run.ID, ToolCallID: "call-" + tc.mode, ToolID: "builtin:" + tc.taskType, Source: "builtin", Risk: "medium", SideEffect: "paid", Status: tooling.ToolInvocationCompleted, StartedAt: time.Now(), ResultJSON: json.RawMessage(`{}`)}
		if err := fixture.Create(&invocation).Error; err != nil {
			t.Fatal(err)
		}
		task := ai.BackgroundTask{ID: "task-" + tc.mode, TenantID: run.TenantID, PrincipalID: run.UserID, RunID: &run.ID, InvocationID: &invocationID, ConversationID: &run.ConversationID, Kind: conversation.TaskKindExecuted, TaskType: tc.taskType, Status: conversation.TaskCompleted, DeliveryMode: tc.mode, PayloadJSON: json.RawMessage(`{}`), DeadlineAt: time.Now().Add(time.Hour)}
		id := rt.AudioAttachmentID(task.TaskType, task.ID)
		task.ResultRef = "attachment:" + id
		task.ResultJSON = json.RawMessage(`{"status":"completed","data":{"attachment_id":"` + id + `","revision":"revision","duration_ms":2300}}`)
		if err := fixture.Create(&task).Error; err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if task.DeliveryMode == conversation.TaskDeliveryWait {
				_, err = svc.AppendRuntimeMessage(ctx, run.ConversationID, run.ID, "assistant", tc.key+task.ID, []rt.ContentPart{*testAudioPart(id)})
			} else {
				err = runtime.DeliverDetachedTask(ctx, task.ID)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		var messages []ai.ConversationMessage
		if err := fixture.Where("conversation_id=? AND idempotency_key=?", run.ConversationID, tc.key+task.ID).Find(&messages).Error; err != nil || len(messages) != 1 {
			t.Fatal("non-idempotent delivery", err)
		}
		if task.DeliveryMode == conversation.TaskDeliveryDetached && (!strings.Contains(string(messages[0].Content), "音频已生成") || !strings.Contains(string(messages[0].Content), "2300")) {
			t.Fatal("missing notice or duration")
		}
		if err := check(); err != nil {
			t.Fatal("own audio blocked approval", err)
		}
		if !runtime.ValidateConversationAttachment(ctx, scope.ID, id, "revision") || runtime.ValidateConversationAttachment(ctx, scope.ID, id, "stale") || runtime.ValidateConversationImageReference(ctx, scope.ID, id, "revision") {
			t.Fatal("incorrect attachment scope")
		}
	}
	out, err := svc.Assemble(ctx, aiconversation.AssemblyRequest{ConversationID: run.ConversationID, MaxNativeImages: 4, MaxBytes: 10000, MaxTokens: 1000})
	if err != nil || len(out.AttachmentManifest.Attachments) != 2 {
		t.Fatal("audio manifest", err)
	}
	for _, ref := range out.AttachmentManifest.Attachments {
		if ref.ContentKind != "audio" || ref.AttachmentRevision != "revision" {
			t.Fatal("invalid audio reference")
		}
	}
	wire, _ := json.Marshal(out.Messages)
	if strings.Contains(string(wire), "output_audio") || !strings.Contains(string(wire), "模型未收到音频") {
		t.Fatal("unsafe audio projection")
	}
	if _, err := svc.AppendRuntimeMessage(ctx, run.ConversationID, run.ID, "assistant", "generated-audio:unknown", []rt.ContentPart{*testAudioPart("foreign")}); err != nil {
		t.Fatal(err)
	}
	if check() == nil {
		t.Fatal("unrelated audio bypassed wait revision")
	}
}
