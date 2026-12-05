// Package model constructs the new Eino chat models after the tenant resolver
// has selected a deployment. The legacy aimodelruntime adapters stay separate.
package model

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/cloudwego/eino-ext/components/model/claude"
	"github.com/cloudwego/eino-ext/components/model/openai"
	modelapi "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	jsonschema "github.com/eino-contrib/jsonschema"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
)

type Factory struct{}

// Resolve selects a model using the existing tenant-scoped alias and capability
// checks. A caller cannot supply a provider URL or credential through a request.
func (Factory) Resolve(ctx context.Context, resolver aimodel.Resolver, alias string, features ...aimodel.Feature) (einoadapter.ChatModel, error) {
	if resolver == nil || strings.TrimSpace(alias) == "" {
		return nil, fmt.Errorf("model resolver and alias are required")
	}
	resolved, err := resolver.Resolve(ctx, alias, aimodel.CapabilityRequirements{ModelType: aimodel.ModelTypeChat, Features: features})
	if err != nil {
		return nil, err
	}
	return (Factory{}).New(ctx, einoadapter.ChatModelConfig{Model: resolved})
}

func (Factory) New(ctx context.Context, config einoadapter.ChatModelConfig) (einoadapter.ChatModel, error) {
	m := config.Model
	if m == nil || m.ModelType != aimodel.ModelTypeChat || m.RemoteModelID == "" || m.Credential == "" {
		return nil, fmt.Errorf("resolved chat model is incomplete")
	}
	var native modelapi.BaseChatModel
	switch m.Protocol {
	case aimodel.ProtocolOpenAI:
		native = einoadapter.NewResponsesModel(m.BaseURL, m.RemoteModelID, m.Credential)
	case aimodel.ProtocolAnthropic:
		base := strings.TrimRight(m.BaseURL, "/")
		cfg := &claude.Config{Model: m.RemoteModelID, APIKey: m.Credential, MaxTokens: 2048}
		if base != "" {
			cfg.BaseURL = &base
		}
		v, err := claude.NewChatModel(ctx, cfg)
		if err != nil {
			return nil, safeProviderError(err)
		}
		native = v
	case aimodel.ProtocolOpenAICompatible:
		base := strings.TrimRight(m.BaseURL, "/")
		if base != "" {
			base += "/v1"
		}
		v, err := openai.NewChatModel(ctx, &openai.ChatModelConfig{BaseURL: base, Model: m.RemoteModelID, APIKey: m.Credential})
		if err != nil {
			return nil, safeProviderError(err)
		}
		native = v
	default:
		return nil, fmt.Errorf("unsupported chat protocol %q", m.Protocol)
	}
	return &ChatModel{native: native, resolved: *m}, nil
}

// ChatModel keeps Eino types inside the adapter boundary. It is also usable by
// the later ADK integration without reconstructing a provider client.
type ChatModel struct {
	native   modelapi.BaseChatModel
	resolved aimodel.ResolvedModel
}

func (m *ChatModel) EinoModel() modelapi.BaseChatModel { return m.native }

func (m *ChatModel) Generate(ctx context.Context, request aimodelruntime.GenerateRequest) (*aimodelruntime.GenerateResponse, error) {
	input, opts, err := prepare(request)
	if err != nil {
		return nil, err
	}
	ctx, cancel := requestContext(ctx, request.TimeoutMS)
	defer cancel()
	answer, err := m.native.Generate(ctx, input, opts...)
	if err != nil {
		return nil, safeProviderError(err)
	}
	return m.response(request, answer), nil
}

func (m *ChatModel) Stream(ctx context.Context, request aimodelruntime.GenerateRequest) (aimodelruntime.EventStream, error) {
	input, opts, err := prepare(request)
	if err != nil {
		return nil, err
	}
	ctx, cancel := requestContext(ctx, request.TimeoutMS)
	source, err := m.native.Stream(ctx, input, opts...)
	if err != nil {
		cancel()
		return nil, safeProviderError(err)
	}
	return aimodelruntime.ValidateStream(&eventStream{source: source, cancel: cancel, responseID: "eino-stream", pending: []aimodelruntime.StreamEvent{{Type: aimodelruntime.EventResponseStarted}}, tools: map[int]*streamTool{}}), nil
}

