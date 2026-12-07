package tests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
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
	if err := definitions.Register(outbox.Definition{EventType: "ai.background_task.terminal.v1", SchemaVersion: 1}); err != nil {
		t.Fatal(err)
	}
	service := ai.NewAgentRuntimeService(db, nil, nil, nil, nil, outbox.NewWriter(definitions), testTaskAuthorization{}, nil)
	ctx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, TenantID: "tenant-a", PrincipalID: "user-a", Principal: auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: "user-a"}, Realm: auth.RealmTenant})
	if err := service.ExecuteBackgroundTask(ctx, id, testTaskReporter{}); err != nil {
		t.Fatal(err)
	}
	fmt.Print("task-executed")
}

func fakeTaskExecutor(_ context.Context, _ json.RawMessage, reporter job.Reporter) (string, string, error) {
	if err := reporter.Progress(context.Background(), 60, "working"); err != nil {
		return "", "", err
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
