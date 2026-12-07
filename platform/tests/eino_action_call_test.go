package tests

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/fixture"
	"github.com/yzxingtu2026/ainp/platform/framework/prompt"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/tooling"
)

func TestUnwrapActionCall(t *testing.T) {
	args := json.RawMessage(`{"tool_id":"action:system.role_delete","arguments":{"id":"r1"}}`)
	for _, name := range []string{tooling.ActionCallToolID, tooling.ModelToolName(tooling.ActionCallToolID)} {
		realID, inner, dispatched := tooling.UnwrapActionCall(name, args)
		if !dispatched || realID != "action:system.role_delete" || string(inner) != `{"id":"r1"}` {
			t.Fatalf("dispatcher %s not unwrapped: id=%q inner=%s dispatched=%v", name, realID, inner, dispatched)
		}
	}
	if realID, _, dispatched := tooling.UnwrapActionCall(tooling.ActionCallToolID, json.RawMessage(`{"arguments":{}}`)); !dispatched || realID != "" {
		t.Fatalf("invalid dispatcher input must be flagged: id=%q dispatched=%v", realID, dispatched)
	}
	if _, _, dispatched := tooling.UnwrapActionCall("action__system_role_list", args); dispatched {
		t.Fatal("non-dispatcher call must not be unwrapped")
	}
}

// The dispatcher is projected natively so models that refuse to call tools
// outside the native tool list can still reach every action through it.
func TestEinoActionCallDispatcherReachesExecution(t *testing.T) {
	dispatcherArgs := `{"tool_id":"action:system.role_delete","arguments":{"id":"r1"}}`
	var executed []aimodelruntime.OutputItem
	_, err := einoadapter.RunAgentTurn(context.Background(),
		fixture.NewScriptedTurnModel(tooling.ModelToolName(tooling.ActionCallToolID), dispatcherArgs),
		aimodelruntime.GenerateRequest{ModelAlias: "test", Instructions: "test"},
		[]aimodelruntime.ToolDefinition{{Name: tooling.ModelToolName(tooling.ActionCallToolID), Parameters: json.RawMessage(`{"type":"object"}`)}},
		einoadapter.MiddlewareConfig{ContextWindowTokens: 100000},
		einoadapter.TurnCallbacks{
			AfterModel: func(context.Context, aimodelruntime.GenerateResponse) error { return nil },
			ExecuteTool: func(_ context.Context, call aimodelruntime.OutputItem) error {
				executed = append(executed, call)
				return nil
			},
		})
	if err != nil {
		t.Fatalf("dispatcher turn failed: %v", err)
	}
	if len(executed) != 1 || executed[0].ToolName != tooling.ModelToolName(tooling.ActionCallToolID) || string(executed[0].Arguments) != dispatcherArgs {
		t.Fatalf("projected dispatcher did not reach execution: %#v", executed)
	}
	realID, inner, dispatched := tooling.UnwrapActionCall(executed[0].ToolName, executed[0].Arguments)
	if !dispatched || realID != "action:system.role_delete" || string(inner) != `{"id":"r1"}` {
		t.Fatalf("dispatcher call did not unwrap to the real action: id=%q inner=%s", realID, inner)
	}
}

func TestActionCallDispatcherIsContractRequired(t *testing.T) {
	if err := prompt.LoadDir("../prompts"); err != nil {
		t.Fatal(err)
	}
	registry, err := ai.NewBuiltinAgentContractRegistry()
	if err != nil {
		t.Fatal(err)
	}
	contract, ok := registry.Get("system.operations", "1.0.0")
	if !ok || !slices.Contains(contract.RequiredToolSelectors, tooling.ActionCallToolID) {
		t.Fatalf("dispatcher must be a required projected tool: %#v", contract.RequiredToolSelectors)
	}
}
