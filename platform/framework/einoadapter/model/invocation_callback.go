package model

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/cloudwego/eino/callbacks"
	"github.com/cloudwego/eino/components"
	modelapi "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
)

// meteredChatModel is the Eino boundary used both by the platform adapter and
// by a future ADK runner. One callback state belongs to exactly one call.
type meteredChatModel struct {
	native   modelapi.BaseChatModel
	resolved aimodel.ResolvedModel
	alias    string
	recorder einoadapter.InvocationRecorder
}

type invocationCallback struct {
	mu        sync.Mutex
	finished  bool
	recorder  einoadapter.InvocationRecorder
	start     einoadapter.InvocationStart
	record    einoadapter.InvocationRecord
	result    einoadapter.InvocationResult
	startErr  error
	finishErr error
}

type responseValidatorKey struct{}
type streamCompletionKey struct{}

type streamCompletion struct {
	ctx context.Context
	cb  *invocationCallback
}

func (m *meteredChatModel) callback(ctx context.Context, mode string) (context.Context, *invocationCallback) {
	alias, metadata := einoadapter.InvocationMetadata(ctx)
	if m.alias != "" {
		alias = m.alias
	}
	cb := &invocationCallback{recorder: m.recorder, start: einoadapter.InvocationStart{
		ProviderID: m.resolved.ProviderID, DeploymentID: m.resolved.DeploymentID,
		RemoteModelID: m.resolved.RemoteModelID, ModelAlias: alias, Mode: mode, Metadata: metadata,
	}}
	handler := callbacks.NewHandlerBuilder().
		OnStartFn(func(ctx context.Context, _ *callbacks.RunInfo, _ callbacks.CallbackInput) context.Context {
			cb.record, cb.startErr = cb.recorder.StartEinoInvocation(ctx, cb.start)
			return ctx
		}).
		OnEndFn(func(ctx context.Context, _ *callbacks.RunInfo, output callbacks.CallbackOutput) context.Context {
			if v := modelapi.ConvCallbackOutput(output); v != nil {
				cb.observe(v.Message)
			}
			cb.complete(ctx, nil, "")
			return ctx
		}).
		OnErrorFn(func(ctx context.Context, _ *callbacks.RunInfo, err error) context.Context {
			cb.complete(ctx, err, "")
			return ctx
		}).Build()
	callbackCtx := callbacks.InitCallbacks(ctx, &callbacks.RunInfo{Name: "ainp.model.invocation", Component: components.ComponentOfChatModel}, handler)
	callbackCtx = callbacks.OnStart(callbackCtx, &modelapi.CallbackInput{})
	return callbackCtx, cb
}

func (cb *invocationCallback) complete(ctx context.Context, err error, reason aimodelruntime.FinishReason) error {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	if cb.finished {
		return cb.finishErr
	}
	cb.finished = true
	if err != nil {
		cb.result.FinishReason = aimodelruntime.FinishError
		cb.result.ErrorCategory = callbackErrorCategory(err)
		var runtimeErr *aimodelruntime.RuntimeError
		if errors.As(err, &runtimeErr) {
			cb.result.SafeSummary = runtimeErr.Message
		}
	} else if reason != "" {
		cb.result.FinishReason = reason
	} else if cb.result.FinishReason == "" {
		cb.result.FinishReason = aimodelruntime.FinishCompleted
	}
	cb.finishErr = cb.record.Finish(ctx, cb.result)
	return cb.finishErr
}

func (cb *invocationCallback) observe(message *schema.Message) {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	if cb.finished {
		return
	}
	if message == nil {
		return
	}
	if cb.start.Mode == "stream" && cb.result.FirstTokenAt == nil && (message.Content != "" || len(message.ToolCalls) > 0) {
		now := time.Now().UTC()
		cb.result.FirstTokenAt = &now
	}
	if message.ResponseMeta != nil {
		meta := message.ResponseMeta
		if meta.Usage != nil {
			in, out, total := int64(meta.Usage.PromptTokens), int64(meta.Usage.CompletionTokens), int64(meta.Usage.TotalTokens)
			usage := &aimodelruntime.Usage{InputTokens: &in, OutputTokens: &out, TotalTokens: &total, Reported: true}
			if meta.Usage.PromptTokenDetails.CachedTokens > 0 {
				cached := int64(meta.Usage.PromptTokenDetails.CachedTokens)
				usage.CachedInputTokens = &cached
			}
			if meta.Usage.CompletionTokensDetails.ReasoningTokens > 0 {
				reasoning := int64(meta.Usage.CompletionTokensDetails.ReasoningTokens)
				usage.ReasoningTokens = &reasoning
			}
			cb.result.Usage = usage
		}
		switch meta.FinishReason {
		case "length", "max_tokens":
			cb.result.FinishReason = aimodelruntime.FinishLength
		case "content_filter", "refusal":
			cb.result.FinishReason = aimodelruntime.FinishContentFilter
		case "tool_calls", "tool_use":
			cb.result.FinishReason = aimodelruntime.FinishToolCall
		case "stop", "end_turn", "completed":
			cb.result.FinishReason = aimodelruntime.FinishCompleted
		}
	}
	if id, ok := message.Extra["openai-request-id"].(string); ok {
		cb.result.ProviderRequestID = id
	}
}

