package einoadapter

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/adk/filesystem"
	"github.com/cloudwego/eino/adk/middlewares/reduction"
	"github.com/cloudwego/eino/adk/middlewares/summarization"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// MiddlewareConfig is resolved once for each agent turn. A new turn receives a
// fresh projection of the tool scope and a fresh middleware chain.
type MiddlewareConfig struct {
	ContextWindowTokens int
	SummaryTriggerRatio float64
	SummaryRetries      int
	FailoverRetries     int
	ReductionLength     int
	ReductionTokens     int
	Extensions          []MiddlewareExtension
	OnSummaryFallback   func(context.Context)
	UsageBaselineTokens int
}

// MiddlewareExtension is the registration point for adapters implemented in
// this package; business modules only select registered extension names.
type MiddlewareExtension func(context.Context) (adk.ChatModelAgentMiddleware, error)

func (c MiddlewareConfig) handlers(ctx context.Context, summaryModel model.BaseChatModel) ([]adk.ChatModelAgentMiddleware, error) {
	if summaryModel == nil || c.ContextWindowTokens <= 0 {
		return nil, fmt.Errorf("middleware requires a model and context window")
	}
	ratio := c.SummaryTriggerRatio
	if ratio == 0 {
		ratio = 0.85
	}
	if ratio < 0.8 || ratio > 0.9 {
		return nil, fmt.Errorf("summary trigger ratio must be between 0.8 and 0.9")
	}
	if c.SummaryRetries < 0 || c.FailoverRetries < 0 {
		return nil, fmt.Errorf("summary retry counts must be nonnegative")
	}
	retries, failovers := c.SummaryRetries, c.FailoverRetries
	trigger := int(float64(c.ContextWindowTokens) * ratio)
	summary, err := summarization.New(ctx, &summarization.Config{
		Model:   summaryModel,
		Trigger: &summarization.TriggerCondition{ContextTokens: trigger},
		TokenCounter: func(_ context.Context, input *summarization.TokenCounterInput) (int, error) {
			// The previous model invocation's reported input+output usage is
			// the floor. Rebuilding an ADK Agent each turn loses ResponseMeta
			// from canonical messages, so estimate the current projection too.
			encoded, err := json.Marshal(input)
			if err != nil {
				return 0, err
			}
			estimate := (len(encoded) + 3) / 4
			if c.UsageBaselineTokens > estimate {
				return c.UsageBaselineTokens, nil
			}
			return estimate, nil
		},
		Retry: &summarization.RetryConfig{MaxRetries: &retries,
			BackoffFunc: func(context.Context, int, *schema.Message, error) time.Duration { return 0 }},
		Failover: &summarization.FailoverConfig{MaxRetries: &failovers},
	})
	if err != nil {
		return nil, err
	}
	length, tokens := c.ReductionLength, c.ReductionTokens
	if length <= 0 {
		length = 8192
	}
	if tokens <= 0 {
		tokens = trigger
	}
	reduce, err := reduction.New(ctx, &reduction.Config{Backend: filesystem.NewInMemoryBackend(), MaxLengthForTrunc: length, MaxTokensForClear: int64(tokens)})
	if err != nil {
		return nil, err
	}
	handlers := []adk.ChatModelAgentMiddleware{reduce, &summaryFallback{BaseChatModelAgentMiddleware: &adk.BaseChatModelAgentMiddleware{}, summary: summary, notify: c.OnSummaryFallback}}
	for _, extension := range c.Extensions {
		if extension == nil {
			return nil, fmt.Errorf("nil middleware extension")
		}
		handler, err := extension(ctx)
		if err != nil {
			return nil, err
		}
		if handler == nil {
			return nil, fmt.Errorf("middleware extension returned nil")
		}
		handlers = append(handlers, handler)
	}
	return handlers, nil
}

// A failed summarizer must not discard the canonical user messages or end a
// turn that the context compactor has already brought under the model window.
type summaryFallback struct {
	*adk.BaseChatModelAgentMiddleware
	summary adk.ChatModelAgentMiddleware
	notify  func(context.Context)
}

func (m *summaryFallback) BeforeModelRewriteState(ctx context.Context, state *adk.ChatModelAgentState, mc *adk.ModelContext) (context.Context, *adk.ChatModelAgentState, error) {
	nextCtx, next, err := m.summary.BeforeModelRewriteState(ctx, state, mc)
	if err == nil {
		return nextCtx, next, nil
	}
	if m.notify != nil {
		m.notify(ctx)
	}
	return ctx, state, nil
}
