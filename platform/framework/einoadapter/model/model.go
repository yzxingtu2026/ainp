// Package model constructs Eino chat models after the tenant resolver selects a deployment.
package model

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/cloudwego/eino-ext/components/model/claude"
	"github.com/cloudwego/eino-ext/components/model/openai"
	modelapi "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	jsonschema "github.com/eino-contrib/jsonschema"
	compatiblesdk "github.com/meguminnnnnnnnn/go-openai"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
)

type Factory struct {
	Recorder einoadapter.InvocationRecorder
}

// Resolve selects a model using the existing tenant-scoped alias and capability
// checks. A caller cannot supply a provider URL or credential through a request.
func (f Factory) Resolve(ctx context.Context, resolver aimodel.Resolver, alias string, features ...aimodel.Feature) (einoadapter.ChatModel, error) {
	if resolver == nil || strings.TrimSpace(alias) == "" {
		return nil, fmt.Errorf("model resolver and alias are required")
	}
	resolved, err := resolver.Resolve(ctx, alias, aimodel.CapabilityRequirements{ModelType: aimodel.ModelTypeChat, Features: features})
	if err != nil {
		return nil, err
	}
	if err := aimodelruntime.CheckChatTarget(ctx, resolved); err != nil {
		return nil, err
	}
	return f.New(ctx, einoadapter.ChatModelConfig{Model: resolved, ModelAlias: alias})
}

func (f Factory) New(ctx context.Context, config einoadapter.ChatModelConfig) (einoadapter.ChatModel, error) {
	m := config.Model
	if m == nil || m.ModelType != aimodel.ModelTypeChat || m.RemoteModelID == "" || m.Credential == "" {
		return nil, fmt.Errorf("resolved chat model is incomplete")
	}
	var native modelapi.BaseChatModel
	switch m.Protocol {
	case aimodel.ProtocolOpenAI:
		native = einoadapter.NewResponsesModel(m.BaseURL, m.RemoteModelID, m.Credential)
	case aimodel.ProtocolAnthropic:
		base := aimodel.AnthropicEndpoint(m.BaseURL)
		cfg := &claude.Config{Model: m.RemoteModelID, APIKey: m.Credential, MaxTokens: 2048}
		if raw, configured := m.Config["thinking_budget_tokens"]; configured {
			budget, ok := raw.(float64)
			if !ok || budget < 1024 || budget != float64(int(budget)) {
				return nil, fmt.Errorf("invalid Anthropic thinking budget")
			}
			cfg.Thinking = &claude.Thinking{Enable: true, BudgetTokens: int(budget)}
		}
		if base != "" {
			cfg.BaseURL = &base
		}
		v, err := claude.NewChatModel(ctx, cfg)
		if err != nil {
			return nil, safeProviderError(err)
		}
		native = v
	case aimodel.ProtocolOpenAICompatible:
		base := aimodel.NormalizeEndpoint(m.BaseURL)
		v, err := openai.NewChatModel(ctx, &openai.ChatModelConfig{BaseURL: base, Model: m.RemoteModelID, APIKey: m.Credential})
		if err != nil {
			return nil, safeProviderError(err)
		}
		native = v
	default:
		return nil, fmt.Errorf("unsupported chat protocol %q", m.Protocol)
	}
	return &ChatModel{native: native, resolved: *m, alias: config.ModelAlias, recorder: f.Recorder}, nil
}

// ChatModel keeps Eino types inside the adapter boundary. It is also usable by
// the later ADK integration without reconstructing a provider client.
type ChatModel struct {
	native   modelapi.BaseChatModel
	resolved aimodel.ResolvedModel
	alias    string
	recorder einoadapter.InvocationRecorder
}

func (m *ChatModel) EinoModel() modelapi.BaseChatModel {
	if m.recorder == nil {
		return m.native
	}
	return &meteredChatModel{native: m.native, resolved: m.resolved, alias: m.alias, recorder: m.recorder}
}

