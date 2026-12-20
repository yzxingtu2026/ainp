package einoadapter

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	claude "github.com/cloudwego/eino-ext/components/model/claude"
	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/adk/middlewares/summarization"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
	jsonschema "github.com/eino-contrib/jsonschema"
	"github.com/yzxingtu2026/ainp/platform/framework/aiagentruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
)

// RuntimeModel exposes the native Eino model and the canonical message codec.
// Implementations still resolve tenant aliases through Model Runtime.
type RuntimeModel interface {
	ChatModel
	EinoModel() model.BaseChatModel
	EinoInput(aimodelruntime.GenerateRequest) ([]*schema.Message, error)
}

type TurnCallbacks struct {
	ToolCallRepetition      *aiagentruntime.ToolCallRepetition
	AfterModel              func(context.Context, aimodelruntime.GenerateResponse) error
	AfterModelWithReasoning func(context.Context, aimodelruntime.GenerateResponse, string) error
	ExecuteTool             func(context.Context, aimodelruntime.OutputItem) error
	OnDelta                 func(context.Context, string) error
	OnReasoningDelta        func(context.Context, string) error
}

type TurnResult struct {
	Response    aimodelruntime.GenerateResponse
	Interrupted bool
}

// turnResultHandler captures the agent's model output through the interface-based
// middleware hook (the deprecated AgentMiddleware.AfterChatModel is removed upstream).
type turnResultHandler struct {
	*adk.BaseChatModelAgentMiddleware
	request        aimodelruntime.GenerateRequest
	callbacks      TurnCallbacks
	result         *TurnResult
	toolsWithdrawn bool
}

func (h *turnResultHandler) AfterModelRewriteState(ctx context.Context, state *adk.ChatModelAgentState, _ *adk.ModelContext) (context.Context, *adk.ChatModelAgentState, error) {
	if len(state.Messages) == 0 {
		return ctx, state, fmt.Errorf("agent model returned no message")
	}
	message := state.Messages[len(state.Messages)-1]
	if h.toolsWithdrawn && len(message.ToolCalls) != 0 {
		return ctx, state, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorResponseMismatch, Message: "model requested a tool on a tool-free turn"}
	}
	response := responseFromEino(message, h.request)
	h.result.Response = response
	if h.callbacks.ToolCallRepetition != nil {
		// Crossing the threshold steers the next turn to wrap up; it never
		// aborts the loop, so the model still concludes naturally.
		h.callbacks.ToolCallRepetition.Check(response.Output)
	}
	if h.callbacks.AfterModelWithReasoning != nil {
		return ctx, state, h.callbacks.AfterModelWithReasoning(ctx, response, reasoningFromEino(message))
	}
	return ctx, state, h.callbacks.AfterModel(ctx, response)
}

type turnModel struct {
	model   model.BaseChatModel
	output  *int64
	options []model.Option
	window  int
}

// Count the actual Eino projection after reduction/summary, including tools.
func (m turnModel) checkWindow(messages []*schema.Message, options []model.Option) error {
	if m.window == 0 {
		return nil
	}
	common := model.GetCommonOptions(nil, options...)
	tokens, err := estimateStateTokens(&summarization.TokenCounterInput{Messages: messages, Tools: common.Tools})
	if err != nil || tokens > m.window {
		return fmt.Errorf("模型请求超出可用上下文窗口")
	}
	return nil
}

func (m turnModel) Generate(ctx context.Context, messages []*schema.Message, options ...model.Option) (*schema.Message, error) {
	if err := m.checkWindow(messages, options); err != nil {
		return nil, err
	}
	options = append(options, m.options...)
	if m.output != nil {
		options = append(options, model.WithMaxTokens(int(*m.output)))
	}
	return m.model.Generate(ctx, messages, options...)
}

func (m turnModel) Stream(ctx context.Context, messages []*schema.Message, options ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	if err := m.checkWindow(messages, options); err != nil {
		return nil, err
	}
	options = append(options, m.options...)
	if m.output != nil {
		options = append(options, model.WithMaxTokens(int(*m.output)))
	}
	return m.model.Stream(ctx, messages, options...)
}

type governedTool struct {
	definition aimodelruntime.ToolDefinition
	execute    func(context.Context, aimodelruntime.OutputItem) error
}

var _ tool.InvokableTool = (*governedTool)(nil)

