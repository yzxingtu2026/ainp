package tests

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/config"
	"github.com/yzxingtu2026/ainp/platform/modules/operations"
)

type operationsDeliveryFixture struct{}

func (operationsDeliveryFixture) List(context.Context, json.RawMessage) (any, error) {
	return map[string]any{}, nil
}
func (operationsDeliveryFixture) Get(context.Context, json.RawMessage) (any, error) {
	return map[string]any{}, nil
}
func (operationsDeliveryFixture) Retry(context.Context, json.RawMessage) (any, error) {
	return map[string]any{}, nil
}

func TestOperationsActionsExposeGovernedAIContracts(t *testing.T) {
	application := app.New(&config.Config{}, nil, nil, nil)
	if err := operations.Register(application, operationsDeliveryFixture{}); err != nil {
		t.Fatal(err)
	}
	readActions := []string{
		operations.ActionJobList, operations.ActionJobGet,
		operations.ActionOutboxList, operations.ActionOutboxSummary, operations.ActionOutboxListDeliveries,
		operations.ActionNotificationDeliveryList, operations.ActionNotificationDeliveryGet,
		operations.ActionAuditLogList, operations.ActionAuditLogGet,
	}
	mutationActions := []string{
		operations.ActionJobCancel, operations.ActionJobRetry,
		operations.ActionOutboxRetry, operations.ActionNotificationDeliveryRetry,
	}
	for _, actionID := range readActions {
		assertOperationsAIContract(t, application, actionID, false)
	}
	for _, actionID := range mutationActions {
		assertOperationsAIContract(t, application, actionID, true)
		registered, _ := application.Actions.Get(actionID)
		var schema struct {
			Properties map[string]json.RawMessage `json:"properties"`
		}
		if err := json.Unmarshal(registered.Meta.AI.InputSchema, &schema); err != nil {
			t.Fatal(err)
		}
		for _, forbidden := range []string{"payload", "payload_json", "metadata", "job_type"} {
			if _, leaked := schema.Properties[forbidden]; leaked {
				t.Fatalf("operations mutation %s must not accept %s", actionID, forbidden)
			}
		}
	}
	for actionID, required := range map[string]string{
		operations.ActionJobCancel:                 "id",
		operations.ActionJobRetry:                  "id",
		operations.ActionOutboxRetry:               "event_id",
		operations.ActionNotificationDeliveryRetry: "id",
	} {
		registered, _ := application.Actions.Get(actionID)
		assertSchemaRequired(t, registered.Meta.AI.InputSchema, required)
	}
	projected, err := (&aitool.ActionProvider{Actions: application.Actions}).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	projectedActions := make(map[string]bool, len(projected))
	for _, definition := range projected {
		projectedActions[definition.RuntimeRef] = true
	}
	for _, actionID := range append(readActions, mutationActions...) {
		if !projectedActions[actionID] {
			t.Fatalf("operations Action was not projected from Action Registry: %s", actionID)
		}
	}
}

func TestRunnerDeleteGovernanceContract(t *testing.T) {
	application := app.New(&config.Config{}, nil, nil, nil)
	if err := operations.Register(application, nil); err != nil {
		t.Fatal(err)
	}
	registered, ok := application.Actions.Get("operations.runner_delete")
	if !ok {
		t.Fatal("missing runner delete Action")
	}
	m := registered.Meta
	if m.HTTP == nil || m.HTTP.Method != "POST" || m.HTTP.Path != "/api/v1/operations/runners/delete" || !m.ShouldAudit() || m.PermissionCode(registered.ID) != registered.ID {
		t.Fatalf("incorrect governance metadata: %+v", m)
	}
	if m.AI == nil || !m.AI.ExposeTool || m.AI.SideEffect != "destructive" || m.AI.Risk != "high" || !m.AI.RequiresConfirmation {
		t.Fatalf("unsafe AI metadata: %+v", m.AI)
	}
	assertSchemaRequired(t, m.AI.InputSchema, "id")
}

func TestRunnerDetailReusesListPermission(t *testing.T) {
	application := app.New(&config.Config{}, nil, nil, nil)
	if err := operations.Register(application, nil); err != nil {
		t.Fatal(err)
	}
	const id = "operations.runner_get"
	registered, ok := application.Actions.Get(id)
	m := registered.Meta
	if !ok || m.HTTP == nil || m.HTTP.Path != "/api/v1/operations/runners/get" || m.HTTP.Method != "POST" ||
		m.PermissionCode(id) != "operations.runner_list" || m.ShouldAudit() || m.AI == nil || m.AI.SideEffect != "read" {
		t.Fatal("invalid runner detail metadata")
	}
	assertSchemaRequired(t, m.AI.InputSchema, "id")
	for _, item := range application.Menus.List() {
		if item.BindAction == id {
			if item.Path != "/ai/runners/:id" || item.Component != "ai/runner-detail" || !item.HideInMenu || item.Permission != m.PermissionCode(id) {
				t.Fatal("invalid runner detail route")
			}
			return
		}
	}
	t.Fatal("missing hidden runner detail route")
}
