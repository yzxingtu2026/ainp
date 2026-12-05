package fixture

import (
	"context"
	"fmt"
	"io"
	"sync"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
)

// LiveObserver records summarizer output while preserving the real provider
// model. It is used by live regression tests, never by the runtime.
type LiveObserver struct {
	einoadapter.RuntimeModel
	mu       sync.Mutex
	count    int
	summary  string
	modelErr error
}

func NewLiveObserver(model einoadapter.RuntimeModel) *LiveObserver {
	return &LiveObserver{RuntimeModel: model}
}

func (o *LiveObserver) EinoModel() model.BaseChatModel {
	return &observedModel{BaseChatModel: o.RuntimeModel.EinoModel(), observer: o}
}

func (o *LiveObserver) LatestSummary() (int, string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.count, o.summary
}

// ModelError records provider failures separately from ADK and test callbacks.
// Callers must not print the error text: provider errors may contain secrets.
func (o *LiveObserver) ModelError() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.modelErr
}

func (o *LiveObserver) recordModelError(err error) {
	if err == nil || err == io.EOF {
		return
	}
	o.mu.Lock()
	o.modelErr = err
	o.mu.Unlock()
}

type observedModel struct {
	model.BaseChatModel
	observer *LiveObserver
}

func (m *observedModel) Generate(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	answer, err := m.BaseChatModel.Generate(ctx, input, opts...)
	m.observer.recordModelError(err)
	if err == nil && answer != nil && answer.Content != "" {
		m.observer.mu.Lock()
		m.observer.summary = answer.Content
		m.observer.count++
		m.observer.mu.Unlock()
	}
	return answer, err
}

func (m *observedModel) Stream(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	source, err := m.BaseChatModel.Stream(ctx, input, opts...)
	if err != nil {
		m.observer.recordModelError(err)
		return nil, err
	}
	reader, writer := schema.Pipe[*schema.Message](16)
	go func() {
		defer source.Close()
		defer writer.Close()
		for {
			chunk, readErr := source.Recv()
			if readErr == io.EOF {
				return
			}
			if readErr != nil {
				m.observer.recordModelError(readErr)
				writer.Send(nil, readErr)
				return
			}
			if writer.Send(chunk, nil) {
				return
			}
		}
	}()
	return reader, nil
}

// SummaryState captures the actual text state after production summarization.
// The next test turn can consume it without importing Eino types.
type SummaryState struct {
	mu       sync.Mutex
	messages []aimodelruntime.Message
}

func (s *SummaryState) Messages() []aimodelruntime.Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]aimodelruntime.Message(nil), s.messages...)
}

func (s *SummaryState) Extension() einoadapter.MiddlewareExtension {
	return func(context.Context) (adk.ChatModelAgentMiddleware, error) {
		return &summaryStateMiddleware{BaseChatModelAgentMiddleware: &adk.BaseChatModelAgentMiddleware{}, state: s}, nil
	}
}

type summaryStateMiddleware struct {
	*adk.BaseChatModelAgentMiddleware
	state *SummaryState
}

func (m *summaryStateMiddleware) BeforeModelRewriteState(ctx context.Context, state *adk.ChatModelAgentState, _ *adk.ModelContext) (context.Context, *adk.ChatModelAgentState, error) {
	messages := make([]aimodelruntime.Message, 0, len(state.Messages))
	for _, message := range state.Messages {
		if message == nil || message.Content == "" || message.Role == schema.System {
			continue // RunAgentTurn supplies the same system instruction next turn.
		}
		if message.Role != schema.User && message.Role != schema.Assistant {
			return ctx, state, fmt.Errorf("unexpected role in compressed dialogue")
		}
		partType := aimodelruntime.PartInputText
		if message.Role == schema.Assistant {
			partType = aimodelruntime.PartOutputText
		}
		messages = append(messages, aimodelruntime.Message{Role: aimodelruntime.Role(message.Role),
			Content: []aimodelruntime.ContentPart{{Type: partType, Text: message.Content}}})
	}
	m.state.mu.Lock()
	m.state.messages = messages
	m.state.mu.Unlock()
	return ctx, state, nil
}