// ReasoningOptions is shared by direct model calls and the ADK turn wrapper.
// The deployment's effective capability is authoritative; provider names and
// model IDs are never used to infer support.
func (m *ChatModel) ReasoningOptions(request aimodelruntime.GenerateRequest) ([]modelapi.Option, error) {
	effort := request.ReasoningEffort
	if effort == "" {
		return nil, nil
	}
	if effort != "off" && effort != "low" && effort != "medium" && effort != "high" {
		return nil, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorInvalidRequest, Message: "invalid reasoning effort"}
	}
	supported := false
	for _, feature := range m.resolved.Capabilities.Features {
		if feature == aimodel.FeatureReasoning {
			supported = true
			break
		}
	}
	if !supported {
		if effort == "off" {
			return nil, nil
		}
		return nil, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorCapabilityNotSupported, Message: "deployment does not support reasoning"}
	}
	budget := aimodelruntime.ThinkingBudget(effort)
	switch m.resolved.Protocol {
	case aimodel.ProtocolOpenAI:
		if effort == "off" {
			// Responses deployments do not all accept "none". An explicit off
			// therefore leaves this provider's default request untouched.
			return nil, nil
		}
		// Responses providers only stream reasoning_summary_text deltas when a
		// summary is requested; effort alone reasons silently without any text.
		return []modelapi.Option{einoadapter.WithResponsesExtraFields(map[string]any{"reasoning": map[string]any{"effort": effort, "summary": "auto"}})}, nil
	case aimodel.ProtocolOpenAICompatible:
		if effort == "off" {
			return []modelapi.Option{openai.WithExtraFields(map[string]any{"enable_thinking": false})}, nil
		}
		return []modelapi.Option{openai.WithExtraFields(map[string]any{"enable_thinking": true, "thinking_budget": budget})}, nil
	case aimodel.ProtocolAnthropic:
		if effort == "off" {
			return []modelapi.Option{claude.WithThinkingConfig(&anthropic.ThinkingConfigParamUnion{OfDisabled: &anthropic.ThinkingConfigDisabledParam{}})}, nil
		}
		if request.MaxOutputTokens != nil && budget >= *request.MaxOutputTokens {
			return nil, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorInvalidRequest, Message: "output token limit is too small for selected thinking effort"}
		}
		return []modelapi.Option{claude.WithThinkingConfig(&anthropic.ThinkingConfigParamUnion{OfEnabled: &anthropic.ThinkingConfigEnabledParam{BudgetTokens: budget}})}, nil
	default:
		return nil, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorCapabilityNotSupported, Message: "reasoning protocol is unavailable"}
	}
}

// EinoInput converts the canonical request with the same multimodal and tool
// pairing rules used by Generate and Stream. ADK supplies tools separately.
func (m *ChatModel) EinoInput(request aimodelruntime.GenerateRequest) ([]*schema.Message, error) {
	request.Instructions = ""
	request.Tools = nil
	if err := m.validateImageLimits(request); err != nil {
		return nil, err
	}
	input, _, err := prepare(request)
	if err != nil {
		return nil, err
	}
	return m.compatibleInput(input), nil
}

func (m *ChatModel) Generate(ctx context.Context, request aimodelruntime.GenerateRequest) (*aimodelruntime.GenerateResponse, error) {
	if m.alias != "" && request.ModelAlias != m.alias {
		return nil, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorInvalidRequest, Message: "model alias does not match resolved deployment"}
	}
	input, opts, strategy, err := m.prepare(request)
	if err != nil {
		return nil, err
	}
	ctx, cancel := requestContext(ctx, request.TimeoutMS)
	defer cancel()
	ctx = einoadapter.WithInvocationMetadata(ctx, request.ModelAlias, request.Metadata)
	ctx = context.WithValue(ctx, responseValidatorKey{}, func(answer *schema.Message) error {
		_, err := m.validatedResponse(request, strategy, answer)
		return err
	})
	answer, err := m.EinoModel().Generate(ctx, input, opts...)
	if err != nil {
		return nil, safeProviderError(err)
	}
	return m.validatedResponse(request, strategy, answer)
}

func (m *ChatModel) validatedResponse(request aimodelruntime.GenerateRequest, strategy aimodel.StructuredOutputStrategy, answer *schema.Message) (*aimodelruntime.GenerateResponse, error) {
	response := m.response(request, answer)
	if request.StructuredOutput != nil {
		if strategy == aimodel.StructuredOutputResponseOnlyFunction {
			if len(response.Output) != 1 || response.Output[0].Type != aimodelruntime.PartToolCall || response.Output[0].ToolName != request.StructuredOutput.Name {
				return nil, structuredMismatch("provider did not call the response function")
			}
			response.Output = []aimodelruntime.OutputItem{{ID: "text-0", Type: aimodelruntime.PartOutputText, Text: string(response.Output[0].Arguments)}}
			if response.FinishReason != aimodelruntime.FinishLength && response.FinishReason != aimodelruntime.FinishContentFilter {
				response.FinishReason = aimodelruntime.FinishCompleted
			}
		}
		if err := aimodelruntime.ValidateStructuredResponse(response, request.StructuredOutput); err != nil {
			return nil, err
		}
	}
	return response, nil
}

