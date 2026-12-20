package model

import (
	"context"
	"errors"
	"slices"

	modelapi "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
)

// AgentOutputModel shares the direct adapter's ordered strategy selection.
// The workflow also supplies a format instruction and validates the last turn,
// so a deployment without a compatible native format needs no second call.
func (m *ChatModel) AgentOutputModel(req aimodelruntime.GenerateRequest, withTools bool) (modelapi.BaseChatModel, []modelapi.Option, error) {
	base := m.EinoModel()
	resolved := m.resolved
	if withTools {
		strategies := slices.Clone(resolved.Capabilities.StructuredOutputStrategies)
		resolved.Capabilities.StructuredOutputStrategies = slices.DeleteFunc(strategies, func(s aimodel.StructuredOutputStrategy) bool {
			return s == aimodel.StructuredOutputResponseOnlyFunction
		})
	}
	strategy, err := SelectStructuredOutputStrategy(&resolved, req.StructuredOutput)
	var runtimeErr *aimodelruntime.RuntimeError
	if errors.As(err, &runtimeErr) && runtimeErr.Category == aimodelruntime.ErrorCapabilityNotSupported {
		return base, nil, nil
	}
	if err != nil || strategy == "" {
		return base, nil, err
	}
	opts, err := m.outputOptions(req, strategy)
	if strategy == aimodel.StructuredOutputResponseOnlyFunction {
		base = responseOnlyModel{base, req.StructuredOutput.Name}
	}
	return base, opts, err
}

// Consume the complete response-only function inside the adapter, before ADK
// can dispatch it as an executable tool or expose partial arguments.
type responseOnlyModel struct {
	modelapi.BaseChatModel
	name string
}

func (m responseOnlyModel) answer(msg *schema.Message, err error) (*schema.Message, error) {
	if err != nil {
		return nil, err
	}
	// Let the shared turn recovery handle a text-only protocol envelope.
	if msg != nil && len(msg.ToolCalls) == 0 && einoadapter.IsTextToolCall(msg.Content) {
		return msg, nil
	}
	if msg == nil || len(msg.ToolCalls) != 1 || msg.ToolCalls[0].Function.Name != m.name || msg.Content != "" {
		return nil, structuredMismatch("provider did not call the response function")
	}
	out := *msg
	out.Content = msg.ToolCalls[0].Function.Arguments
	out.ToolCalls = nil
	return &out, nil
}
func (m responseOnlyModel) Generate(ctx context.Context, in []*schema.Message, opts ...modelapi.Option) (*schema.Message, error) {
	return m.answer(m.BaseChatModel.Generate(ctx, in, opts...))
}
func (m responseOnlyModel) Stream(ctx context.Context, in []*schema.Message, opts ...modelapi.Option) (*schema.StreamReader[*schema.Message], error) {
	stream, err := m.BaseChatModel.Stream(ctx, in, opts...)
	if err != nil {
		return nil, err
	}
	answer, err := m.answer(schema.ConcatMessageStream(stream))
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{answer}), nil
}
