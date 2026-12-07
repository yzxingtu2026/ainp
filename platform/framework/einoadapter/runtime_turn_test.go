package einoadapter

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
)

type scriptedTurnModel struct{}

func (scriptedTurnModel) Generate(_ context.Context, input []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	for _, m := range input {
		if m.Role == schema.Tool {
			return schema.AssistantMessage("recovered", nil), nil
		}
	}
	return schema.AssistantMessage("", []schema.ToolCall{{ID: "call-unknown-1", Type: "function",
		Function: schema.FunctionCall{Name: "action__system_role_create", Arguments: `{"code":"demo"}`}}}), nil
}

func (m scriptedTurnModel) Stream(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	out, err := m.Generate(ctx, input, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{out}), nil
}

type scriptedRuntimeModel struct{ native model.BaseChatModel }

func (m scriptedRuntimeModel) Generate(context.Context, aimodelruntime.GenerateRequest) (*aimodelruntime.GenerateResponse, error) {
	panic("not used by RunAgentTurn")
}
func (m scriptedRuntimeModel) Stream(context.Context, aimodelruntime.GenerateRequest) (aimodelruntime.EventStream, error) {
	panic("not used by RunAgentTurn")
}
func (m scriptedRuntimeModel) EinoModel() model.BaseChatModel { return m.native }
func (m scriptedRuntimeModel) EinoInput(aimodelruntime.GenerateRequest) ([]*schema.Message, error) {
	return []*schema.Message{schema.UserMessage("创建演示角色")}, nil
}

// A tool name outside the current projection must reach the governed ExecuteTool
// fallback (recoverable tool_unavailable / rehydrate guidance) instead of
// failing the whole turn inside the eino ToolsNode.
func TestRunAgentTurnUnknownToolRoutesToGovernedFallback(t *testing.T) {
	var executed []aimodelruntime.OutputItem
	result, err := RunAgentTurn(context.Background(),
		scriptedRuntimeModel{native: scriptedTurnModel{}},
		aimodelruntime.GenerateRequest{ModelAlias: "test", Instructions: "test"},
		[]aimodelruntime.ToolDefinition{{Name: "demo_hello", Parameters: json.RawMessage(`{"type":"object"}`)}},
		MiddlewareConfig{ContextWindowTokens: 100000},
		TurnCallbacks{
			AfterModel: func(context.Context, aimodelruntime.GenerateResponse) error { return nil },
			ExecuteTool: func(_ context.Context, call aimodelruntime.OutputItem) error {
				executed = append(executed, call)
				return nil
			},
		})
	if err != nil {
		t.Fatalf("unknown tool killed the turn: %v", err)
	}
	if len(executed) != 1 || executed[0].ToolName != "action__system_role_create" || executed[0].ToolCallID != "call-unknown-1" || string(executed[0].Arguments) != `{"code":"demo"}` {
		t.Fatalf("governed fallback did not receive the unknown call: %#v", executed)
	}
	if result.Interrupted {
		t.Fatal("unexpected interrupt")
	}
}