func (m *ChatModel) Stream(ctx context.Context, request aimodelruntime.GenerateRequest) (aimodelruntime.EventStream, error) {
	if m.alias != "" && request.ModelAlias != m.alias {
		return nil, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorInvalidRequest, Message: "model alias does not match resolved deployment"}
	}
	input, opts, strategy, err := m.prepare(request)
	if err != nil {
		return nil, err
	}
	ctx, cancel := requestContext(ctx, request.TimeoutMS)
	ctx = einoadapter.WithInvocationMetadata(ctx, request.ModelAlias, request.Metadata)
	completion := &streamCompletion{}
	ctx = context.WithValue(ctx, streamCompletionKey{}, completion)
	source, err := m.EinoModel().Stream(ctx, input, opts...)
	if err != nil {
		cancel()
		return nil, safeProviderError(err)
	}
	validated := aimodelruntime.ValidateStream(&eventStream{source: source, cancel: cancel, responseID: "eino-stream", pending: []aimodelruntime.StreamEvent{{Type: aimodelruntime.EventResponseStarted}}, tools: map[int]*streamTool{}, structured: request.StructuredOutput, responseFunction: strategy == aimodel.StructuredOutputResponseOnlyFunction})
	if completion.cb != nil {
		return &meteredEventStream{source: validated, completion: completion}, nil
	}
	return validated, nil
}

// The adapter validates the delivered event stream after the native model has
// ended. Persist the invocation only when that final outcome is known.
type meteredEventStream struct {
	source     aimodelruntime.EventStream
	completion *streamCompletion
	finished   bool
}

func (s *meteredEventStream) Recv(ctx context.Context) (aimodelruntime.StreamEvent, error) {
	event, err := s.source.Recv(ctx)
	if err != nil && !errors.Is(err, io.EOF) {
		s.finished = true
		finishErr := s.completion.cb.complete(s.completion.ctx, err, "")
		return event, errors.Join(err, finishErr)
	}
	if err == nil && (event.Type == aimodelruntime.EventResponseCompleted || event.Type == aimodelruntime.EventResponseFailed) {
		s.finished = true
		var terminalErr error
		if event.Type == aimodelruntime.EventResponseFailed {
			terminalErr = event.Error
			if terminalErr == nil {
				terminalErr = &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorProviderUnavailable, Message: "model stream failed"}
			}
		}
		if finishErr := s.completion.cb.complete(s.completion.ctx, terminalErr, event.FinishReason); finishErr != nil {
			return aimodelruntime.StreamEvent{}, finishErr
		}
	}
	return event, err
}

func (s *meteredEventStream) Close() error {
	if !s.finished {
		s.finished = true
		_ = s.completion.cb.complete(s.completion.ctx, context.Canceled, "")
	}
	return s.source.Close()
}

func structuredMismatch(message string) error {
	return &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorResponseMismatch, Message: message}
}

func SelectStructuredOutputStrategy(resolved *aimodel.ResolvedModel, contract *aimodelruntime.StructuredOutput) (aimodel.StructuredOutputStrategy, error) {
	if contract == nil {
		return "", nil
	}
	if resolved == nil || contract.Name == "" || !json.Valid(contract.Schema) {
		return "", &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorInvalidRequest, Message: "structured output name or schema is invalid"}
	}
	hasFeature := false
	for _, feature := range resolved.Capabilities.Features {
		if feature == aimodel.FeatureStructuredOutput {
			hasFeature = true
			break
		}
	}
	if !hasFeature {
		return "", &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorCapabilityNotSupported, Message: "deployment does not support structured output"}
	}
	supported := map[aimodel.StructuredOutputStrategy]bool{}
	switch resolved.Protocol {
	case aimodel.ProtocolOpenAI:
		supported[aimodel.StructuredOutputOpenAIJSONSchema], supported[aimodel.StructuredOutputResponseOnlyFunction] = true, true
	case aimodel.ProtocolAnthropic:
		supported[aimodel.StructuredOutputAnthropicOutputConfig], supported[aimodel.StructuredOutputResponseOnlyFunction] = true, true
	case aimodel.ProtocolOpenAICompatible:
		supported[aimodel.StructuredOutputOpenAIJSONSchema], supported[aimodel.StructuredOutputResponseOnlyFunction] = true, true
		supported[aimodel.StructuredOutputJSONMode], supported[aimodel.StructuredOutputTextJSON] = true, true
	}
	var strategy aimodel.StructuredOutputStrategy
	for _, candidate := range resolved.Capabilities.StructuredOutputStrategies {
		if supported[candidate] && (!contract.Strict || candidate != aimodel.StructuredOutputTextJSON) {
			strategy = candidate
			break
		}
	}
	if strategy == "" {
		return "", &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorCapabilityNotSupported, Message: "deployment and adapter have no compatible structured output strategy"}
	}
	return strategy, nil
}

