package einoadapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/adk/filesystem"
	"github.com/cloudwego/eino/adk/middlewares/reduction"
	"github.com/cloudwego/eino/adk/middlewares/summarization"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
)

// MiddlewareConfig is resolved once for each agent turn. A new turn receives a
// fresh projection of the tool scope and a fresh middleware chain.
type MiddlewareConfig struct {
	ContextWindowTokens int
	CheckModelWindow    bool
	PreserveTaskInput   bool
	SummaryTriggerRatio float64
	SummaryRetries      int
	FailoverRetries     int
	ReductionLength     int
	ReductionTokens     int
	Extensions          []MiddlewareExtension
	NativeMemory        *NativeMemoryConfig
	// MemoryRecall returns an untrusted reference section for the latest user text.
	// The business callback owns retrieval and provenance persistence.
	MemoryRecall        func(context.Context, string) (string, error)
	OnSummaryFallback   func(context.Context)
	OnSummaryStart      func(context.Context, int, int) error
	OnSummaryFailed     func(context.Context) error
	OnSummary           func(context.Context, SummaryEvent) error
	UsageBaselineTokens int
}

// SummaryEvent contains only the summarized projection. Original messages may
// include document text and must never be copied into an audit snapshot.
type SummaryEvent struct {
	Summary        string
	BeforeMessages int
	AfterMessages  int
	AfterTokens    int
}

type summaryAuditError struct{ err error }