func requestContext(ctx context.Context, timeoutMS int64) (context.Context, context.CancelFunc) {
	if timeoutMS > 0 {
		return context.WithTimeout(ctx, time.Duration(timeoutMS)*time.Millisecond)
	}
	return context.WithCancel(ctx)
}

func prepare(request aimodelruntime.GenerateRequest) ([]*schema.Message, []modelapi.Option, error) {
	if request.StructuredOutput != nil {
		return nil, nil, fmt.Errorf("structured output requires a selected adapter strategy")
	}
	input := make([]*schema.Message, 0, len(request.Messages)+1)
	if request.Instructions != "" {
		input = append(input, schema.SystemMessage(request.Instructions))
	}
	for _, message := range request.Messages {
		v := &schema.Message{Role: schema.RoleType(message.Role)}
		for _, part := range message.Content {
			switch part.Type {
			case aimodelruntime.PartInputText, aimodelruntime.PartOutputText, aimodelruntime.PartDerivedText:
				v.Content += part.Text
			case aimodelruntime.PartInputImage:
				if part.ResolvedImage == nil {
					return nil, nil, fmt.Errorf("model image must be resolved")
				}
				data := base64.StdEncoding.EncodeToString(part.ResolvedImage.Data)
				v.UserInputMultiContent = append(v.UserInputMultiContent, schema.MessageInputPart{Type: schema.ChatMessagePartType("image_url"), Image: &schema.MessageInputImage{MessagePartCommon: schema.MessagePartCommon{Base64Data: &data, MIMEType: part.ResolvedImage.MIME}}})
			case aimodelruntime.PartToolCall:
				v.ToolCalls = append(v.ToolCalls, schema.ToolCall{ID: part.ToolCallID, Type: "function", Function: schema.FunctionCall{Name: part.ToolName, Arguments: string(part.Arguments)}})
			case aimodelruntime.PartToolResult:
				input = append(input, &schema.Message{Role: schema.Tool, ToolCallID: part.ToolCallID, Content: string(part.Result)})
			default:
				return nil, nil, fmt.Errorf("unsupported model input part %q", part.Type)
			}
		}
		if v.Content != "" && len(v.UserInputMultiContent) > 0 {
			v.UserInputMultiContent = append([]schema.MessageInputPart{{Type: schema.ChatMessagePartType("text"), Text: v.Content}}, v.UserInputMultiContent...)
			v.Content = ""
		}
		if v.Content != "" || len(v.UserInputMultiContent) > 0 || len(v.ToolCalls) > 0 {
			input = append(input, v)
		}
	}
	if len(input) == 0 {
		return nil, nil, fmt.Errorf("model input is empty")
	}
	opts := []modelapi.Option{}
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
		}
	}
	return out
}

func safeProviderError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorTimeout, Message: "model provider request timed out", Retryable: true}
	}
	if errors.Is(err, context.Canceled) {
		return &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorCancelled, Message: "model provider request cancelled"}
	}
	return &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorProviderUnavailable, Message: "model provider request failed", Retryable: true}
}

type eventStream struct {
	source      *schema.StreamReader[*schema.Message]
	cancel      context.CancelFunc
	responseID  string
	pending     []aimodelruntime.StreamEvent
	sequence    int64
	textStarted bool
	finished    bool
	closed      bool
	tools       map[int]*streamTool
	finish      aimodelruntime.FinishReason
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
			if s.textStarted {
				s.pending = append(s.pending, aimodelruntime.StreamEvent{Type: aimodelruntime.EventOutputItemCompleted, ItemID: "text-0"})
			}
			for _, tool := range s.tools {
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
			s.pending = append(s.pending, aimodelruntime.StreamEvent{Type: aimodelruntime.EventUsageUpdated, Usage: &aimodelruntime.Usage{InputTokens: &in, OutputTokens: &output, TotalTokens: &total, Reported: true}})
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