func (m *ChatModel) prepare(request aimodelruntime.GenerateRequest) ([]*schema.Message, []modelapi.Option, aimodel.StructuredOutputStrategy, error) {
	if err := m.validateImageLimits(request); err != nil {
		return nil, nil, "", err
	}
	input, opts, err := prepare(request)
	if err != nil {
		return nil, nil, "", err
	}
	input = m.compatibleInput(input)
	reasoningOptions, err := m.ReasoningOptions(request)
	if err != nil {
		return nil, nil, "", err
	}
	opts = append(opts, reasoningOptions...)
	contract := request.StructuredOutput
	if contract == nil {
		return input, opts, "", nil
	}
	if contract.Name == "" || !json.Valid(contract.Schema) {
		return nil, nil, "", &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorInvalidRequest, Message: "structured output name or schema is invalid"}
	}
	strategy, err := SelectStructuredOutputStrategy(&m.resolved, contract)
	if err != nil {
		return nil, nil, "", err
	}
	if strategy == aimodel.StructuredOutputJSONMode || strategy == aimodel.StructuredOutputTextJSON {
		input = append([]*schema.Message{schema.SystemMessage("Return only JSON matching this schema: " + string(contract.Schema))}, input...)
	}
	format, err := m.outputOptions(request, strategy)
	return input, append(opts, format...), strategy, err
}

func (m *ChatModel) outputOptions(request aimodelruntime.GenerateRequest, strategy aimodel.StructuredOutputStrategy) ([]modelapi.Option, error) {
	contract := request.StructuredOutput
	var opts []modelapi.Option
	var schemaValue any
	if err := json.Unmarshal(contract.Schema, &schemaValue); err != nil {
		return nil, err
	}
	if strategy == aimodel.StructuredOutputResponseOnlyFunction {
		if len(request.Tools) > 0 || request.ToolChoice != nil {
			return nil, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorInvalidRequest, Message: "response function cannot be combined with executable tools"}
		}
		var parameters jsonschema.Schema
		if err := json.Unmarshal(contract.Schema, &parameters); err != nil {
			return nil, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorInvalidRequest, Message: "structured output schema is invalid"}
		}
		opts = append(opts, modelapi.WithTools([]*schema.ToolInfo{{Name: contract.Name, Desc: contract.Description, ParamsOneOf: schema.NewParamsOneOfByJSONSchema(&parameters)}}), modelapi.WithToolChoice(schema.ToolChoiceForced, contract.Name))
		if m.resolved.Protocol == aimodel.ProtocolOpenAICompatible {
			opts = append(opts, openai.WithExtraFields(map[string]any{"enable_thinking": false}))
		} else if m.resolved.Protocol == aimodel.ProtocolOpenAI {
			opts = append(opts, einoadapter.WithResponsesExtraFields(map[string]any{"enable_thinking": false}))
		}
	} else {
		switch strategy {
		case aimodel.StructuredOutputOpenAIJSONSchema:
			format := map[string]any{"type": "json_schema", "json_schema": map[string]any{"name": contract.Name, "description": contract.Description, "schema": schemaValue, "strict": contract.Strict}}
			if m.resolved.Protocol == aimodel.ProtocolOpenAI {
				opts = append(opts, einoadapter.WithResponsesExtraFields(map[string]any{"text": map[string]any{"format": map[string]any{"type": "json_schema", "name": contract.Name, "description": contract.Description, "schema": schemaValue, "strict": contract.Strict}}}))
			} else {
				opts = append(opts, openai.WithExtraFields(map[string]any{"response_format": format}))
			}
		case aimodel.StructuredOutputAnthropicOutputConfig:
			var schemaValue jsonschema.Schema
			if err := json.Unmarshal(contract.Schema, &schemaValue); err != nil {
				return nil, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorInvalidRequest, Message: "structured output schema is invalid"}
			}
			opts = append(opts, claude.WithResponseFormat(&claude.ResponseFormat{Schema: &schemaValue}))
		case aimodel.StructuredOutputJSONMode, aimodel.StructuredOutputTextJSON:
			if strategy == aimodel.StructuredOutputJSONMode {
				opts = append(opts, openai.WithExtraFields(map[string]any{"response_format": map[string]any{"type": "json_object"}}))
			}
		}
	}
	return opts, nil
}

