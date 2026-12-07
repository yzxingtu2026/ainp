package fixture

import (
	"context"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
)

// NewScriptedTurnModel emits one tool call with the given name and arguments,
// then completes with text once a tool result appears in the input.
func NewScriptedTurnModel(toolName, arguments string) einoadapter.RuntimeModel {
	return scriptedRuntimeModel{native: scriptedTurnModel{toolName: toolName, arguments: arguments}}
}

type scriptedTurnModel struct{ toolName, arguments string }

func (m scriptedTurnModel) Generate(_ context.Context, input []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	for _, message := range input {
		if message.Role == schema.Tool {
			return schema.AssistantMessage("recovered", nil), nil
		}
	}
	return schema.AssistantMessage("", []schema.ToolCall{{ID: "call-scripted-1", Type: "function",
		Function: schema.FunctionCall{Name: m.toolName, Arguments: m.arguments}}}), nil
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
	return []*schema.Message{schema.UserMessage("scripted turn")}, nil
}
