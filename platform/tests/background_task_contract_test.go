package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aiconversation"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/prompt"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	agentpkg "github.com/yzxingtu2026/ainp/platform/modules/ai/agent"
	conversationpkg "github.com/yzxingtu2026/ainp/platform/modules/ai/conversation"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/tooling"
	"gorm.io/gorm"
)

func TestBackgroundTaskContractFailClosedAndActionProjection(t *testing.T) {
	def := aitool.Definition{ID: "builtin:task.example", Source: aitool.SourceBuiltin, Name: "task.example", TitleForHuman: "Task", DescriptionForLLM: "Task", DescriptionForHuman: "Task", Capability: "ai", InputSchema: json.RawMessage(`{"type":"object"}`), Risk: aitool.RiskLow, SideEffect: aitool.SideEffectRead, BindingMode: aitool.BindingForbidden, LoadingMode: aitool.LoadingProgressive, AsyncMode: aitool.AsyncWait, RuntimeRef: "task.example", SchemaVersion: 1, Status: "enabled"}
	if err := def.Validate(); err != nil {
		t.Fatal(err)
	}
	def.AsyncMode = "unknown"
	if err := def.Validate(); err == nil {
		t.Fatal("unknown async mode must fail closed")
	}
	registry := action.NewRegistry(nil, nil)
	meta := action.Metadata{Capability: "ai", Name: "示例后台任务", AI: &action.AIMeta{ExposeTool: true, ToolTitle: "示例后台任务", Summary: "start task", HumanDescription: "start task", ResultSummary: "started", Risk: "low", SideEffect: "read", AsyncMode: "wait", InputSchema: action.InputSchemaFor[struct{}]()}}
	if err := registry.Register(action.Action{ID: "ai.example_task", Handler: action.JSON(func(context.Context, struct{}) (any, error) {
		return aitool.BackgroundTaskRequest{TaskType: "example", Payload: json.RawMessage(`{}`), TimeoutSeconds: 30}, nil
	}), Meta: meta}); err != nil {
		t.Fatal(err)
	}
	provider := &aitool.ActionProvider{Actions: registry}
	projected, err := provider.Get(context.Background(), "action:ai.example_task")
	if err != nil || projected.AsyncMode != aitool.AsyncWait {
		t.Fatalf("async declaration lost: %#v %v", projected, err)
	}
	if err := projected.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestBackgroundTaskExecutorRegistrationAndFailureClasses(t *testing.T) {
	if err := ai.RegisterTaskExecutor("", nil); err == nil {
		t.Fatal("invalid task executor accepted")
	}
	err := job.ClassifiedRetryable("provider_unavailable", "execute", "Provider unavailable", errors.New("secret cause"))
	category, stage, summary := job.ErrorFacts(err)
	if category != "provider_unavailable" || stage != "execute" || summary != "Provider unavailable" || strings.Contains(err.Error(), "secret cause") {
		t.Fatalf("unsafe classified error: %s %s %s %v", category, stage, summary, err)
	}
}

func TestBackgroundTaskMigrationAndCancellationPostgres(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	admin, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "ainp_background_task_" + strings.ReplaceAll(uuid.NewString(), "-", "")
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
	fixture, err := tenantdata.MigrationDB(db)
	if err != nil {
		t.Fatal(err)
	}
	task := ai.BackgroundTask{ID: uuid.NewString(), TenantID: "tenant-a", PrincipalID: "user-a", PrincipalKind: string(auth.PrincipalKindAccount), Kind: "executed", TaskType: "fake.long", DeliveryMode: "detached", Status: "queued", PayloadJSON: json.RawMessage(`{}`), DeadlineAt: time.Now().Add(time.Hour)}
	if err := fixture.Create(&task).Error; err != nil {
		t.Fatal(err)
	}
	ctx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, TenantID: task.TenantID, PrincipalID: task.PrincipalID, Principal: auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: task.PrincipalID}, Realm: auth.RealmTenant})
	service := ai.NewAgentRuntimeService(db, nil, nil, nil, nil, nil, nil, nil)
	for i := 0; i < 2; i++ {
		value, err := service.CancelBackgroundTask(ctx, ai.BackgroundTaskIDRequest{ID: task.ID})
		if err != nil {
			t.Fatal(err)
		}
		if value.(ai.BackgroundTask).Status != "cancelled" {
			t.Fatalf("cancel result: %#v", value)
		}
	}
	other := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, TenantID: task.TenantID, PrincipalID: "user-b", Principal: auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: "user-b"}, Realm: auth.RealmTenant})
	if _, err := service.GetBackgroundTask(other, ai.BackgroundTaskIDRequest{ID: task.ID}); err == nil {
		t.Fatal("another principal can read the task")
	}
	invalid := task
	invalid.ID = uuid.NewString()
	invalid.Kind = "reminder"
	if err := fixture.Create(&invalid).Error; err == nil {
		t.Fatal("declarative kind became executable")
	}
	// GORM carries the expected insert error on this handle; subsequent
	// assertions need a fresh migration-scoped session.
	fixture, err = tenantdata.MigrationDB(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := outbox.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	definitions := outbox.NewDefinitionRegistry()
	for _, eventType := range []string{"ai.background_task.requested.v1", "ai.background_task.terminal.v1"} {
		if err := definitions.Register(outbox.Definition{EventType: eventType, SchemaVersion: 1}); err != nil {
			t.Fatal(err)
		}
	}
	taskType := "fake.long." + strings.ReplaceAll(uuid.NewString(), "-", "")
	if err := ai.RegisterTaskExecutor(taskType, fakeTaskExecutor); err != nil {
		t.Fatal(err)
	}
	apiService := ai.NewAgentRuntimeService(db, nil, nil, nil, nil, outbox.NewWriter(definitions), testTaskAuthorization{}, nil)
	started, err := apiService.StartBackgroundTask(ctx, ai.BackgroundTaskStart{TaskType: taskType, Payload: json.RawMessage(`{"input":"fake"}`), DeliveryMode: "detached", Deadline: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(os.Args[0], "-test.run=^TestBackgroundTaskWorkerSubprocess$")
	command.Env = append(os.Environ(), "AINP_TASK_TEST_SCHEMA="+schema, "AINP_TASK_TEST_ID="+started.ID, "AINP_TASK_TEST_TYPE="+taskType)
	output, err := command.CombinedOutput()
	if err != nil || strings.Count(string(output), "task-executed") != 1 {
		t.Fatalf("independent worker failed: %v %s", err, output)
	}
	value, err := apiService.GetBackgroundTask(ctx, ai.BackgroundTaskIDRequest{ID: started.ID})
	if err != nil || value.(ai.BackgroundTask).Status != "completed" || value.(ai.BackgroundTask).Progress != 100 {
		t.Fatalf("task did not settle: %#v %v", value, err)
	}
	var terminalEvents int64
	if err := fixture.Model(&outbox.Event{}).Where("aggregate_id=? AND event_type=?", started.ID, "ai.background_task.terminal.v1").Count(&terminalEvents).Error; err != nil || terminalEvents != 1 {
		t.Fatalf("terminal events=%d err=%v", terminalEvents, err)
	}
}

func TestBackgroundTaskWorkerSubprocess(t *testing.T) {
	id, schema, taskType := os.Getenv("AINP_TASK_TEST_ID"), os.Getenv("AINP_TASK_TEST_SCHEMA"), os.Getenv("AINP_TASK_TEST_TYPE")
	if id == "" || schema == "" || taskType == "" {
		t.Skip("worker subprocess only")
	}
	db, err := database.Open(os.Getenv("AINP_TEST_DATABASE_DSN") + " search_path=" + schema)
	if err != nil {
		t.Fatal(err)
	}
	if err := ai.RegisterTaskExecutor(taskType, fakeTaskExecutor); err != nil {
		t.Fatal(err)
	}
	definitions := outbox.NewDefinitionRegistry()
	for _, eventType := range []string{"ai.background_task.terminal.v1", "ai.agent_run.resume_requested.v1", "ai.agent_run.requested.v1", "notification.requested.v1"} {
		if err := definitions.Register(outbox.Definition{EventType: eventType, SchemaVersion: 1}); err != nil {
			t.Fatal(err)
		}
	}
	registry := aitool.NewRegistry()
	signer, err := aitool.NewHandleSigner("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	serviceTools := ai.NewToolService(db, registry, signer, nil)
	service := ai.NewAgentRuntimeService(db, ai.NewConversationService(db, nil), nil, serviceTools, nil, outbox.NewWriter(definitions), testTaskAuthorization{}, nil)
	ctx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, TenantID: "tenant-a", PrincipalID: "user-a", Principal: auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: "user-a"}, Realm: auth.RealmTenant})
	if os.Getenv("AINP_TASK_TEST_RESUME_ONLY") == "1" {
		if err := prompt.LoadDir("../prompts"); err != nil {
			t.Fatal(err)
		}
		resolver := stubVisionModelResolver{visionAliases: map[string]bool{"fake-chat": true}}
		conversations := ai.NewConversationService(db, nil)
		invocations := ai.NewInvocationService(db, resolver, nil)
		invocations.SetToolProjector(serviceTools)
		compactions := ai.NewContextCompactionService(db, conversations, resolver)
		resumedRunID := os.Getenv("AINP_TASK_TEST_RUN")
		var resumeRun ai.AgentRun
		readDB, err := tenantdata.MigrationDB(db)
		if err != nil {
			t.Fatal(err)
		}
		if err := readDB.Where("id=?", resumedRunID).First(&resumeRun).Error; err != nil {
			t.Fatal(err)
		}
		if _, err := compactions.ContextTokenLimit(ctx, "fake-chat"); err != nil {
			t.Fatalf("fixture context budget: %v", err)
		}
		if _, err := conversations.Assemble(ctx, aiconversation.AssemblyRequest{ConversationID: resumeRun.ConversationID, TriggerMessageID: resumeRun.TriggerMessageID, MaxTokens: 10000, MaxBytes: 80000}); err != nil {
			t.Fatalf("fixture conversation assembly: %v", err)
		}
		runtime := ai.NewAgentRuntimeService(db, conversations, invocations, serviceTools, compactions, nil, staticAuthProvider{}, nil, stubRuntimeContextProvider{})
		runtime.SetModelRuntime(pageCaptureCompatibleModelFactory{baseURL: os.Getenv("AINP_TASK_TEST_MODEL_URL")})
		if err := runtime.Execute(ctx, resumedRunID, "replacement-worker"); err != nil {
			t.Fatal(err)
		}
		fmt.Print("run-resumed")
		return
	}
	if err := service.ExecuteBackgroundTask(ctx, id, testTaskReporter{}); err != nil {
		if os.Getenv("AINP_TASK_TEST_EXPECT_CANCEL") == "1" && job.IsCancelled(err) {
			fmt.Print("task-cancelled")
			return
		}
		t.Fatal(err)
	}
	if os.Getenv("AINP_TASK_TEST_DELIVER") == "1" {
		if err := service.DeliverDetachedTask(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	fmt.Print("task-executed")
}

// The API process creates tasks tied to a persisted Agent Run. A fresh worker
// process reopens the database, completes the task and delivers its result.
func TestBackgroundTaskRunDeliveryAcrossWorkerProcessesPostgres(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	admin, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "ainp_task_run_" + strings.ReplaceAll(uuid.NewString(), "-", "")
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
	for _, eventType := range []string{"ai.background_task.requested.v1", "ai.background_task.terminal.v1", "ai.agent_run.resume_requested.v1", "ai.agent_run.requested.v1", "notification.requested.v1"} {
		if err := defs.Register(outbox.Definition{EventType: eventType, SchemaVersion: 1}); err != nil {
			t.Fatal(err)
		}
	}
	api := ai.NewAgentRuntimeService(db, ai.NewConversationService(db, nil), nil, nil, nil, outbox.NewWriter(defs), testTaskAuthorization{}, nil)
	if err := fixture.Exec(`INSERT INTO ai_agents (id,tenant_id,code,name,source,visibility,status,current_version,revision,created_at,updated_at) VALUES ('agent-a','tenant-a','fake-task-agent','Task agent','custom','private','enabled',1,1,now(),now())`).Error; err != nil {
		t.Fatal(err)
	}
	if err := fixture.Exec(`INSERT INTO ai_agent_versions (id,tenant_id,agent_id,version,kind,model_alias,generation_config,tool_policy,memory_policy,created_by,created_at) VALUES ('version-a','tenant-a','agent-a',1,'release','fake-chat','{}','{}','{}','user-a',now())`).Error; err != nil {
		t.Fatal(err)
	}
	taskType := "fake.run." + strings.ReplaceAll(uuid.NewString(), "-", "")
	if err := ai.RegisterTaskExecutor(taskType, fakeTaskExecutor); err != nil {
		t.Fatal(err)
	}
	spawnWorker := func(id string, deliver bool) {
		t.Helper()
		command := exec.Command(os.Args[0], "-test.run=^TestBackgroundTaskWorkerSubprocess$")
		command.Env = append(os.Environ(), "AINP_TASK_TEST_SCHEMA="+schema, "AINP_TASK_TEST_ID="+id, "AINP_TASK_TEST_TYPE="+taskType)
		if deliver {
			command.Env = append(command.Env, "AINP_TASK_TEST_DELIVER=1")
		}
		if output, err := command.CombinedOutput(); err != nil || strings.Count(string(output), "task-executed") != 1 {
			t.Fatalf("independent worker failed: %v %s", err, output)
		}
	}
	newRun := func(suffix, status string) (ai.Conversation, ai.AgentRun) {
		t.Helper()
		conv := ai.Conversation{ID: "conversation-" + suffix, TenantID: "tenant-a", OwnerUserID: "user-a", Title: "Task", AgentID: "agent-a", AgentVersionID: "version-a", Purpose: ai.ConversationPurposeWorkspace, Visibility: "private", Status: "active", Revision: 1}
		if err := fixture.Exec(`INSERT INTO ai_conversations (id,tenant_id,owner_user_id,title,agent_id,agent_version_id,purpose,visibility,status,revision,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,now(),now())`, conv.ID, conv.TenantID, conv.OwnerUserID, conv.Title, conv.AgentID, conv.AgentVersionID, conv.Purpose, conv.Visibility, conv.Status, conv.Revision).Error; err != nil {
			t.Fatal(err)
		}
		run := ai.AgentRun{ID: "run-" + suffix, TenantID: "tenant-a", UserID: "user-a", PrincipalKind: string(auth.PrincipalKindAccount), ConversationID: conv.ID, ConversationRevision: conv.Revision, TriggerMessageID: "message-a", AgentVersionID: conv.AgentVersionID, SessionID: "session-a", AuthVersion: 1, Status: status, BudgetJSON: json.RawMessage(`{}`), IdempotencyKey: "run-" + suffix, Revision: 1}
		if status == "paused" {
			run.CurrentStep = 1
		}
		if err := fixture.Exec(`INSERT INTO ai_agent_runs (id,tenant_id,user_id,principal_kind,conversation_id,conversation_revision,trigger_message_id,agent_version_id,session_id,auth_version,status,budget_json,idempotency_key,revision,current_step,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,now(),now())`, run.ID, run.TenantID, run.UserID, run.PrincipalKind, run.ConversationID, run.ConversationRevision, run.TriggerMessageID, run.AgentVersionID, run.SessionID, run.AuthVersion, run.Status, run.BudgetJSON, run.IdempotencyKey, run.Revision, run.CurrentStep).Error; err != nil {
			t.Fatal(err)
		}
		return conv, run
	}

	waitConv, waitRun := newRun("wait", "paused")
	userContent, _ := json.Marshal([]aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: "Start a long task"}})
	callContent, _ := json.Marshal([]aimodelruntime.ContentPart{{Type: aimodelruntime.PartToolCall, ToolCallID: "call-wait", ToolName: "fake__wait", Arguments: json.RawMessage(`{}`)}})
	for _, message := range []struct {
		id, role, key string
		sequence      int
		content       []byte
	}{
		{"message-a", "user", "user-wait", 1, userContent},
		{"message-call", "assistant", "assistant-call-wait", 2, callContent},
	} {
		if err := fixture.Exec(`INSERT INTO ai_messages (id,tenant_id,conversation_id,role,status,sequence,run_id,content,idempotency_key,created_at,committed_at) VALUES (?,'tenant-a',? ,?,'committed',?,?,?, ?,now(),now())`, message.id, waitConv.ID, message.role, message.sequence, waitRun.ID, message.content, message.key).Error; err != nil {
			t.Fatal(err)
		}
	}
	runID, convID := waitRun.ID, waitConv.ID
	scope := tooling.ToolScope{ID: "scope-wait", TenantID: "tenant-a", PrincipalID: "user-a", Realm: string(auth.RealmTenant), SessionID: "session-a", AuthVersion: 1, AgentRunID: &runID, ConversationID: &convID, ExpiresAt: time.Now().Add(time.Hour)}
	if err := fixture.Exec(`INSERT INTO ai_tool_scopes (id,tenant_id,principal_id,realm,session_id,auth_version,agent_run_id,conversation_id,expires_at,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,now(),now())`, scope.ID, scope.TenantID, scope.PrincipalID, scope.Realm, scope.SessionID, scope.AuthVersion, runID, convID, scope.ExpiresAt).Error; err != nil {
		t.Fatal(err)
	}
	inv := tooling.ToolInvocation{ID: "inv-wait", TenantID: "tenant-a", PrincipalID: "user-a", ScopeID: scope.ID, AgentRunID: &runID, ToolCallID: "call-wait", ToolID: "action:fake.wait", Source: "action", Risk: "low", SideEffect: "read", Status: tooling.ToolInvocationRunning, StartedAt: time.Now().UTC(), ResultJSON: json.RawMessage(`{}`)}
	if err := fixture.Exec(`INSERT INTO ai_tool_invocations (id,tenant_id,principal_id,scope_id,agent_run_id,tool_call_id,tool_id,source,risk,side_effect,status,started_at,result_json,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,now(),now())`, inv.ID, inv.TenantID, inv.PrincipalID, inv.ScopeID, runID, inv.ToolCallID, inv.ToolID, inv.Source, inv.Risk, inv.SideEffect, inv.Status, inv.StartedAt, inv.ResultJSON).Error; err != nil {
		t.Fatal(err)
	}
	step := ai.AgentStep{ID: "step-wait", TenantID: "tenant-a", RunID: waitRun.ID, StepIndex: 1, Type: "tool_execute", Status: "waiting", ToolInvocationID: &inv.ID, InputSummary: json.RawMessage(`{}`), OutputSummary: json.RawMessage(`{}`)}
	if err := fixture.Exec(`INSERT INTO ai_agent_steps (id,tenant_id,run_id,step_index,type,status,tool_invocation_id,input_summary,output_summary,created_at) VALUES (?,?,?,?,?,?,?,?,?,now())`, step.ID, step.TenantID, step.RunID, step.StepIndex, step.Type, step.Status, inv.ID, step.InputSummary, step.OutputSummary).Error; err != nil {
		t.Fatal(err)
	}
	waitStart := ai.BackgroundTaskStart{TaskType: taskType, Payload: json.RawMessage(`{}`), DeliveryMode: "wait", ConversationID: waitConv.ID, RunID: waitRun.ID, InvocationID: inv.ID, ToolCallID: inv.ToolCallID, Deadline: time.Now().Add(time.Hour)}
	waitTask, err := api.StartBackgroundTask(ctx, waitStart)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := api.StartBackgroundTask(ctx, waitStart); err != nil || again.ID != waitTask.ID {
		t.Fatalf("wait start is not idempotent: %#v %v", again, err)
	}
	spawnWorker(waitTask.ID, false)
	spawnWorker(waitTask.ID, false) // replacement worker must not complete twice
	var gotWait ai.BackgroundTask
	if err := fresh().Where("id=?", waitTask.ID).First(&gotWait).Error; err != nil || gotWait.Status != "completed" || gotWait.Progress != 100 || gotWait.Attempt != 1 {
		t.Fatalf("wait task result: %#v %v", gotWait, err)
	}
	if err := fresh().Where("id=?", inv.ID).First(&inv).Error; err != nil || inv.Status != tooling.ToolInvocationCompleted || !strings.Contains(string(inv.ResultJSON), waitTask.ID) {
		t.Fatalf("tool result was not backfilled: %#v %v", inv, err)
	}
	if err := fresh().Where("id=?", waitRun.ID).First(&waitRun).Error; err != nil || waitRun.Status != "queued" {
		t.Fatalf("paused run was not woken: %#v %v", waitRun, err)
	}
	var resumeEvents int64
	if err := fresh().Model(&outbox.Event{}).Where("aggregate_id=? AND event_type=?", waitRun.ID, "ai.agent_run.resume_requested.v1").Count(&resumeEvents).Error; err != nil || resumeEvents != 1 {
		t.Fatalf("resume events=%d err=%v", resumeEvents, err)
	}
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Messages []struct {
				Role       string `json:"role"`
				ToolCallID string `json:"tool_call_id"`
			} `json:"messages"`
		}
		if r.URL.Path != "/v1/chat/completions" || json.NewDecoder(r.Body).Decode(&request) != nil {
			t.Error("invalid resumed model request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		foundResult := false
		for _, message := range request.Messages {
			if message.Role == "tool" && message.ToolCallID == "call-wait" {
				foundResult = true
			}
		}
		if !foundResult {
			t.Error("resumed model request lost paired Tool Result")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"id\":\"task-resume\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"The task is complete\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer provider.Close()
	resume := exec.Command(os.Args[0], "-test.run=^TestBackgroundTaskWorkerSubprocess$")
	resume.Env = append(os.Environ(), "AINP_TASK_TEST_SCHEMA="+schema, "AINP_TASK_TEST_ID="+waitTask.ID, "AINP_TASK_TEST_TYPE="+taskType, "AINP_TASK_TEST_RESUME_ONLY=1", "AINP_TASK_TEST_MODEL_URL="+provider.URL, "AINP_TASK_TEST_RUN="+waitRun.ID)
	if output, err := resume.CombinedOutput(); err != nil || !strings.Contains(string(output), "run-resumed") {
		t.Fatalf("replacement worker failed to resume run: %v %s", err, output)
	}
	var resumed ai.AgentRun
	if err := fresh().Where("id=?", waitRun.ID).First(&resumed).Error; err != nil || resumed.Status != "completed" {
		t.Fatalf("resumed run did not finish: %#v %v", resumed, err)
	}

	detachedConv, detachedRun := newRun("detached", "completed")
	detachedTask, err := api.StartBackgroundTask(ctx, ai.BackgroundTaskStart{TaskType: taskType, Payload: json.RawMessage(`{}`), DeliveryMode: "detached", ConversationID: detachedConv.ID, RunID: detachedRun.ID, Deadline: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	spawnWorker(detachedTask.ID, true)
	var delivered []ai.ConversationMessage
	if err := fresh().Where("conversation_id=? AND idempotency_key=?", detachedConv.ID, "background-task:"+detachedTask.ID).Find(&delivered).Error; err != nil || len(delivered) != 1 || !strings.Contains(string(delivered[0].Content), "Fake task complete") {
		t.Fatalf("detached message missing: %#v %v", delivered, err)
	}
	var followups []ai.AgentRun
	key := "background-task-followup:" + detachedTask.ID
	if err := fresh().Where("conversation_id=? AND idempotency_key=?", detachedConv.ID, key).Find(&followups).Error; err != nil || len(followups) != 1 || followups[0].Status != "queued" || followups[0].BudgetJSON == nil {
		t.Fatalf("detached follow-up missing: %#v %v", followups, err)
	}
	var eventMessage ai.ConversationMessage
	if err := fresh().Where("id=? AND idempotency_key=?", followups[0].TriggerMessageID, key).First(&eventMessage).Error; err != nil || eventMessage.Role != "system" || !strings.Contains(string(eventMessage.Content), taskType) || !strings.Contains(string(eventMessage.Content), "completed") {
		t.Fatalf("follow-up event facts missing: %#v %v", eventMessage, err)
	}
	var enqueueCount int64
	if err := fresh().Model(&outbox.Event{}).Where("aggregate_id=? AND event_type=?", followups[0].ID, "ai.agent_run.requested.v1").Count(&enqueueCount).Error; err != nil || enqueueCount != 1 {
		t.Fatalf("follow-up enqueue count=%d err=%v", enqueueCount, err)
	}
	followupProvider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
		}
		if r.URL.Path != "/v1/chat/completions" || json.NewDecoder(r.Body).Decode(&request) != nil {
			t.Error("invalid follow-up model request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		foundEvent := false
		for _, message := range request.Messages {
			body, _ := json.Marshal(message.Content)
			if message.Role == "system" && strings.Contains(string(body), taskType) && strings.Contains(string(body), "completed") {
				foundEvent = true
			}
		}
		if !foundEvent {
			t.Error("follow-up model did not receive task facts")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"id\":\"task-followup\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"后台任务已完成\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer followupProvider.Close()
	followupWorker := exec.Command(os.Args[0], "-test.run=^TestBackgroundTaskWorkerSubprocess$")
	followupWorker.Env = append(os.Environ(), "AINP_TASK_TEST_SCHEMA="+schema, "AINP_TASK_TEST_ID="+detachedTask.ID, "AINP_TASK_TEST_TYPE="+taskType, "AINP_TASK_TEST_RESUME_ONLY=1", "AINP_TASK_TEST_MODEL_URL="+followupProvider.URL, "AINP_TASK_TEST_RUN="+followups[0].ID)
	if output, err := followupWorker.CombinedOutput(); err != nil || !strings.Contains(string(output), "run-resumed") {
		t.Fatalf("independent worker failed to execute follow-up: %v %s", err, output)
	}
	var completedFollowup ai.AgentRun
	if err := fresh().Where("id=?", followups[0].ID).First(&completedFollowup).Error; err != nil || completedFollowup.Status != "completed" {
		t.Fatalf("follow-up Run did not complete: %#v %v", completedFollowup, err)
	}
	var notifications []outbox.Event
	if err := fresh().Where("aggregate_id=? AND event_type=?", detachedTask.ID, "notification.requested.v1").Find(&notifications).Error; err != nil || len(notifications) != 1 || !strings.Contains(string(notifications[0].PayloadJSON), "ai.background_task_finished") {
		t.Fatalf("detached notification missing: %#v %v", notifications, err)
	}
	if err := api.DeliverDetachedTask(ctx, detachedTask.ID); err != nil {
		t.Fatalf("replayed detached delivery failed: %v", err)
	}
	var notificationCount, messageCount int64
	if err := fresh().Model(&outbox.Event{}).Where("aggregate_id=? AND event_type=?", detachedTask.ID, "notification.requested.v1").Count(&notificationCount).Error; err != nil || notificationCount != 1 {
		t.Fatalf("replayed notification count=%d err=%v", notificationCount, err)
	}
	if err := fresh().Model(&ai.ConversationMessage{}).Where("conversation_id=? AND idempotency_key=?", detachedConv.ID, "background-task:"+detachedTask.ID).Count(&messageCount).Error; err != nil || messageCount != 1 {
		t.Fatalf("replayed message count=%d err=%v", messageCount, err)
	}
	if err := fresh().Model(&ai.AgentRun{}).Where("conversation_id=? AND idempotency_key=?", detachedConv.ID, key).Count(&messageCount).Error; err != nil || messageCount != 1 {
		t.Fatalf("replayed follow-up count=%d err=%v", messageCount, err)
	}

	// A newer user Run wins, even if its own task result was already delivered.
	manualConv, manualSource := newRun("manual", "completed")
	manualTask, err := api.StartBackgroundTask(ctx, ai.BackgroundTaskStart{TaskType: taskType, Payload: json.RawMessage(`{}`), DeliveryMode: "detached", ConversationID: manualConv.ID, RunID: manualSource.ID, Deadline: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if err := fresh().Model(&ai.BackgroundTask{}).Where("id=?", manualTask.ID).Update("status", "completed").Error; err != nil {
		t.Fatal(err)
	}
	// Keep this fixture insert explicit, like newRun above: copying a partial
	// AgentRun into GORM Create can panic while setting its schema fields.
	if err := fixture.Exec(`INSERT INTO ai_agent_runs (id,tenant_id,user_id,principal_kind,conversation_id,conversation_revision,trigger_message_id,agent_version_id,session_id,auth_version,status,budget_json,idempotency_key,revision,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,now(),now())`,
		"run-manual-new", manualSource.TenantID, manualSource.UserID, manualSource.PrincipalKind, manualConv.ID, manualSource.ConversationRevision, manualSource.TriggerMessageID, manualSource.AgentVersionID, manualSource.SessionID, manualSource.AuthVersion, "running", manualSource.BudgetJSON, "manual-new", 1).Error; err != nil {
		t.Fatal(err)
	}
	if err := api.DeliverDetachedTask(ctx, manualTask.ID); err != nil {
		t.Fatal(err)
	}
	if err := fresh().Model(&ai.AgentRun{}).Where("conversation_id=? AND idempotency_key=?", manualConv.ID, "background-task-followup:"+manualTask.ID).Count(&messageCount).Error; err != nil || messageCount != 0 {
		t.Fatalf("active user Run did not take precedence: count=%d err=%v", messageCount, err)
	}

	archivedConv, archivedRun := newRun("archived", "completed")
	archivedTask, err := api.StartBackgroundTask(ctx, ai.BackgroundTaskStart{TaskType: taskType, Payload: json.RawMessage(`{}`), DeliveryMode: "detached", ConversationID: archivedConv.ID, RunID: archivedRun.ID, Deadline: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if err := fresh().Model(&ai.BackgroundTask{}).Where("id=?", archivedTask.ID).Update("status", "completed").Error; err != nil {
		t.Fatal(err)
	}
	if err := fresh().Model(&conversationpkg.Conversation{}).Where("id=?", archivedConv.ID).Update("status", "archived").Error; err != nil {
		t.Fatal(err)
	}
	if err := api.DeliverDetachedTask(ctx, archivedTask.ID); err != nil {
		t.Fatal(err)
	}
	if err := fresh().Model(&ai.AgentRun{}).Where("conversation_id=? AND idempotency_key=?", archivedConv.ID, "background-task-followup:"+archivedTask.ID).Count(&messageCount).Error; err != nil || messageCount != 0 {
		t.Fatalf("archived conversation started follow-up: count=%d err=%v", messageCount, err)
	}

	disabledConv, disabledRun := newRun("disabled", "completed")
	disabledTask, err := api.StartBackgroundTask(ctx, ai.BackgroundTaskStart{TaskType: taskType, Payload: json.RawMessage(`{}`), DeliveryMode: "detached", ConversationID: disabledConv.ID, RunID: disabledRun.ID, Deadline: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if err := fresh().Model(&ai.BackgroundTask{}).Where("id=?", disabledTask.ID).Update("status", "completed").Error; err != nil {
		t.Fatal(err)
	}
	if err := fresh().Model(&agentpkg.Agent{}).Where("id=?", disabledConv.AgentID).Update("status", "disabled").Error; err != nil {
		t.Fatal(err)
	}
	if err := api.DeliverDetachedTask(ctx, disabledTask.ID); err != nil {
		t.Fatal(err)
	}
	if err := fresh().Model(&ai.AgentRun{}).Where("conversation_id=? AND idempotency_key=?", disabledConv.ID, "background-task-followup:"+disabledTask.ID).Count(&messageCount).Error; err != nil || messageCount != 0 {
		t.Fatalf("disabled agent started follow-up: count=%d err=%v", messageCount, err)
	}
	if err := fresh().Model(&agentpkg.Agent{}).Where("id=?", disabledConv.AgentID).Update("status", "enabled").Error; err != nil {
		t.Fatal(err)
	}
	degradedConv, degradedRun := newRun("degraded", "completed")
	degradedTask, err := api.StartBackgroundTask(ctx, ai.BackgroundTaskStart{TaskType: taskType, Payload: json.RawMessage(`{}`), DeliveryMode: "detached", ConversationID: degradedConv.ID, RunID: degradedRun.ID, Deadline: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if err := fresh().Model(&ai.BackgroundTask{}).Where("id=?", degradedTask.ID).Update("status", "failed").Error; err != nil {
		t.Fatal(err)
	}
	limitedDefinitions := outbox.NewDefinitionRegistry()
	if err := limitedDefinitions.Register(outbox.Definition{EventType: "notification.requested.v1", SchemaVersion: 1}); err != nil {
		t.Fatal(err)
	}
	degraded := ai.NewAgentRuntimeService(db, ai.NewConversationService(db, nil), nil, nil, nil, outbox.NewWriter(limitedDefinitions), testTaskAuthorization{}, nil)
	if err := degraded.DeliverDetachedTask(ctx, degradedTask.ID); err != nil {
		t.Fatalf("follow-up failure blocked result delivery: %v", err)
	}
	if err := fresh().Model(&ai.ConversationMessage{}).Where("conversation_id=? AND idempotency_key=?", degradedConv.ID, "background-task:"+degradedTask.ID).Count(&messageCount).Error; err != nil || messageCount != 1 {
		t.Fatalf("degraded result message missing: count=%d err=%v", messageCount, err)
	}
	if err := fresh().Model(&outbox.Event{}).Where("aggregate_id=? AND event_type=?", degradedTask.ID, "notification.requested.v1").Count(&notificationCount).Error; err != nil || notificationCount != 1 {
		t.Fatalf("degraded notification missing: count=%d err=%v", notificationCount, err)
	}
	if err := fresh().Model(&ai.AgentRun{}).Where("conversation_id=? AND idempotency_key=?", degradedConv.ID, "background-task-followup:"+degradedTask.ID).Count(&messageCount).Error; err != nil || messageCount != 0 {
		t.Fatalf("failed follow-up was partly committed: count=%d err=%v", messageCount, err)
	}
	if err := api.DeliverDetachedTask(ctx, degradedTask.ID); err != nil {
		t.Fatalf("replayed delivery did not recover follow-up: %v", err)
	}
	if err := fresh().Model(&ai.AgentRun{}).Where("conversation_id=? AND idempotency_key=?", degradedConv.ID, "background-task-followup:"+degradedTask.ID).Count(&messageCount).Error; err != nil || messageCount != 1 {
		t.Fatalf("replayed follow-up was not created: count=%d err=%v", messageCount, err)
	}

	// Cancellation crosses the API/worker process boundary and must be seen by
	// the executor through its context, with no later completion or retry.
	cancellable, err := api.StartBackgroundTask(ctx, ai.BackgroundTaskStart{TaskType: taskType, Payload: json.RawMessage(`{"wait_for_cancel":true}`), DeliveryMode: "detached", Deadline: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	workerCtx, stopWorker := context.WithTimeout(context.Background(), 10*time.Second)
	defer stopWorker()
	command := exec.CommandContext(workerCtx, os.Args[0], "-test.run=^TestBackgroundTaskWorkerSubprocess$")
	command.Env = append(os.Environ(), "AINP_TASK_TEST_SCHEMA="+schema, "AINP_TASK_TEST_ID="+cancellable.ID, "AINP_TASK_TEST_TYPE="+taskType, "AINP_TASK_TEST_EXPECT_CANCEL=1")
	var output bytes.Buffer
	command.Stdout, command.Stderr = &output, &output
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		var current ai.BackgroundTask
		if err := fresh().Where("id=?", cancellable.ID).First(&current).Error; err != nil {
			t.Fatal(err)
		}
		if current.Status == "running" && current.Progress == 60 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("worker did not begin cancellable task: %#v", current)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, err := api.CancelBackgroundTask(ctx, ai.BackgroundTaskIDRequest{ID: cancellable.ID}); err != nil {
		t.Fatal(err)
	}
	if err := command.Wait(); err != nil || !strings.Contains(output.String(), "task-cancelled") {
		t.Fatalf("worker did not cooperate with cancellation: %v %s", err, output.String())
	}
	var cancelled ai.BackgroundTask
	if err := fresh().Where("id=?", cancellable.ID).First(&cancelled).Error; err != nil || cancelled.Status != "cancelled" || cancelled.Attempt != 1 {
		t.Fatalf("cancelled task was retried or completed: %#v %v", cancelled, err)
	}
}

func fakeTaskExecutor(ctx context.Context, payload json.RawMessage, reporter job.Reporter) (string, string, error) {
	if err := reporter.Progress(ctx, 60, "working"); err != nil {
		return "", "", err
	}
	var input struct {
		WaitForCancel bool `json:"wait_for_cancel"`
	}
	if err := json.Unmarshal(payload, &input); err != nil {
		return "", "", err
	}
	if input.WaitForCancel {
		<-ctx.Done()
		return "", "", ctx.Err()
	}
	return "", "Fake task complete", nil
}

type testTaskAuthorization struct{}

func (testTaskAuthorization) LoadAuthorization(_ context.Context, request auth.AuthorizationRequest) (*auth.AuthorizationSnapshot, error) {
	return &auth.AuthorizationSnapshot{TenantID: request.TenantID, Principal: request.Principal, PrincipalID: request.PrincipalID, SessionID: request.SessionID, AuthVersion: request.AuthVersion, Audience: request.Audience, ClientSurface: request.ClientSurface}, nil
}

type testTaskReporter struct{}

func (testTaskReporter) Progress(context.Context, int, string) error { return nil }
func (testTaskReporter) SetResultRef(context.Context, string) error  { return nil }