// Chat Completions compatible endpoints and Anthropic require trusted
// instructions ahead of the conversation. Claude's Eino adapter otherwise
// treats a developer message as a user message.
func (m *ChatModel) compatibleInput(input []*schema.Message) []*schema.Message {
	if m.resolved.Protocol != aimodel.ProtocolOpenAICompatible && m.resolved.Protocol != aimodel.ProtocolAnthropic {
		return input
	}
	instructions := make([]*schema.Message, 0, len(input))
	conversation := make([]*schema.Message, 0, len(input))
	for _, message := range input {
		if message.Role == schema.System || message.Role == schema.RoleType("developer") {
			copy := *message
			copy.Role = schema.System
			instructions = append(instructions, &copy)
			continue
		}
		conversation = append(conversation, message)
	}
	return append(instructions, conversation...)
}

func (m *ChatModel) validateImageLimits(request aimodelruntime.GenerateRequest) error {
	count := 0
	var total int64
	for _, message := range request.Messages {
		for _, part := range message.Content {
			if part.Type != aimodelruntime.PartInputImage || part.ResolvedImage == nil {
				continue
			}
			count++
			size := max(part.ResolvedImage.Size, int64(len(part.ResolvedImage.Data)))
			if count > aimodelruntime.MaxNativeImagesPerRequest || size > 10<<20 {
				return &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorInvalidRequest, Message: "image input exceeds platform limit"}
			}
			if m.resolved.Protocol == aimodel.ProtocolAnthropic && size > 5<<20 {
				return &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorInvalidRequest, Message: "image input exceeds provider limit"}
			}
			total += size
			if total > 20<<20 {
				return &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorInvalidRequest, Message: "image input exceeds total limit"}
			}
		}
	}
	return nil
}

func requestContext(ctx context.Context, timeoutMS int64) (context.Context, context.CancelFunc) {
	if timeoutMS > 0 {
		return context.WithTimeout(ctx, time.Duration(timeoutMS)*time.Millisecond)
	}
	return context.WithCancel(ctx)
}

func prepare(request aimodelruntime.GenerateRequest) ([]*schema.Message, []modelapi.Option, error) {
	request.Normalize()
	if err := request.Validate(context.Background()); err != nil {
		return nil, nil, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorInvalidRequest, Message: err.Error()}
	}
	input := make([]*schema.Message, 0, len(request.Messages)+1)
	toolNames := make(map[string]string)
	if request.Instructions != "" {
		input = append(input, schema.SystemMessage(request.Instructions))
	}
	for _, message := range request.Messages {
		v := &schema.Message{Role: schema.RoleType(message.Role)}
		mixed := slices.ContainsFunc(message.Content, func(p aimodelruntime.ContentPart) bool { return p.Type == aimodelruntime.PartInputImage })
		for _, part := range message.Content {
			switch part.Type {
			case aimodelruntime.PartInputText, aimodelruntime.PartOutputText, aimodelruntime.PartDerivedText:
				if mixed {
					v.UserInputMultiContent = append(v.UserInputMultiContent, schema.MessageInputPart{Type: schema.ChatMessagePartTypeText, Text: part.Text})
				} else {
					if part.Type == aimodelruntime.PartDerivedText && v.Content != "" {
						v.Content += "\n\n"
					}
					v.Content += part.Text
				}
			case aimodelruntime.PartReasoningText:
				// Canonical reasoning is retained for history but is not a prompt part.
			case aimodelruntime.PartInputImage:
				if part.ResolvedImage == nil {
					return nil, nil, fmt.Errorf("model image must be resolved")
				}
				data := base64.StdEncoding.EncodeToString(part.ResolvedImage.Data)
				v.UserInputMultiContent = append(v.UserInputMultiContent, schema.MessageInputPart{Type: schema.ChatMessagePartType("image_url"), Image: &schema.MessageInputImage{MessagePartCommon: schema.MessagePartCommon{Base64Data: &data, MIMEType: part.ResolvedImage.MIME}}})
			case aimodelruntime.PartToolCall:
				v.ToolCalls = append(v.ToolCalls, schema.ToolCall{ID: part.ToolCallID, Type: "function", Function: schema.FunctionCall{Name: part.ToolName, Arguments: string(part.Arguments)}})
				toolNames[part.ToolCallID] = part.ToolName
			case aimodelruntime.PartToolResult:
				var content string
				var err error
				if toolNames[part.ToolCallID] == "meta__tool_search" {
					content, err = aitool.RenderModelSearchJSON(part.Result)
				} else {
					content, err = aitool.RenderResultJSON(part.Result)
				}
				if err != nil {
					return nil, nil, fmt.Errorf("invalid persisted tool result: %w", err)
				}
				input = append(input, &schema.Message{Role: schema.Tool, ToolCallID: part.ToolCallID, Content: content})
			default:
				return nil, nil, fmt.Errorf("unsupported model input part %q", part.Type)
			}
		}
		if v.Content != "" || len(v.UserInputMultiContent) > 0 || len(v.ToolCalls) > 0 {
			input = append(input, v)
		}
	}
	if len(input) == 0 {
		return nil, nil, fmt.Errorf("model input is empty")
	}
	opts := []modelapi.Option{}
	if request.TopP != nil {
		opts = append(opts, modelapi.WithTopP(float32(*request.TopP)))
	}
	if request.Temperature != nil {
		opts = append(opts, modelapi.WithTemperature(float32(*request.Temperature)))
	}
	if request.MaxOutputTokens != nil {
		opts = append(opts, modelapi.WithMaxTokens(int(*request.MaxOutputTokens)))
	}
	if len(request.Stop) > 0 {
		opts = append(opts, modelapi.WithStop(request.Stop))
	}
	tools := make([]*schema.ToolInfo, 0, len(request.Tools))
	for _, tool := range request.Tools {
		var parameters jsonschema.Schema
		if err := json.Unmarshal(tool.Parameters, &parameters); err != nil {
			return nil, nil, fmt.Errorf("invalid tool schema")
		}
		tools = append(tools, &schema.ToolInfo{Name: tool.Name, Desc: tool.Description, ParamsOneOf: schema.NewParamsOneOfByJSONSchema(&parameters)})
	}
	if len(tools) > 0 {
		opts = append(opts, modelapi.WithTools(tools))
	}
	if request.ToolChoice != nil {
		choice := schema.ToolChoiceAllowed
		switch request.ToolChoice.Mode {
		case "none":
			choice = schema.ToolChoiceForbidden
		case "required":
			choice = schema.ToolChoiceForced
		case "auto", "":
		default:
			return nil, nil, fmt.Errorf("unsupported tool choice")
		}
		if request.ToolChoice.Name != "" {
			opts = append(opts, modelapi.WithToolChoice(schema.ToolChoiceForced, request.ToolChoice.Name))
		} else {
			opts = append(opts, modelapi.WithToolChoice(choice))
		}
	}
	return input, opts, nil
}

