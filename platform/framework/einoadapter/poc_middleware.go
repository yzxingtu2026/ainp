package einoadapter

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/adk/filesystem"
	"github.com/cloudwego/eino/adk/middlewares/reduction"
	"github.com/cloudwego/eino/adk/middlewares/summarization"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

type PoCMiddlewareResult struct{ SummaryRetried, FallbackUsed, UserPreserved, ToolTruncated bool }
type pocSummaryModel struct{ failures, calls int }

func (m *pocSummaryModel) Generate(context.Context, []*schema.Message, ...model.Option) (*schema.Message, error) {
	m.calls++
	if m.calls <= m.failures {
		return nil, fmt.Errorf("fixture summary failure")
	}
	return schema.AssistantMessage("summary <all_user_messages></all_user_messages>", nil), nil
}
func (m *pocSummaryModel) Stream(ctx context.Context, in []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	v, err := m.Generate(ctx, in, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{v}), nil
}

// ProbePoCMiddleware checks threshold, retry, fallback, original user text, and
// large tool-result reduction through Eino's middleware hooks.
func ProbePoCMiddleware(ctx context.Context) (PoCMiddlewareResult, error) {
	var out PoCMiddlewareResult
	original := []*schema.Message{schema.UserMessage("original user message"), schema.AssistantMessage("old answer", nil), schema.UserMessage("latest user message")}
	threshold := &summarization.TriggerCondition{ContextTokens: 800}
	count := func(context.Context, *summarization.TokenCounterInput) (int, error) { return 900, nil }
	one := 1
	zero := 0
	retry := &pocSummaryModel{failures: 1}
	mw, err := summarization.New(ctx, &summarization.Config{Model: retry, Trigger: threshold, TokenCounter: count, Retry: &summarization.RetryConfig{MaxRetries: &one, BackoffFunc: func(context.Context, int, *schema.Message, error) time.Duration { return 0 }}})
	if err != nil {
		return out, err
	}
	_, state, err := mw.BeforeModelRewriteState(ctx, &adk.ChatModelAgentState{Messages: original}, nil)
	if err != nil {
		return out, err
	}
	out.SummaryRetried = retry.calls == 2
	for _, msg := range state.Messages {
		if strings.Contains(msg.Content, "original user message") && strings.Contains(msg.Content, "latest user message") {
			out.UserPreserved = true
		}
	}
	primary := &pocSummaryModel{failures: 100}
	fallback := &pocSummaryModel{}
	mw, err = summarization.New(ctx, &summarization.Config{Model: primary, Trigger: threshold, TokenCounter: count, Retry: &summarization.RetryConfig{MaxRetries: &zero}, Failover: &summarization.FailoverConfig{MaxRetries: &one, GetFailoverModel: func(_ context.Context, c *summarization.FailoverContext) (model.BaseChatModel, []*schema.Message, error) {
		return fallback, []*schema.Message{c.SystemInstruction, c.UserInstruction}, nil
	}, BackoffFunc: func(context.Context, int, *schema.Message, error) time.Duration { return 0 }}})
	if err != nil {
		return out, err
	}
	_, _, err = mw.BeforeModelRewriteState(ctx, &adk.ChatModelAgentState{Messages: original}, nil)
	if err != nil {
		return out, err
	}
	out.FallbackUsed = fallback.calls > 0
	reduce, err := reduction.New(ctx, &reduction.Config{Backend: filesystem.NewInMemoryBackend(), MaxLengthForTrunc: 64, MaxTokensForClear: 256})
	if err != nil {
		return out, err
	}
	endpoint, err := reduce.WrapInvokableToolCall(ctx, func(context.Context, string, ...tool.Option) (string, error) {
		return strings.Repeat("large-result-", 40), nil
	}, &adk.ToolContext{Name: "demo_hello", CallID: "poc-reduction"})
	if err != nil {
		return out, err
	}
	reduced, err := endpoint(ctx, `{}`)
	if err != nil {
		return out, err
	}
	out.ToolTruncated = len(reduced) < len(strings.Repeat("large-result-", 40))
	return out, nil
}
