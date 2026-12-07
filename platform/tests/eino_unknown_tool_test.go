package tests

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/fixture"
)

// A tool name outside the current projection must reach the governed ExecuteTool
// fallback (recoverable tool_unavailable / auto-activation) instead of failing
// the whole turn inside the eino ToolsNode.
func TestEinoUnknownToolRoutesToGovernedFallback(t *testing.T) {
	var executed []aimodelruntime.OutputItem
	result, err := einoadapter.RunAgentTurn(context.Background(),
		fixture.NewScriptedTurnModel("action__system_role_create", `{"code":"demo"}`),
		aimodelruntime.GenerateRequest{ModelAlias: "test", Instructions: "test"},
		[]aimodelruntime.ToolDefinition{{Name: "demo_hello", Parameters: json.RawMessage(`{"type":"object"}`)}},
		einoadapter.MiddlewareConfig{ContextWindowTokens: 100000},
		einoadapter.TurnCallbacks{
			AfterModel: func(context.Context, aimodelruntime.GenerateResponse) error { return nil },
			ExecuteTool: func(_ context.Context, call aimodelruntime.OutputItem) error {
				executed = append(executed, call)
				return nil
			},
		})
	if err != nil {
		t.Fatalf("unknown tool killed the turn: %v", err)
	}
	if len(executed) != 1 || executed[0].ToolName != "action__system_role_create" || executed[0].ToolCallID != "call-scripted-1" || string(executed[0].Arguments) != `{"code":"demo"}` {
		t.Fatalf("governed fallback did not receive the unknown call: %#v", executed)
	}
	if result.Interrupted {
		t.Fatal("unexpected interrupt")
	}
}