func (m *ChatModel) response(request aimodelruntime.GenerateRequest, answer *schema.Message) *aimodelruntime.GenerateResponse {
	out := &aimodelruntime.GenerateResponse{Model: aimodelruntime.ModelSummary{Alias: request.ModelAlias, Protocol: m.resolved.Protocol, DeploymentID: m.resolved.DeploymentID, RemoteModelID: m.resolved.RemoteModelID, ToolScopeID: request.ToolScopeID}, FinishReason: aimodelruntime.FinishCompleted}
	if answer == nil {
		return out
	}
	if answer.Content != "" {
		out.Output = append(out.Output, aimodelruntime.OutputItem{ID: "text-0", Type: aimodelruntime.PartOutputText, Text: answer.Content})
	}
	for _, call := range answer.ToolCalls {
		out.Output = append(out.Output, aimodelruntime.OutputItem{ID: call.ID, Type: aimodelruntime.PartToolCall, ToolCallID: call.ID, ToolName: call.Function.Name, Arguments: json.RawMessage(call.Function.Arguments)})
	}
	if len(answer.ToolCalls) > 0 {
		out.FinishReason = aimodelruntime.FinishToolCall
	}
	if answer.ResponseMeta != nil {
		switch answer.ResponseMeta.FinishReason {
		case "length", "max_tokens":
			out.FinishReason = aimodelruntime.FinishLength
		case "content_filter", "refusal":
			out.FinishReason = aimodelruntime.FinishContentFilter
		}
		if u := answer.ResponseMeta.Usage; u != nil {
			in, outTokens, total := int64(u.PromptTokens), int64(u.CompletionTokens), int64(u.TotalTokens)
			out.Usage = aimodelruntime.Usage{InputTokens: &in, OutputTokens: &outTokens, TotalTokens: &total, Reported: true}
			if u.CompletionTokensDetails.ReasoningTokens > 0 {
				reasoning := int64(u.CompletionTokensDetails.ReasoningTokens)
				out.Usage.ReasoningTokens = &reasoning
			}
		}
	}
	if id, ok := answer.Extra["openai-request-id"].(string); ok {
		out.ProviderRequestID = id
	}
	return out
}