func (e *summaryAuditError) Error() string { return e.err.Error() }
func (e *summaryAuditError) Unwrap() error { return e.err }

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
	summaryStarted := false
	var finalize summarization.FinalizeFunc
	if c.PreserveTaskInput {
		// Summaries may replace the tool history, but never the explicit task
		// (in particular, native images cannot be reconstructed from a summary).
		finalize = func(ctx context.Context, original []*schema.Message, summary *schema.Message) ([]*schema.Message, error) {
			for i, m := range original {
				if m != nil && m.Role == schema.User {
					rest := append([]*schema.Message{}, original[:i]...)
					rest = append(rest, original[i+1:]...)
					condensed, err := summarization.DefaultFinalize(ctx, rest, summary)
					if err != nil || len(condensed) == 0 {
						return nil, fmt.Errorf("unable to retain original task")
					}
					last := len(condensed) - 1
					return append(condensed[:last], m, condensed[last]), nil
				}
			}
			return nil, fmt.Errorf("missing original task")
		}
	}
	summary, err := summarization.New(ctx, &summarization.Config{
		Finalize: finalize,
		Model:    summaryModel,
		Trigger:  &summarization.TriggerCondition{ContextTokens: trigger},
		TokenCounter: func(ctx context.Context, input *summarization.TokenCounterInput) (int, error) {
			// The previous model invocation's reported input+output usage is
			// the floor. Rebuilding an ADK Agent each turn loses ResponseMeta
			// from canonical messages, so estimate the current projection too.
			estimate, err := estimateStateTokens(input)
			if err != nil {
				return 0, err
			}
			if c.PreserveTaskInput && !slices.ContainsFunc(input.Messages, func(m *schema.Message) bool { return m != nil && m.Role == schema.Tool }) {
				// Nothing can be condensed until the first tool result arrives.
				return 0, nil
			}
			if c.UsageBaselineTokens > estimate {
				estimate = c.UsageBaselineTokens
			}
			if estimate > trigger {
				if c.OnSummaryStart != nil {
					if err := c.OnSummaryStart(ctx, estimate, len(input.Messages)); err != nil {
						return 0, err
					}
				}
				summaryStarted = true
			}
			return estimate, nil
		},
		Callback: func(ctx context.Context, before, after adk.ChatModelAgentState) error {
			if c.OnSummary == nil {
				return nil
			}
			if len(after.Messages) == 0 || after.Messages[len(after.Messages)-1] == nil {
				return &summaryAuditError{err: fmt.Errorf("summarization returned no message")}
			}
			if err := c.OnSummary(ctx, SummaryEvent{Summary: after.Messages[len(after.Messages)-1].Content,
				BeforeMessages: len(before.Messages), AfterMessages: len(after.Messages), AfterTokens: estimateSummaryContentTokens(after.Messages)}); err != nil {
				return &summaryAuditError{err: err}
			}
			return nil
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
	handlers := []adk.ChatModelAgentMiddleware{reduce, &summaryFallback{BaseChatModelAgentMiddleware: &adk.BaseChatModelAgentMiddleware{}, summary: summary, notify: c.OnSummaryFallback, failed: c.OnSummaryFailed, started: &summaryStarted, maxTokens: c.ContextWindowTokens}}
	if c.MemoryRecall != nil {
		handlers = append(handlers, &memoryRecallMiddleware{BaseChatModelAgentMiddleware: &adk.BaseChatModelAgentMiddleware{}, recall: c.MemoryRecall})
	}
	if c.NativeMemory != nil {
		native := *c.NativeMemory
		native.Model = summaryModel
		handler, err := NativeAutoMemory(ctx, native, false)
		if err != nil {
			return nil, err
		}
		handlers = append(handlers, handler)
	}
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

// The Run context_assemble estimate counts serialized content parts, not Eino
// message metadata. Keep the post-summary gauge on that same content basis.
func estimateSummaryContentTokens(messages []*schema.Message) int {
	bytes := 0
	for _, message := range messages {
		if message == nil || message.Role == schema.System {
			continue
		}
		partType := aimodelruntime.PartInputText
		if message.Role == schema.Assistant {
			partType = aimodelruntime.PartOutputText
		}
		parts := []aimodelruntime.ContentPart{}
		if message.Content != "" {
			parts = append(parts, aimodelruntime.ContentPart{Type: partType, Text: message.Content})
		}
		for _, part := range message.UserInputMultiContent {
			if part.Text != "" {
				parts = append(parts, aimodelruntime.ContentPart{Type: partType, Text: part.Text})
			}
		}
		if len(parts) > 0 {
			encoded, _ := json.Marshal(parts)
			bytes += len(encoded)
		}
	}
	return (bytes + 3) / 4
}

// memoryRecallMiddleware runs after summarization, so the reference section
// exists only in the current model view and never enters canonical history.
type memoryRecallMiddleware struct {
	*adk.BaseChatModelAgentMiddleware
	recall func(context.Context, string) (string, error)
}

func (m *memoryRecallMiddleware) BeforeModelRewriteState(ctx context.Context, state *adk.ChatModelAgentState, _ *adk.ModelContext) (context.Context, *adk.ChatModelAgentState, error) {
	if state == nil {
		return ctx, state, nil
	}
	for i := len(state.Messages) - 1; i >= 0; i-- {
		message := state.Messages[i]
		if message == nil || message.Role != schema.User {
			continue
		}
		query := message.Content
		for _, part := range message.UserInputMultiContent {
			if part.Type == schema.ChatMessagePartType("text") && query == "" {
				query = part.Text
			}
		}
		if query == "" {
			continue
		}
		section, err := m.recall(ctx, query)
		if err != nil || section == "" {
			return ctx, state, err
		}
		next := *state
		next.Messages = make([]*schema.Message, 0, len(state.Messages)+1)
		next.Messages = append(next.Messages, state.Messages[:i]...)
		next.Messages = append(next.Messages, schema.UserMessage(section))
		next.Messages = append(next.Messages, state.Messages[i:]...)
		return ctx, &next, nil
	}
	return ctx, state, nil
}

// A failed summarizer must not discard the canonical user messages or end a
// turn that the context compactor has already brought under the model window.
type summaryFallback struct {
	*adk.BaseChatModelAgentMiddleware
	summary   adk.ChatModelAgentMiddleware
	notify    func(context.Context)
	failed    func(context.Context) error
	started   *bool
	maxTokens int
}

func (m *summaryFallback) BeforeModelRewriteState(ctx context.Context, state *adk.ChatModelAgentState, mc *adk.ModelContext) (context.Context, *adk.ChatModelAgentState, error) {
	if m.started != nil {
		*m.started = false
	}
	nextCtx, next, err := m.summary.BeforeModelRewriteState(ctx, state, mc)
	if err == nil {
		return nextCtx, next, nil
	}
	if m.started != nil && *m.started && m.failed != nil {
		if eventErr := m.failed(ctx); eventErr != nil {
			return nextCtx, next, errors.Join(err, eventErr)
		}
	}
	var auditErr *summaryAuditError
	if errors.As(err, &auditErr) {
		return nextCtx, next, err
	}
	estimate, countErr := estimateStateTokens(&summarization.TokenCounterInput{Messages: state.Messages})
	if countErr != nil || estimate > m.maxTokens {
		return nextCtx, next, err
	}
	if m.notify != nil {
		m.notify(ctx)
	}
	return ctx, state, nil
}
