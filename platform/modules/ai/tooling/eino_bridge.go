package tooling

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
)

// NewEinoActionTool projects one Action already authorized in the caller's
// ToolScope. ToolService remains the sole execution and confirmation gateway.
func NewEinoActionTool(ctx context.Context, service *ToolService, scopeID, toolID string) (*einoadapter.ActionTool, error) {
	if service == nil || scopeID == "" {
		return nil, fmt.Errorf("tool service and scope are required")
	}
	projected, err := service.IsProjected(ctx, scopeID, toolID)
	if err != nil {
		return nil, err
	}
	definition, exists := service.Registry().Get(toolID)
	if !projected || !exists || definition.Source != aitool.SourceAction || definition.Status != "enabled" {
		return nil, fmt.Errorf("Action tool is not available in this scope")
	}
	loadedValue, err := service.Load(ctx, ToolLoadRequest{ScopeID: scopeID, ToolIDs: []string{toolID}})
	if err != nil {
		return nil, err
	}
	loaded := loadedValue.(ToolLoadResponse)
	if len(loaded.Tools) != 1 {
		return nil, fmt.Errorf("Action tool is unavailable")
	}
	definition = loaded.Tools[0].Definition
	return &einoadapter.ActionTool{
		Definition: definition,
		ModelName:  modelToolName(toolID),
		Gateway:    &einoActionGateway{service: service, scopeID: scopeID, toolID: toolID, schemaHash: definition.SchemaHash},
	}, nil
}

type einoActionGateway struct {
	service    *ToolService
	scopeID    string
	toolID     string
	schemaHash string
}

func (g *einoActionGateway) Invoke(ctx context.Context, toolID, callID string, arguments json.RawMessage) (*aitool.Result, error) {
	if toolID != g.toolID {
		return nil, fmt.Errorf("Action tool changed")
	}
	loadedValue, err := g.service.Load(ctx, ToolLoadRequest{ScopeID: g.scopeID, ToolIDs: []string{g.toolID}})
	if err != nil {
		return nil, err
	}
	loaded := loadedValue.(ToolLoadResponse)
	if len(loaded.Tools) != 1 || loaded.Tools[0].Definition.SchemaHash != g.schemaHash {
		return nil, fmt.Errorf("Action tool is unavailable")
	}
	if callID == "" {
		callID = uuid.NewString()
	}
	value, err := g.service.Execute(ctx, ToolExecuteRequest{Handle: loaded.Tools[0].Handle, ToolCallID: callID, Arguments: arguments, IdempotencyKey: "eino:" + g.scopeID + ":" + callID})
	if err != nil {
		return nil, err
	}
	result, ok := value.(*aitool.Result)
	if !ok {
		return nil, fmt.Errorf("invalid governed tool result")
	}
	if result.Status == aitool.ResultStatusConfirmationRequired {
		confirmation, ok := result.Data.(ToolConfirmation)
		if !ok {
			return nil, fmt.Errorf("invalid governed confirmation")
		}
		result = &aitool.Result{CallID: result.CallID, Status: result.Status, Summary: result.Summary,
			Data: einoadapter.ActionConfirmation{ID: confirmation.ID, ExpiresAt: confirmation.ExpiresAt}}
	}
	return result, nil
}

func (g *einoActionGateway) ResolveConfirmation(ctx context.Context, confirmationID string) (*aitool.Result, bool, error) {
	actor, err := toolActor(ctx)
	if err != nil {
		return nil, false, err
	}
	var confirmation ToolConfirmation
	if err := g.service.db.WithContext(ctx).Where("id=? AND principal_id=? AND scope_id=? AND tool_id=?", confirmationID, actor.PrincipalID, g.scopeID, g.toolID).First(&confirmation).Error; err != nil {
		return nil, false, err
	}
	scope, err := g.service.scope(ctx, actor, confirmation.ScopeID)
	if err != nil {
		return nil, false, err
	}
	if err := g.service.registry.Refresh(ctx); err != nil {
		return nil, false, err
	}
	definition, exists := g.service.registry.Get(g.toolID)
	if !exists || definition.Status != "enabled" || !scopeAllows(scope, definition) || !toolVisible(actor, definition) {
		return nil, false, fmt.Errorf("Action authorization changed")
	}
	projected, allowed, err := g.service.project(ctx, scope, definition)
	if err != nil || !allowed || projected.SchemaHash != g.schemaHash || confirmation.SchemaHash != g.schemaHash {
		return nil, false, fmt.Errorf("Action authorization or schema changed")
	}
	if time.Now().UTC().After(confirmation.ExpiresAt) && confirmation.Status == ToolConfirmationPending {
		var invocation ToolInvocation
		if err := g.service.db.WithContext(ctx).Where("id=? AND principal_id=? AND scope_id=? AND tool_id=?", confirmation.InvocationID, actor.PrincipalID, g.scopeID, g.toolID).First(&invocation).Error; err != nil {
			return nil, false, err
		}
		result := &aitool.Result{CallID: confirmation.ToolCallID, Status: aitool.ResultStatusFailed,
			Summary: "tool call was not executed because confirmation expired", ErrorCategory: "confirmation_expired"}
		expiredAt := time.Now().UTC()
		err := g.service.finishConfirmedInvocation(ctx, &invocation, &confirmation, result, ToolInvocationFailed, result.ErrorCategory, ToolConfirmationExpired, expiredAt)
		if err != nil {
			var conflict *errs.AppError
			if !errors.As(err, &conflict) || conflict.Code != errs.CodeConflict {
				return nil, false, err
			}
		} else if g.service.onConfirmationDecided != nil {
			confirmation.Status = ToolConfirmationExpired
			confirmation.DecidedAt = &expiredAt
			if err := g.service.onConfirmationDecided(ctx, &confirmation); err != nil {
				return nil, false, err
			}
		}
		if err := g.service.db.WithContext(ctx).Where("id=? AND principal_id=? AND scope_id=? AND tool_id=?", confirmationID, actor.PrincipalID, g.scopeID, g.toolID).First(&confirmation).Error; err != nil {
			return nil, false, err
		}
	}
	if confirmation.Status == ToolConfirmationPending || confirmation.Status == ToolConfirmationApproved {
		return nil, false, nil
	}
	if confirmation.Status != ToolConfirmationConsumed && confirmation.Status != ToolConfirmationRejected && confirmation.Status != ToolConfirmationExpired && confirmation.Status != ToolConfirmationCancelled {
		return nil, false, fmt.Errorf("Action confirmation state is invalid")
	}
	var invocation ToolInvocation
	if err := g.service.db.WithContext(ctx).Where("id=? AND principal_id=? AND scope_id=? AND tool_id=?", confirmation.InvocationID, actor.PrincipalID, g.scopeID, g.toolID).First(&invocation).Error; err != nil {
		return nil, false, err
	}
	var result aitool.Result
	if len(invocation.ResultJSON) != 0 && json.Unmarshal(invocation.ResultJSON, &result) == nil && result.Status != "" {
		return &result, true, nil
	}
	return &aitool.Result{CallID: confirmation.ToolCallID, Status: aitool.ResultStatusFailed, Summary: "tool confirmation ended without execution", ErrorCategory: "confirmation_" + confirmation.Status}, true, nil
}
