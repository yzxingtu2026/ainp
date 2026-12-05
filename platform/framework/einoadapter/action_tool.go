package einoadapter

import (
	"context"
	"encoding/gob"
	"encoding/json"
	"fmt"
	"time"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
	"github.com/eino-contrib/jsonschema"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
)

// ActionToolGateway is implemented by the governed ToolService bridge. The
// adapter never invokes an Action registry or executor directly.
type ActionToolGateway interface {
	Invoke(context.Context, string, string, json.RawMessage) (*aitool.Result, error)
	ResolveConfirmation(context.Context, string) (*aitool.Result, bool, error)
}

type actionInterruptState struct {
	ConfirmationID string
	ToolID         string
	ExpiresAt      time.Time
}

func init() { gob.Register(actionInterruptState{}) }

// ActionTool adapts a projected Action to Eino's InvokableTool. Its gateway
// reloads the Scope and Handle for every call, preserving ToolService checks.
type ActionTool struct {
	Definition aitool.Definition
	ModelName  string
	Gateway    ActionToolGateway
}

var _ tool.InvokableTool = (*ActionTool)(nil)

func (t *ActionTool) Info(context.Context) (*schema.ToolInfo, error) {
	if t == nil || t.Gateway == nil || t.Definition.Source != aitool.SourceAction || t.Definition.Status != "enabled" || t.ModelName == "" {
		return nil, fmt.Errorf("governed Action tool is not configured")
	}
	var parameters jsonschema.Schema
	if err := json.Unmarshal(t.Definition.InputSchema, &parameters); err != nil {
		return nil, fmt.Errorf("invalid Action tool schema: %w", err)
	}
	return &schema.ToolInfo{Name: t.ModelName, Desc: t.Definition.DescriptionForLLM, ParamsOneOf: schema.NewParamsOneOfByJSONSchema(&parameters)}, nil
}

func (t *ActionTool) InvokableRun(ctx context.Context, arguments string, _ ...tool.Option) (string, error) {
	if _, err := t.Info(ctx); err != nil {
		return "", err
	}
	wasInterrupted, hasState, state := tool.GetInterruptState[actionInterruptState](ctx)
	if wasInterrupted {
		if !hasState || state.ConfirmationID == "" || state.ToolID != t.Definition.ID {
			return "", fmt.Errorf("Action confirmation checkpoint is invalid")
		}
		result, ready, err := t.Gateway.ResolveConfirmation(ctx, state.ConfirmationID)
		if err != nil {
			return "", err
		}
		if !ready {
			return "", tool.StatefulInterrupt(ctx, "Action confirmation is still pending", state)
		}
		return encodeActionToolResult(result)
	}
	if !json.Valid([]byte(arguments)) || len(arguments) == 0 || arguments[0] != '{' {
		return "", fmt.Errorf("Action tool arguments must be a JSON object")
	}
	result, err := t.Gateway.Invoke(ctx, t.Definition.ID, compose.GetToolCallID(ctx), json.RawMessage(arguments))
	if err != nil {
		return "", err
	}
	if result == nil {
		return "", fmt.Errorf("Action tool returned no result")
	}
	if result.Status == aitool.ResultStatusConfirmationRequired {
		confirmation, ok := result.Data.(ActionConfirmation)
		if !ok || confirmation.ID == "" || confirmation.ExpiresAt.IsZero() {
			return "", fmt.Errorf("Action confirmation is invalid")
		}
		state := actionInterruptState{ConfirmationID: confirmation.ID, ToolID: t.Definition.ID, ExpiresAt: confirmation.ExpiresAt}
		return "", tool.StatefulInterrupt(ctx, "Action requires user confirmation", state)
	}
	return encodeActionToolResult(result)
}

// ActionConfirmation is the only confirmation data retained in the checkpoint.
// Arguments remain in the ToolService's existing tenant-scoped table.
type ActionConfirmation struct {
	ID        string
	ExpiresAt time.Time
}

func encodeActionToolResult(result *aitool.Result) (string, error) {
	if result == nil || result.Status == aitool.ResultStatusConfirmationRequired {
		return "", fmt.Errorf("Action result is not terminal")
	}
	b, err := json.Marshal(result)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
