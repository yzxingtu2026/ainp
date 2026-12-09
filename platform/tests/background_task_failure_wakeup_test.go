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
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"gorm.io/gorm"
)

// 失败终态不得插进仍在运行的回复；run 终态事务补投终态事件，保证 followup 唤醒不丢。
func TestDetachedFailureWakeupDeferredUntilRunTerminalPostgres(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	admin, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "ainp_fail_wake_" + strings.ReplaceAll(uuid.NewString(), "-", "")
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
	if err := outbox.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	fixture, err := tenantdata.MigrationDB(db)
	if err != nil {
		t.Fatal(err)
	}
	fresh := func() *gorm.DB {
		value, err := tenantdata.MigrationDB(db)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	ctx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, TenantID: "tenant-a", PrincipalID: "user-a", Principal: auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: "user-a"}, Realm: auth.RealmTenant, SessionID: "session-a", AuthVersion: 1})
	defs := outbox.NewDefinitionRegistry()
	for _, eventType := range []string{"ai.background_task.requested.v1", "ai.background_task.terminal.v1", "ai.agent_run.resume_requested.v1", "ai.agent_run.requested.v1", "ai.agent_run.terminal.v1", "notification.requested.v1"} {
		if err := defs.Register(outbox.Definition{EventType: eventType, SchemaVersion: 1}); err != nil {
			t.Fatal(err)
		}
	}
	api := ai.NewAgentRuntimeService(db, ai.NewConversationService(db, nil), nil, nil, nil, outbox.NewWriter(defs), testTaskAuthorization{}, nil)
	taskType := "fake.wake." + strings.ReplaceAll(uuid.NewString(), "-", "")
	if err := ai.RegisterTaskExecutor(taskType, fakeTaskExecutor); err != nil {
		t.Fatal(err)
	}
	if err := ai.RegisterTaskExecutor(aimodelruntime.VideoGenerationTaskType, fakeTaskExecutor); err != nil {
		t.Fatal(err)
	}
	if err := fixture.Exec(`INSERT INTO ai_agents (id,tenant_id,code,name,source,visibility,status,current_version,revision,created_at,updated_at) VALUES ('agent-a','tenant-a','fake-wake-agent','Wake agent','custom','private','enabled',1,1,now(),now())`).Error; err != nil {
		t.Fatal(err)
	}
	if err := fixture.Exec(`INSERT INTO ai_agent_versions (id,tenant_id,agent_id,version,kind,model_alias,generation_config,tool_policy,memory_policy,created_by,created_at) VALUES ('version-a','tenant-a','agent-a',1,'release','fake-chat','{}','{}','{}','user-a',now())`).Error; err != nil {
		t.Fatal(err)
	}
	newRun := func(suffix, status string) (ai.Conversation, ai.AgentRun) {
		t.Helper()
		conv := ai.Conversation{ID: "conversation-" + suffix, TenantID: "tenant-a", OwnerUserID: "user-a", Title: "Wake", AgentID: "agent-a", AgentVersionID: "version-a", Purpose: ai.ConversationPurposeWorkspace, Visibility: "private", Status: "active", Revision: 1}
		if err := fixture.Exec(`INSERT INTO ai_conversations (id,tenant_id,owner_user_id,title,agent_id,agent_version_id,purpose,visibility,status,revision,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,now(),now())`, conv.ID, conv.TenantID, conv.OwnerUserID, conv.Title, conv.AgentID, conv.AgentVersionID, conv.Purpose, conv.Visibility, conv.Status, conv.Revision).Error; err != nil {
			t.Fatal(err)
		}
		run := ai.AgentRun{ID: "run-" + suffix, TenantID: "tenant-a", UserID: "user-a", PrincipalKind: string(auth.PrincipalKindAccount), ConversationID: conv.ID, ConversationRevision: conv.Revision, TriggerMessageID: "message-a", AgentVersionID: conv.AgentVersionID, SessionID: "session-a", AuthVersion: 1, Status: status, BudgetJSON: json.RawMessage(`{}`), IdempotencyKey: "run-" + suffix, Revision: 1}
		if err := fixture.Exec(`INSERT INTO ai_agent_runs (id,tenant_id,user_id,principal_kind,conversation_id,conversation_revision,trigger_message_id,agent_version_id,session_id,auth_version,status,budget_json,idempotency_key,revision,current_step,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,now(),now())`, run.ID, run.TenantID, run.UserID, run.PrincipalKind, run.ConversationID, run.ConversationRevision, run.TriggerMessageID, run.AgentVersionID, run.SessionID, run.AuthVersion, run.Status, run.BudgetJSON, run.IdempotencyKey, run.Revision, run.CurrentStep).Error; err != nil {
			t.Fatal(err)
		}
		return conv, run
	}
	newFailedTask := func(suffix string, conv ai.Conversation, run ai.AgentRun) *ai.BackgroundTask {
		t.Helper()
		task, err := api.StartBackgroundTask(ctx, ai.BackgroundTaskStart{TaskType: aimodelruntime.VideoGenerationTaskType, Payload: json.RawMessage(`{}`), DeliveryMode: "detached", ConversationID: conv.ID, RunID: run.ID, Deadline: time.Now().Add(time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		if err := fresh().Model(&ai.BackgroundTask{}).Where("id=?", task.ID).Updates(map[string]any{"status": "failed", "error_category": "model_protocol_unsupported", "safe_summary": "视频模型所在供应商的协议不支持视频生成。", "finished_at": time.Now()}).Error; err != nil {
			t.Fatal(err)
		}
		return task
	}
	counts := func(convID, taskID string) (messages, followups, events int64) {
		t.Helper()
		if err := fresh().Model(&ai.ConversationMessage{}).Where("conversation_id=? AND idempotency_key=?", convID, "background-task:"+taskID).Count(&messages).Error; err != nil {
			t.Fatal(err)
		}
		if err := fresh().Model(&ai.AgentRun{}).Where("conversation_id=? AND idempotency_key=?", convID, "background-task-followup:"+taskID).Count(&followups).Error; err != nil {
			t.Fatal(err)
		}
		if err := fresh().Model(&outbox.Event{}).Where("aggregate_type=? AND aggregate_id=? AND event_type=?", "ai_background_task", taskID, "ai.background_task.terminal.v1").Count(&events).Error; err != nil {
			t.Fatal(err)
		}
		return messages, followups, events
	}

	// 源 run 仍在运行：失败通知延迟，不插通知、不起 followup、不消耗投递重试。
	conv, run := newRun("active-source", "running")
	task := newFailedTask("a", conv, run)
	if err := api.DeliverDetachedTask(ctx, task.ID); err != nil {
		t.Fatalf("deferred delivery must succeed: %v", err)
	}
	if messages, followups, _ := counts(conv.ID, task.ID); messages != 0 || followups != 0 {
		t.Fatalf("failure notice leaked into active run: messages=%d followups=%d", messages, followups)
	}
	if _, err := api.Cancel(ctx, ai.AgentRunIDRequest{ID: run.ID, Revision: run.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, _, events := counts(conv.ID, task.ID); events != 1 {
		t.Fatalf("run terminal did not re-enqueue detached delivery: events=%d", events)
	}
	if err := api.DeliverDetachedTask(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	if messages, followups, _ := counts(conv.ID, task.ID); messages != 1 || followups != 1 {
		t.Fatalf("failure wakeup missing after run terminal: messages=%d followups=%d", messages, followups)
	}
	var notice ai.ConversationMessage
	if err := fresh().Where("conversation_id=? AND idempotency_key=?", conv.ID, "background-task:"+task.ID).First(&notice).Error; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(notice.Content), "视频模型所在供应商的协议不支持视频生成。") {
		t.Fatalf("failure notice must carry the controlled safe summary: %s", notice.Content)
	}

	// 更新的用户 run 活跃时失败唤醒不再被静默跳过，等其终态后补投。
	conv2, source2 := newRun("idle-source", "completed")
	_, newer := newRun("newer-user", "running")
	if err := fresh().Model(&ai.AgentRun{}).Where("id=?", newer.ID).Update("conversation_id", conv2.ID).Error; err != nil {
		t.Fatal(err)
	}
	task2 := newFailedTask("b", conv2, source2)
	if err := api.DeliverDetachedTask(ctx, task2.ID); err != nil {
		t.Fatal(err)
	}
	if messages, followups, _ := counts(conv2.ID, task2.ID); messages != 0 || followups != 0 {
		t.Fatalf("failure notice leaked into newer user run: messages=%d followups=%d", messages, followups)
	}
	if _, err := api.Cancel(ctx, ai.AgentRunIDRequest{ID: newer.ID, Revision: newer.Revision}); err != nil {
		t.Fatal(err)
	}
	if err := api.DeliverDetachedTask(ctx, task2.ID); err != nil {
		t.Fatal(err)
	}
	if messages, followups, _ := counts(conv2.ID, task2.ID); messages != 1 || followups != 1 {
		t.Fatalf("failure wakeup lost behind newer user run: messages=%d followups=%d", messages, followups)
	}

	// 完成终态保持原契约：运行中插通知，followup 等源 run 终态（返回重试错误）。
	conv3, run3 := newRun("completed-source", "running")
	task3, err := api.StartBackgroundTask(ctx, ai.BackgroundTaskStart{TaskType: taskType, Payload: json.RawMessage(`{}`), DeliveryMode: "detached", ConversationID: conv3.ID, RunID: run3.ID, Deadline: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if err := fresh().Model(&ai.BackgroundTask{}).Where("id=?", task3.ID).Updates(map[string]any{"status": "completed", "safe_summary": "Fake task complete", "finished_at": time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	if err := api.DeliverDetachedTask(ctx, task3.ID); err == nil {
		t.Fatal("completed delivery must keep retrying while source run is active")
	}
	if messages, _, _ := counts(conv3.ID, task3.ID); messages != 1 {
		t.Fatalf("completed notice must still land mid-run: messages=%d", messages)
	}
}
