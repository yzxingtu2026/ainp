package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/prompt"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/tooling"
	"gorm.io/gorm"
)

// Fake tools drive actual Agent Runs. Task execution, Run resumption and
// detached delivery each occur in new OS processes over persisted PostgreSQL.
func TestBackgroundTaskAgentRunAcrossProcessesPostgres(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	if err := prompt.LoadDir("../prompts"); err != nil {
		t.Fatal(err)
	}
	admin, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "ainp_task_agent_" + strings.ReplaceAll(uuid.NewString(), "-", "")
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
	if err := fixture.Exec(`INSERT INTO ai_agents (id,tenant_id,owner_user_id,code,name,source,visibility,status,current_version,revision,created_at,updated_at) VALUES ('agent-task','tenant-a','user-a','task-agent','Task agent','custom','private','enabled',1,1,now(),now())`).Error; err != nil {
		t.Fatal(err)
	}
	if err := fixture.Exec(`INSERT INTO ai_agent_versions (id,tenant_id,agent_id,version,kind,model_alias,generation_config,tool_policy,memory_policy,created_by,created_at) VALUES ('version-task','tenant-a','agent-task',1,'release','fake-chat','{}','{}','{}','user-a',now())`).Error; err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"plugin:fake.wait", "plugin:fake.detached"} {
		if err := fixture.Exec(`INSERT INTO ai_agent_tool_bindings (id,tenant_id,agent_id,tool_id,source,status,created_by,created_at) VALUES (?,'tenant-a','agent-task',?,'plugin','enabled','user-a',now())`, uuid.NewString(), id).Error; err != nil {
			t.Fatal(err)
		}
	}
	taskType := "fake.agent." + strings.ReplaceAll(uuid.NewString(), "-", "")
	if err := ai.RegisterTaskExecutor(taskType, fakeTaskExecutor); err != nil {
		t.Fatal(err)
	}
	definitions := outbox.NewDefinitionRegistry()
	for _, eventType := range []string{"ai.agent_run.requested.v1", "ai.agent_run.resume_requested.v1", "ai.agent_run.terminal.v1", "ai.background_task.requested.v1", "ai.background_task.terminal.v1"} {
		if err := definitions.Register(outbox.Definition{EventType: eventType, SchemaVersion: 1}); err != nil {
			t.Fatal(err)
		}
	}
	registry := aitool.NewRegistry()
	tools := make([]aitool.Definition, 0, 2)
	for _, mode := range []aitool.AsyncMode{aitool.AsyncWait, aitool.AsyncDetached} {
		name := "fake." + string(mode)
		tools = append(tools, aitool.Definition{ID: "plugin:" + name, Source: aitool.SourcePlugin, Name: name, TitleForHuman: name, DescriptionForLLM: "Start a fake task", DescriptionForHuman: "Start a fake task", ResultSummary: "Task started", Capability: "ai", InputSchema: json.RawMessage(`{"type":"object"}`), Risk: aitool.RiskLow, SideEffect: aitool.SideEffectRead, BindingMode: aitool.BindingOptional, LoadingMode: aitool.LoadingDirect, AsyncMode: mode, RuntimeRef: name, SchemaVersion: 1, Status: "enabled"})
	}
	if err := registry.RegisterProvider(&fakeToolProvider{source: aitool.SourcePlugin, tools: tools}, aitool.ExecuteFunc(func(context.Context, aitool.LoadedTool, json.RawMessage) (*aitool.Result, error) {
		return &aitool.Result{Status: aitool.ResultStatusBackgroundTaskRequested, Data: aitool.BackgroundTaskRequest{TaskType: taskType, Payload: json.RawMessage(`{}`), TimeoutSeconds: 60}}, nil
	})); err != nil {
		t.Fatal(err)
	}
	if err := registry.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	signer, err := aitool.NewHandleSigner("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	toolService := ai.NewToolService(db, registry, signer, nil)
	resolver := stubVisionModelResolver{visionAliases: map[string]bool{"fake-chat": true}}
	conversations := ai.NewConversationService(db, nil)
	invocations := ai.NewInvocationService(db, resolver, nil)
	invocations.SetToolProjector(toolService)
	compactions := ai.NewContextCompactionService(db, conversations, resolver)
	runtime := ai.NewAgentRuntimeService(db, conversations, invocations, toolService, compactions, outbox.NewWriter(definitions), staticAuthProvider{}, nil, stubRuntimeContextProvider{})
	owner := &auth.Context{Authenticated: true, TenantID: "tenant-a", PrincipalID: "user-a", Principal: auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: "user-a"}, Realm: auth.RealmTenant, SessionID: "session-a", AuthVersion: 1, ClientSurface: auth.TenantConsoleSurface, Audience: auth.TenantAudience}
	ownerCtx := auth.WithContext(context.Background(), owner)
	fresh := func() *gorm.DB {
		value, err := tenantdata.MigrationDB(db)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	worker := func(taskID string, deliver bool) {
		t.Helper()
		command := exec.Command(os.Args[0], "-test.run=^TestBackgroundTaskWorkerSubprocess$")
		command.Env = append(os.Environ(), "AINP_TASK_TEST_SCHEMA="+schema, "AINP_TASK_TEST_ID="+taskID, "AINP_TASK_TEST_TYPE="+taskType)
		if deliver {
			command.Env = append(command.Env, "AINP_TASK_TEST_DELIVER=1")
		}
		if output, err := command.CombinedOutput(); err != nil || !strings.Contains(string(output), "task-executed") {
			t.Fatalf("task worker failed: %v %s", err, output)
		}
	}
	startRun := func(mode aitool.AsyncMode) ai.AgentRun {
		t.Helper()
		id := "conversation-e2e-" + string(mode)
		if err := fixture.Exec(`INSERT INTO ai_conversations (id,tenant_id,owner_user_id,title,agent_id,agent_version_id,purpose,visibility,status,revision,created_at,updated_at) VALUES (?,'tenant-a','user-a','Task','agent-task','version-task','workspace','private','active',1,now(),now())`, id).Error; err != nil {
			t.Fatal(err)
		}
		actor := *owner
		actor.IdempotencyKey = "message-" + string(mode)
		message, err := conversations.CreateMessage(auth.WithContext(context.Background(), &actor), ai.MessageCreateRequest{ConversationID: id, Role: "user", Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: "Run the fake task"}}})
		if err != nil {
			t.Fatal(err)
		}
		actor.IdempotencyKey = "run-" + string(mode)
		value, err := runtime.Start(auth.WithContext(context.Background(), &actor), ai.AgentRunStartRequest{ConversationID: id, TriggerMessageID: message.(ai.ConversationMessage).ID})
		if err != nil {
			t.Fatal(err)
		}
		return value.(ai.AgentRun)
	}
	stream := func(mode aitool.AsyncMode, final bool) *scriptedStreamAdapter {
		name := tooling.ModelToolName("plugin:fake." + string(mode))
		responses := [][]aimodelruntime.StreamEvent{{
			{Type: aimodelruntime.EventResponseStarted, Sequence: 1, ResponseID: "tool"},
			{Type: aimodelruntime.EventToolCallStarted, Sequence: 2, ResponseID: "tool", ItemID: "tool-item", Item: &aimodelruntime.OutputItem{ID: "tool-item", Type: aimodelruntime.PartToolCall, ToolCallID: "call-" + string(mode), ToolName: name}},
			{Type: aimodelruntime.EventToolCallCompleted, Sequence: 3, ResponseID: "tool", ItemID: "tool-item", Item: &aimodelruntime.OutputItem{ID: "tool-item", Type: aimodelruntime.PartToolCall, Arguments: json.RawMessage(`{}`)}},
			{Type: aimodelruntime.EventOutputItemCompleted, Sequence: 4, ResponseID: "tool", ItemID: "tool-item"},
			{Type: aimodelruntime.EventResponseCompleted, Sequence: 5, ResponseID: "tool", FinishReason: aimodelruntime.FinishToolCall},
		}}
		if final {
			responses = append(responses, []aimodelruntime.StreamEvent{
				{Type: aimodelruntime.EventResponseStarted, Sequence: 1, ResponseID: "answer"},
				{Type: aimodelruntime.EventOutputItemStarted, Sequence: 2, ResponseID: "answer", ItemID: "answer-item", Item: &aimodelruntime.OutputItem{ID: "answer-item", Type: aimodelruntime.PartOutputText}},
				{Type: aimodelruntime.EventOutputTextDelta, Sequence: 3, ResponseID: "answer", ItemID: "answer-item", Delta: "The task has started"},
				{Type: aimodelruntime.EventOutputItemCompleted, Sequence: 4, ResponseID: "answer", ItemID: "answer-item"},
				{Type: aimodelruntime.EventResponseCompleted, Sequence: 5, ResponseID: "answer", FinishReason: aimodelruntime.FinishCompleted},
			})
		}
		return &scriptedStreamAdapter{responses: responses}
	}

	waitRun := startRun(aitool.AsyncWait)
	runtime.SetModelRuntime(migratedRuntimeModelFactory{source: stream(aitool.AsyncWait, false)})
	if err := runtime.Execute(ownerCtx, waitRun.ID, "api-worker"); err != nil {
		t.Fatal(err)
	}
	var paused ai.AgentRun
	if err := fresh().Where("id=?", waitRun.ID).First(&paused).Error; err != nil || paused.Status != "paused" {
		t.Fatalf("fake wait tool did not pause run: %#v %v", paused, err)
	}
	var waitTask ai.BackgroundTask
	if err := fresh().Where("run_id=? AND delivery_mode=?", waitRun.ID, "wait").First(&waitTask).Error; err != nil {
		t.Fatal(err)
	}
	enqueueText := func(key string) (ai.ConversationMessage, error) {
		actor := *owner
		actor.IdempotencyKey = key
		value, err := conversations.CreateMessage(auth.WithContext(context.Background(), &actor), ai.MessageCreateRequest{
			ConversationID: waitRun.ConversationID, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: key}},
		})
		if err != nil {
			return ai.ConversationMessage{}, err
		}
		return value.(ai.ConversationMessage), nil
	}
	interjection, err := enqueueText("Include pending orders")
	if err != nil || interjection.Status != "queued" {
		t.Fatalf("during wait: message=%#v err=%v", interjection, err)
	}
	if _, err := conversations.InterjectQueuedMessage(ownerCtx, ai.MessageGetRequest{ID: interjection.ID}); err != nil {
		t.Fatalf("mark interjection: %v", err)
	}
	held, err := enqueueText("Hold for next run")
	if err != nil || held.Status != "queued" || held.Interject {
		t.Fatalf("unmarked queue item: %#v err=%v", held, err)
	}
	if _, err := conversations.InterjectQueuedMessage(ownerCtx, ai.MessageGetRequest{ID: held.ID}); err != nil {
		t.Fatalf("mark held interjection: %v", err)
	}
	worker(waitTask.ID, false)
	answer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Messages []struct {
				Role       string          `json:"role"`
				ToolCallID string          `json:"tool_call_id"`
				Content    json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		if r.URL.Path != "/v1/chat/completions" || json.NewDecoder(r.Body).Decode(&request) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		paired, included, heldLeaked := false, false, false
		for _, message := range request.Messages {
			if message.Role == "user" && strings.Contains(string(message.Content), "Include pending orders") {
				included = paired
			}
			if message.Role == "user" && strings.Contains(string(message.Content), "Hold for next run") {
				heldLeaked = true
			}
			paired = paired || message.Role == "tool" && message.ToolCallID == "call-wait"
		}
		if !paired || !included || heldLeaked {
			t.Error("wait Tool Result was not paired on resume, or unmarked queue drained early")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		late, err := enqueueText("Prepare the next report")
		if err != nil || late.Status != "queued" {
			t.Errorf("enqueue during final model call: %#v %v", late, err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"id\":\"task-e2e\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"The task is complete\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer answer.Close()
	resume := exec.Command(os.Args[0], "-test.run=^TestBackgroundTaskWorkerSubprocess$")
	resume.Env = append(os.Environ(), "AINP_TASK_TEST_SCHEMA="+schema, "AINP_TASK_TEST_ID="+waitTask.ID, "AINP_TASK_TEST_TYPE="+taskType, "AINP_TASK_TEST_RESUME_ONLY=1", "AINP_TASK_TEST_MODEL_URL="+answer.URL, "AINP_TASK_TEST_RUN="+waitRun.ID)
	if output, err := resume.CombinedOutput(); err != nil || !strings.Contains(string(output), "run-resumed") {
		t.Fatalf("replacement worker failed: %v %s", err, output)
	}
	if err := fresh().Where("id=?", waitRun.ID).First(&paused).Error; err != nil || paused.Status != "completed" {
		t.Fatalf("wait run did not complete: %#v %v", paused, err)
	}

	var consumed, completed ai.AgentRunEvent
	if err := fresh().Where("run_id=? AND type=?", waitRun.ID, "queue.consumed").First(&consumed).Error; err != nil {
		t.Fatal(err)
	}
	var batch struct {
		IDs      []string `json:"message_ids"`
		Revision uint64   `json:"conversation_revision"`
	}
	if json.Unmarshal(consumed.Payload, &batch) != nil || len(batch.IDs) != 1 || batch.IDs[0] != interjection.ID || batch.Revision != paused.ConversationRevision {
		t.Fatalf("unexpected consumed batch: %s, run revision %d", consumed.Payload, paused.ConversationRevision)
	}
	if err := fresh().Where("run_id=? AND type=?", waitRun.ID, "run.completed").First(&completed).Error; err != nil {
		t.Fatal(err)
	}
	var link struct {
		Next string `json:"follow_up_run_id"`
	}
	if json.Unmarshal(completed.Payload, &link) != nil || link.Next == "" {
		t.Fatal("missing follow-up in completed event")
	}
	var followUp ai.AgentRun
	if err := fresh().Where("id=?", link.Next).First(&followUp).Error; err != nil || followUp.Status != "queued" {
		t.Fatalf("successor=%#v err=%v", followUp, err)
	}
	nextTrigger, err := enqueueText("Hold for next run")
	if err != nil || nextTrigger.Status != "committed" || nextTrigger.ID != followUp.TriggerMessageID {
		t.Fatalf("late trigger=%#v err=%v", nextTrigger, err)
	}
	lateReplay, err := enqueueText("Prepare the next report")
	if err != nil || lateReplay.Status != "queued" {
		t.Fatalf("follow-up committed more than the queue head: %#v err=%v", lateReplay, err)
	}
	var history []ai.ConversationMessage
	if err := fresh().Where("conversation_id=? AND status=?", waitRun.ConversationID, "committed").Order("sequence ASC").Find(&history).Error; err != nil {
		t.Fatal(err)
	}
	position, answerAt := map[string]int{}, -1
	for i, message := range history {
		position[message.ID] = i
		if message.Role == "assistant" && strings.Contains(string(message.Content), "The task is complete") {
			answerAt = i
		}
	}
	if answerAt < 0 || position[interjection.ID] >= answerAt || position[held.ID] <= answerAt {
		t.Fatalf("history order interleaves wrong: answer=%d interjection=%d held=%d", answerAt, position[interjection.ID], position[held.ID])
	}

	detachedRun := startRun(aitool.AsyncDetached)
	runtime.SetModelRuntime(migratedRuntimeModelFactory{source: stream(aitool.AsyncDetached, true)})
	if err := runtime.Execute(ownerCtx, detachedRun.ID, "api-worker"); err != nil {
		t.Fatal(err)
	}
	var settled ai.AgentRun
	if err := fresh().Where("id=?", detachedRun.ID).First(&settled).Error; err != nil || settled.Status != "completed" {
		t.Fatalf("detached run did not close: %#v %v", settled, err)
	}
	var detachedTask ai.BackgroundTask
	if err := fresh().Where("run_id=? AND delivery_mode=?", detachedRun.ID, "detached").First(&detachedTask).Error; err != nil {
		t.Fatal(err)
	}
	worker(detachedTask.ID, true)
	var messages []ai.ConversationMessage
	if err := fresh().Where("conversation_id=? AND idempotency_key=?", detachedRun.ConversationID, "background-task:"+detachedTask.ID).Find(&messages).Error; err != nil || len(messages) != 1 {
		t.Fatalf("detached completion message missing: %#v %v", messages, err)
	}
	var count int64
	if err := fresh().Model(&outbox.Event{}).Where("aggregate_id=? AND event_type=?", detachedTask.ID, "notification.requested.v1").Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("detached completion notification count=%d err=%v", count, err)
	}
}