func safeProviderError(err error) error {
	if err == nil {
		return nil
	}
	var runtimeErr *aimodelruntime.RuntimeError
	if errors.As(err, &runtimeErr) {
		return err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorTimeout, Message: "model provider request timed out", Retryable: true, Cause: err}
	}
	if errors.Is(err, context.Canceled) {
		return &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorCancelled, Message: "model provider request cancelled", Cause: err}
	}
	if status, ok := providerHTTPStatus(err); ok {
		category, retryable := providerStatusCategory(status)
		var requestID string
		var upstream *anthropic.Error
		if errors.As(err, &upstream) {
			requestID = upstream.RequestID
		}
		return &aimodelruntime.RuntimeError{
			Category:          category,
			Message:           fmt.Sprintf("model provider returned HTTP %d", status),
			Retryable:         retryable,
			ProviderCode:      fmt.Sprintf("http_%d", status),
			HTTPStatus:        status,
			ProviderRequestID: requestID,
			Cause:             err,
		}
	}
	return &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorProviderUnavailable, Message: "model provider request failed", Retryable: true, Cause: err}
}

// ClassifyProviderError preserves typed HTTP failures after ADK wraps them.
// Other ADK errors (including tool and persistence failures) are left intact.
func (m *ChatModel) ClassifyProviderError(err error) error {
	if _, ok := providerHTTPStatus(err); ok {
		return safeProviderError(err)
	}
	return err
}

func providerHTTPStatus(err error) (int, bool) {
	var status int
	var anthropicErr *anthropic.Error
	var apiErr *openai.APIError
	var requestErr *compatiblesdk.RequestError
	switch {
	case errors.As(err, &anthropicErr):
		status = anthropicErr.StatusCode
	case errors.As(err, &apiErr):
		status = apiErr.HTTPStatusCode
	case errors.As(err, &requestErr):
		status = requestErr.HTTPStatusCode
	}
	return status, status >= 400 && status <= 599
}

func providerStatusCategory(status int) (aimodelruntime.ErrorCategory, bool) {
	switch status {
	case 401:
		return aimodelruntime.ErrorAuthenticationFailed, false
	case 403:
		return aimodelruntime.ErrorPermissionDenied, false
	case 429:
		return aimodelruntime.ErrorRateLimited, true
	default:
		if status >= 400 && status < 500 {
			return aimodelruntime.ErrorInvalidRequest, false
		}
		return aimodelruntime.ErrorProviderUnavailable, true
	}
}

type eventStream struct {
	source           *schema.StreamReader[*schema.Message]
	cancel           context.CancelFunc
	responseID       string
	pending          []aimodelruntime.StreamEvent
	sequence         int64
	textStarted      bool
	finished         bool
	closed           bool
	tools            map[int]*streamTool
	finish           aimodelruntime.FinishReason
	structured       *aimodelruntime.StructuredOutput
	responseFunction bool
	text             strings.Builder
}

type streamTool struct {
	id, name, arguments string
	started             bool
}