func callbackErrorCategory(err error) aimodelruntime.ErrorCategory {
	var runtimeErr *aimodelruntime.RuntimeError
	if errors.As(err, &runtimeErr) {
		return runtimeErr.Category
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return aimodelruntime.ErrorTimeout
	}
	if errors.Is(err, context.Canceled) {
		return aimodelruntime.ErrorCancelled
	}
	return aimodelruntime.ErrorProviderUnavailable
}

func (m *meteredChatModel) Generate(ctx context.Context, input []*schema.Message, opts ...modelapi.Option) (*schema.Message, error) {
	callbackCtx, cb := m.callback(ctx, "generate")
	if cb.startErr != nil {
		return nil, cb.startErr
	}
	answer, err := m.native.Generate(ctx, input, opts...)
	if err != nil {
		err = safeProviderError(err)
		callbacks.OnError(callbackCtx, err)
		return nil, errors.Join(err, cb.finishErr)
	}
	if answer == nil {
		err = &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorProviderUnavailable, Message: "empty model response"}
		callbacks.OnError(callbackCtx, err)
		return nil, errors.Join(err, cb.finishErr)
	}
	if validate, ok := ctx.Value(responseValidatorKey{}).(func(*schema.Message) error); ok {
		if err := validate(answer); err != nil {
			cb.observe(answer)
			callbacks.OnError(callbackCtx, err)
			return nil, errors.Join(err, cb.finishErr)
		}
	}
	cb.result.FinishReason = aimodelruntime.FinishCompleted
	callbacks.OnEnd(callbackCtx, &modelapi.CallbackOutput{Message: answer})
	if cb.finishErr != nil {
		return nil, cb.finishErr
	}
	return answer, nil
}

func (m *meteredChatModel) Stream(ctx context.Context, input []*schema.Message, opts ...modelapi.Option) (*schema.StreamReader[*schema.Message], error) {
	callbackCtx, cb := m.callback(ctx, "stream")
	if cb.startErr != nil {
		return nil, cb.startErr
	}
	completion, deferred := ctx.Value(streamCompletionKey{}).(*streamCompletion)
	if deferred {
		completion.ctx, completion.cb = callbackCtx, cb
	}
	runCtx, cancel := context.WithCancel(ctx)
	source, err := m.native.Stream(runCtx, input, opts...)
	if err != nil {
		cancel()
		err = safeProviderError(err)
		callbacks.OnError(callbackCtx, err)
		return nil, errors.Join(err, cb.finishErr)
	}
	reader, writer := schema.Pipe[*schema.Message](16)
	go func() {
		defer cancel()
		defer source.Close()
		defer writer.Close()
		for {
			chunk, readErr := source.Recv()
			if readErr == io.EOF {
				if runCtx.Err() != nil {
					if !deferred {
						callbacks.OnError(callbackCtx, runCtx.Err())
					}
					writer.Send(nil, runCtx.Err())
					return
				}
				if !deferred {
					callbacks.OnEnd(callbackCtx, &modelapi.CallbackOutput{})
					if cb.finishErr != nil {
						writer.Send(nil, cb.finishErr)
					}
				}
				return
			}
			if readErr != nil {
				if runCtx.Err() != nil {
					readErr = runCtx.Err()
				}
				readErr = safeProviderError(readErr)
				if !deferred {
					callbacks.OnError(callbackCtx, readErr)
					readErr = errors.Join(readErr, cb.finishErr)
				}
				writer.Send(nil, readErr)
				return
			}
			cb.observe(chunk)
			if writer.Send(chunk, nil) {
				if !deferred {
					callbacks.OnError(callbackCtx, context.Canceled)
				}
				return
			}
		}
	}()
	return reader, nil
}

var _ modelapi.BaseChatModel = (*meteredChatModel)(nil)