func (t *governedTool) Info(context.Context) (*schema.ToolInfo, error) {
	var parameters jsonschema.Schema
	if err := json.Unmarshal(t.definition.Parameters, &parameters); err != nil {
		return nil, fmt.Errorf("invalid projected tool schema: %w", err)
	}
	return &schema.ToolInfo{Name: t.definition.Name, Desc: t.definition.Description,
		ParamsOneOf: schema.NewParamsOneOfByJSONSchema(&parameters)}, nil
}

func (t *governedTool) InvokableRun(ctx context.Context, arguments string, _ ...tool.Option) (string, error) {
	call := aimodelruntime.OutputItem{Type: aimodelruntime.PartToolCall,
		ToolCallID: compose.GetToolCallID(ctx), ToolName: t.definition.Name, Arguments: json.RawMessage(arguments)}
	if err := t.execute(ctx, call); err != nil {
		return "", err
	}
	return `{"status":"completed"}`, nil
}

// RunAgentTurn uses an ADK ChatModelAgent and Runner for one model/tool turn.
// All tools return directly so the caller can refresh the governed projection
// before the next model call (tool.search may have activated new definitions).
func RunAgentTurn(ctx context.Context, runtimeModel RuntimeModel, request aimodelruntime.GenerateRequest, tools []aimodelruntime.ToolDefinition, middleware MiddlewareConfig, callbacks TurnCallbacks) (TurnResult, error) {
	var result TurnResult
	if runtimeModel == nil || (callbacks.AfterModel == nil && callbacks.AfterModelWithReasoning == nil) || callbacks.ExecuteTool == nil {
		return result, fmt.Errorf("agent turn configuration is incomplete")
	}
	if request.TimeoutMS > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(request.TimeoutMS)*time.Millisecond)
		defer cancel()
	}
	input, err := runtimeModel.EinoInput(request)
	if err != nil {
		return result, err
	}
	native := turnModel{model: runtimeModel.EinoModel(), output: request.MaxOutputTokens}
	if middleware.CheckModelWindow {
		native.window = middleware.ContextWindowTokens
	}
	if configurable, ok := runtimeModel.(interface {
		ReasoningOptions(aimodelruntime.GenerateRequest) ([]model.Option, error)
	}); ok {
		native.options, err = configurable.ReasoningOptions(request)
		if err != nil {
			return result, err
		}
	}
	if request.TopP != nil {
		native.options = append(native.options, model.WithTopP(float32(*request.TopP)))
	}
	if request.Temperature != nil {
		native.options = append(native.options, model.WithTemperature(float32(*request.Temperature)))
	}
	handlers, err := middleware.handlers(ctx, native)
	if err != nil {
		return result, err
	}
	handlers = append(handlers, &turnResultHandler{BaseChatModelAgentMiddleware: &adk.BaseChatModelAgentMiddleware{}, request: request, callbacks: callbacks, result: &result, toolsWithdrawn: !request.EnableTools && len(tools) == 0})
	// Apply the final-answer contract only to the agent, never to the summarizer.
	if request.StructuredOutput != nil {
		if adapter, ok := runtimeModel.(interface {
			AgentOutputModel(aimodelruntime.GenerateRequest, bool) (model.BaseChatModel, []model.Option, error)
		}); ok {
			base, options, err := adapter.AgentOutputModel(request, len(tools) > 0)
			if err != nil {
				return result, err
			}
			native.model = base
			native.options = append(native.options, options...)
		}
	}
	projected := make([]tool.BaseTool, 0, len(tools))
	returnDirectly := make(map[string]bool, len(tools))
	for _, definition := range tools {
		if definition.Name == "" {
			return result, fmt.Errorf("projected tool name is empty")
		}
		projected = append(projected, &governedTool{definition: definition, execute: callbacks.ExecuteTool})
		returnDirectly[definition.Name] = true
	}
	agent, err := adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{
		Name: "ainp_runtime", Instruction: request.Instructions, Model: native,
		// alpha.35's default input builder removes the first system message as
		// stale session history. Our canonical input is rebuilt for every turn;
		// that message may be a current trusted attachment manifest.
		GenModelInput: func(_ context.Context, instruction string, input *adk.AgentInput) ([]*schema.Message, error) {
			messages := make([]*schema.Message, 0, len(input.Messages)+1)
			if instruction != "" {
				messages = append(messages, schema.SystemMessage(instruction))
			}
			return append(messages, input.Messages...), nil
		},
		ToolsConfig: adk.ToolsConfig{ToolsNodeConfig: compose.ToolsNodeConfig{Tools: projected, ExecuteSequentially: true,
			// Unknown names must reach the governed fallback (tool_unavailable /
			// auto-activation) instead of killing the turn inside ToolsNode.
			UnknownToolsHandler: func(ctx context.Context, name, arguments string) (string, error) {
				call := aimodelruntime.OutputItem{Type: aimodelruntime.PartToolCall,
					ToolCallID: compose.GetToolCallID(ctx), ToolName: name, Arguments: json.RawMessage(arguments)}
				if err := callbacks.ExecuteTool(ctx, call); err != nil {
					return "", err
				}
				return `{"status":"completed"}`, nil
			}}, ReturnDirectly: returnDirectly},
		Handlers: handlers,
	})
	if err != nil {
		return result, err
	}
	runner := adk.NewRunner(ctx, adk.RunnerConfig{Agent: agent, EnableStreaming: true})
	ctx = WithInvocationMetadata(ctx, request.ModelAlias, request.Metadata)
	iter := runner.Run(ctx, input)
	for event, ok := iter.Next(); ok; event, ok = iter.Next() {
		if event.Err != nil {
			return result, classifyTurnProviderError(runtimeModel, event.Err)
		}
		if event.Action != nil && event.Action.Interrupted != nil {
			result.Interrupted = true
		}
		if event.Output == nil || event.Output.MessageOutput == nil {
			continue
		}
		output := event.Output.MessageOutput
		if output.MessageStream == nil {
			continue
		}
		for {
			chunk, receiveErr := output.MessageStream.Recv()
			if receiveErr == io.EOF {
				break
			}
			if receiveErr != nil {
				output.MessageStream.Close()
				return result, classifyTurnProviderError(runtimeModel, receiveErr)
			}
			if output.Role != schema.Assistant || chunk == nil {
				continue
			}
			if reasoning := reasoningFromEino(chunk); reasoning != "" && callbacks.OnReasoningDelta != nil {
				if err := callbacks.OnReasoningDelta(ctx, reasoning); err != nil {
					output.MessageStream.Close()
					return result, err
				}
			}
			if chunk.Content != "" && callbacks.OnDelta != nil {
				if err := callbacks.OnDelta(ctx, chunk.Content); err != nil {
					output.MessageStream.Close()
					return result, err
				}
			}
		}
		output.MessageStream.Close()
	}
	return result, nil
}