func (s *eventStream) Recv(ctx context.Context) (aimodelruntime.StreamEvent, error) {
	for len(s.pending) == 0 {
		if s.finished {
			return aimodelruntime.StreamEvent{}, io.EOF
		}
		if err := ctx.Err(); err != nil {
			return aimodelruntime.StreamEvent{}, err
		}
		chunk, err := s.source.Recv()
		if err == io.EOF {
			s.finished = true
			if s.structured != nil {
				if !s.responseFunction && len(s.tools) > 0 {
					return aimodelruntime.StreamEvent{}, structuredMismatch("structured response contained a tool call")
				}
				if s.responseFunction {
					if len(s.tools) != 1 {
						return aimodelruntime.StreamEvent{}, structuredMismatch("provider did not call the response function")
					}
					for _, tool := range s.tools {
						if tool.name != s.structured.Name || !json.Valid([]byte(tool.arguments)) {
							return aimodelruntime.StreamEvent{}, structuredMismatch("provider returned an invalid response function")
						}
						s.text.WriteString(tool.arguments)
						s.pending = append(s.pending, aimodelruntime.StreamEvent{Type: aimodelruntime.EventOutputItemStarted, ItemID: "text-0", Item: &aimodelruntime.OutputItem{ID: "text-0", Type: aimodelruntime.PartOutputText}}, aimodelruntime.StreamEvent{Type: aimodelruntime.EventOutputTextDelta, ItemID: "text-0", Delta: tool.arguments})
						s.textStarted = true
					}
				}
				response := &aimodelruntime.GenerateResponse{FinishReason: s.finish, Output: []aimodelruntime.OutputItem{{Type: aimodelruntime.PartOutputText, Text: s.text.String()}}}
				if response.FinishReason == "" || s.responseFunction && response.FinishReason == aimodelruntime.FinishToolCall {
					response.FinishReason = aimodelruntime.FinishCompleted
				}
				if err := aimodelruntime.ValidateStructuredResponse(response, s.structured); err != nil {
					return aimodelruntime.StreamEvent{}, err
				}
				s.finish = response.FinishReason
			}
			if s.textStarted {
				s.pending = append(s.pending, aimodelruntime.StreamEvent{Type: aimodelruntime.EventOutputItemCompleted, ItemID: "text-0"})
			}
			for _, tool := range s.tools {
				if s.responseFunction {
					continue
				}
				if !tool.started || !json.Valid([]byte(tool.arguments)) {
					return aimodelruntime.StreamEvent{}, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorStreamProtocol, Message: "incomplete model tool call"}
				}
				s.pending = append(s.pending, aimodelruntime.StreamEvent{Type: aimodelruntime.EventToolCallCompleted, ItemID: tool.id, Item: &aimodelruntime.OutputItem{ID: tool.id, Type: aimodelruntime.PartToolCall, ToolCallID: tool.id, ToolName: tool.name, Arguments: json.RawMessage(tool.arguments)}})
			}
			if s.finish == "" {
				s.finish = aimodelruntime.FinishCompleted
			}
			s.pending = append(s.pending, aimodelruntime.StreamEvent{Type: aimodelruntime.EventResponseCompleted, FinishReason: s.finish})
			break
		}
		if err != nil {
			return aimodelruntime.StreamEvent{}, safeProviderError(err)
		}
		if chunk == nil {
			continue
		}
		if chunk.Content != "" {
			s.text.WriteString(chunk.Content)
			if !s.textStarted {
				s.textStarted = true
				s.pending = append(s.pending, aimodelruntime.StreamEvent{Type: aimodelruntime.EventOutputItemStarted, ItemID: "text-0", Item: &aimodelruntime.OutputItem{ID: "text-0", Type: aimodelruntime.PartOutputText}})
			}
			s.pending = append(s.pending, aimodelruntime.StreamEvent{Type: aimodelruntime.EventOutputTextDelta, ItemID: "text-0", Delta: chunk.Content})
		}
		for _, call := range chunk.ToolCalls {
			index := 0
			if call.Index != nil {
				index = *call.Index
			}
			tool := s.tools[index]
			if tool == nil {
				tool = &streamTool{}
				s.tools[index] = tool
			}
			tool.id += call.ID
			tool.name += call.Function.Name
			tool.arguments += call.Function.Arguments
			if s.responseFunction {
				continue
			}
			if !tool.started && tool.id != "" {
				tool.started = true
				s.pending = append(s.pending, aimodelruntime.StreamEvent{Type: aimodelruntime.EventToolCallStarted, ItemID: tool.id, Item: &aimodelruntime.OutputItem{ID: tool.id, Type: aimodelruntime.PartToolCall, ToolCallID: tool.id, ToolName: tool.name}})
			}
			if tool.started && call.Function.Arguments != "" {
				s.pending = append(s.pending, aimodelruntime.StreamEvent{Type: aimodelruntime.EventToolArgumentsDelta, ItemID: tool.id, Delta: call.Function.Arguments})
			}
		}
		if chunk.ResponseMeta != nil {
			switch chunk.ResponseMeta.FinishReason {
			case "length", "max_tokens":
				s.finish = aimodelruntime.FinishLength
			case "content_filter", "refusal":
				s.finish = aimodelruntime.FinishContentFilter
			case "tool_calls", "tool_use":
				s.finish = aimodelruntime.FinishToolCall
			}
		}
		if chunk.ResponseMeta != nil && chunk.ResponseMeta.Usage != nil {
			u := chunk.ResponseMeta.Usage
			in, output, total := int64(u.PromptTokens), int64(u.CompletionTokens), int64(u.TotalTokens)
			usage := &aimodelruntime.Usage{InputTokens: &in, OutputTokens: &output, TotalTokens: &total, Reported: true}
			if u.CompletionTokensDetails.ReasoningTokens > 0 {
				reasoning := int64(u.CompletionTokensDetails.ReasoningTokens)
				usage.ReasoningTokens = &reasoning
			}
			s.pending = append(s.pending, aimodelruntime.StreamEvent{Type: aimodelruntime.EventUsageUpdated, Usage: usage})
		}
	}
	event := s.pending[0]
	s.pending = s.pending[1:]
	s.sequence++
	event.Sequence = s.sequence
	event.ResponseID = s.responseID
	event.At = time.Now().UTC()
	return event, nil
}

func (s *eventStream) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	if s.cancel != nil {
		s.cancel()
	}
	s.source.Close()
	return nil
}

var _ einoadapter.ChatModelFactory = Factory{}
var _ einoadapter.ChatModel = (*ChatModel)(nil)