func classifyTurnProviderError(runtimeModel RuntimeModel, err error) error {
	if classifier, ok := runtimeModel.(interface{ ClassifyProviderError(error) error }); ok {
		return classifier.ClassifyProviderError(err)
	}
	return err
}

func reasoningFromEino(message *schema.Message) string {
	if message == nil {
		return ""
	}
	if message.ReasoningContent != "" {
		return message.ReasoningContent
	}
	// Claude keeps thinking in its public extra accessor on older component
	// versions. Never inspect the component's private extra keys here.
	thinking, _ := claude.GetThinking(message)
	return thinking
}

func responseFromEino(message *schema.Message, request aimodelruntime.GenerateRequest) aimodelruntime.GenerateResponse {
	response := aimodelruntime.GenerateResponse{Model: aimodelruntime.ModelSummary{Alias: request.ModelAlias, ToolScopeID: request.ToolScopeID}, FinishReason: aimodelruntime.FinishCompleted}
	if message == nil {
		return response
	}
	if message.Content != "" {
		response.Output = append(response.Output, aimodelruntime.OutputItem{Type: aimodelruntime.PartOutputText, Text: message.Content})
	}
	for _, call := range message.ToolCalls {
		response.Output = append(response.Output, aimodelruntime.OutputItem{Type: aimodelruntime.PartToolCall,
			ToolCallID: call.ID, ToolName: call.Function.Name, Arguments: json.RawMessage(call.Function.Arguments)})
	}
	if len(message.ToolCalls) > 0 {
		response.FinishReason = aimodelruntime.FinishToolCall
	}
	if message.ResponseMeta != nil {
		switch message.ResponseMeta.FinishReason {
		case "length", "max_tokens":
			response.FinishReason = aimodelruntime.FinishLength
		case "content_filter", "refusal":
			response.FinishReason = aimodelruntime.FinishContentFilter
		}
		if usage := message.ResponseMeta.Usage; usage != nil {
			input, output, total := int64(usage.PromptTokens), int64(usage.CompletionTokens), int64(usage.TotalTokens)
			response.Usage = aimodelruntime.Usage{InputTokens: &input, OutputTokens: &output, TotalTokens: &total, Reported: true}
		}
	}
	return response
}
