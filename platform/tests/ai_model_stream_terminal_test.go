package tests

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync/atomic"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
)

func TestCollectModelStreamPreservesTerminalCategoriesAndPartialOutput(t *testing.T) {
	tests := []struct {
		name          string
		events        []aimodelruntime.StreamEvent
		category      aimodelruntime.ErrorCategory
		wantText      string
		wantArguments string
	}{
		{name: "timeout before first token", category: aimodelruntime.ErrorTimeout},
		{
			name: "timeout after text delta",
			events: []aimodelruntime.StreamEvent{
				{Type: aimodelruntime.EventResponseStarted, Sequence: 1},
				{Type: aimodelruntime.EventOutputItemStarted, Sequence: 2, ItemID: "text-1"},
				{Type: aimodelruntime.EventOutputTextDelta, Sequence: 3, ItemID: "text-1", Delta: "partial"},
			},
			category: aimodelruntime.ErrorTimeout,
			wantText: "partial",
		},
		{
			name: "timeout during tool arguments",
			events: []aimodelruntime.StreamEvent{
				{Type: aimodelruntime.EventResponseStarted, Sequence: 1},
				{Type: aimodelruntime.EventToolCallStarted, Sequence: 2, ItemID: "tool-1", Item: &aimodelruntime.OutputItem{ID: "tool-1", Type: aimodelruntime.PartToolCall, ToolCallID: "call-1", ToolName: "lookup"}},
				{Type: aimodelruntime.EventToolArgumentsDelta, Sequence: 3, ItemID: "tool-1", Delta: `{"id":`},
			},
			category:      aimodelruntime.ErrorTimeout,
			wantArguments: `{"id":`,
		},
		{name: "categorized provider error", category: aimodelruntime.ErrorProviderUnavailable},
		{name: "user cancellation", category: aimodelruntime.ErrorCancelled},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			events := make(chan aimodelruntime.StreamEvent, len(tt.events))
			for _, event := range tt.events {
				events <- event
			}
			close(events)
			terminal := make(chan error, 1)
			terminal <- &aimodelruntime.RuntimeError{Category: tt.category, Message: "fixture terminal"}
			close(terminal)

			response, err := aimodelruntime.CollectStream(aimodelruntime.ResultStream{InvocationID: "inv-1", Events: events, Terminal: terminal}, nil)
			assertRuntimeCategory(t, err, tt.category)
			if response.InvocationID != "inv-1" {
				t.Fatalf("invocation id=%q", response.InvocationID)
			}
			if tt.wantText != "" && (len(response.Output) != 1 || response.Output[0].Text != tt.wantText) {
				t.Fatalf("partial text response=%#v", response.Output)
			}
			if tt.wantArguments != "" {
				if len(response.Output) != 1 || string(response.Output[0].Arguments) != tt.wantArguments {
					t.Fatalf("partial tool response=%#v", response.Output)
				}
				if jsonComplete(response.Output[0].Arguments) {
					t.Fatal("incomplete tool arguments became executable JSON")
				}
			}
		})
	}
}

func TestValidatedModelStreamProtocolFailures(t *testing.T) {
	tests := []struct {
		name   string
		events []aimodelruntime.StreamEvent
	}{
		{name: "missing terminal", events: []aimodelruntime.StreamEvent{{Type: aimodelruntime.EventResponseStarted, Sequence: 1}}},
		{name: "non monotonic", events: []aimodelruntime.StreamEvent{{Type: aimodelruntime.EventResponseStarted, Sequence: 1}, {Type: aimodelruntime.EventUsageUpdated, Sequence: 1}}},
		{name: "duplicate start", events: []aimodelruntime.StreamEvent{{Type: aimodelruntime.EventResponseStarted, Sequence: 1}, {Type: aimodelruntime.EventResponseStarted, Sequence: 2}}},
		{name: "item not started", events: []aimodelruntime.StreamEvent{{Type: aimodelruntime.EventResponseStarted, Sequence: 1}, {Type: aimodelruntime.EventOutputTextDelta, Sequence: 2, ItemID: "missing", Delta: "x"}}},
		{name: "terminal before start", events: []aimodelruntime.StreamEvent{{Type: aimodelruntime.EventResponseCompleted, Sequence: 1}}},
		{name: "event after terminal", events: []aimodelruntime.StreamEvent{{Type: aimodelruntime.EventResponseStarted, Sequence: 1}, {Type: aimodelruntime.EventResponseCompleted, Sequence: 2}, {Type: aimodelruntime.EventUsageUpdated, Sequence: 3}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stream := aimodelruntime.ValidateStream(&runtimeSliceStream{events: tt.events})
			var err error
			for err == nil {
				_, err = stream.Recv(context.Background())
			}
			assertRuntimeCategory(t, err, aimodelruntime.ErrorStreamProtocol)
		})
	}
}

func TestValidatedModelStreamTerminalWinsDeadlineRace(t *testing.T) {
	source := &runtimeStepStream{steps: []runtimeStreamStep{
		{event: aimodelruntime.StreamEvent{Type: aimodelruntime.EventResponseStarted, Sequence: 1}},
		{event: aimodelruntime.StreamEvent{Type: aimodelruntime.EventResponseCompleted, Sequence: 2, FinishReason: aimodelruntime.FinishCompleted}},
		{err: context.DeadlineExceeded},
	}}
	stream := aimodelruntime.ValidateStream(source)
	if _, err := stream.Recv(context.Background()); err != nil {
		t.Fatal(err)
	}
	event, err := stream.Recv(context.Background())
	if err != nil || event.Type != aimodelruntime.EventResponseCompleted {
		t.Fatalf("terminal lost to deadline: event=%#v err=%v", event, err)
	}
	if _, err = stream.Recv(context.Background()); !errors.Is(err, io.EOF) {
		t.Fatalf("post-terminal recv=%v, want EOF", err)
	}
}

func TestCollectModelStreamFailsClosedWithoutTerminalResult(t *testing.T) {
	events := make(chan aimodelruntime.StreamEvent)
	close(events)
	_, err := aimodelruntime.CollectStream(aimodelruntime.ResultStream{Events: events}, nil)
	assertRuntimeCategory(t, err, aimodelruntime.ErrorStreamProtocol)
}

func TestCollectModelStreamCancelsProducerOnObserverFailure(t *testing.T) {
	events := make(chan aimodelruntime.StreamEvent, 3)
	events <- aimodelruntime.StreamEvent{Type: aimodelruntime.EventResponseStarted, Sequence: 1}
	events <- aimodelruntime.StreamEvent{Type: aimodelruntime.EventOutputItemStarted, Sequence: 2, ItemID: "text-1"}
	events <- aimodelruntime.StreamEvent{Type: aimodelruntime.EventOutputTextDelta, Sequence: 3, ItemID: "text-1", Delta: "x"}
	close(events)
	terminal := make(chan error, 1)
	terminal <- nil
	close(terminal)
	var cancelled atomic.Int32
	want := errors.New("observer failed")
	_, err := aimodelruntime.CollectStream(aimodelruntime.ResultStream{Events: events, Terminal: terminal, Cancel: func() { cancelled.Add(1) }}, func(aimodelruntime.StreamEvent) error { return want })
	if !errors.Is(err, want) || cancelled.Load() != 1 {
		t.Fatalf("err=%v cancel calls=%d", err, cancelled.Load())
	}
}

type runtimeStreamStep struct {
	event       aimodelruntime.StreamEvent
	err         error
	waitContext bool
}

type runtimeStepStream struct {
	steps  []runtimeStreamStep
	index  int
	closed atomic.Bool
}

func (s *runtimeStepStream) Recv(ctx context.Context) (aimodelruntime.StreamEvent, error) {
	if s.index >= len(s.steps) {
		return aimodelruntime.StreamEvent{}, io.EOF
	}
	step := s.steps[s.index]
	s.index++
	if step.waitContext {
		<-ctx.Done()
		return aimodelruntime.StreamEvent{}, ctx.Err()
	}
	return step.event, step.err
}

func (s *runtimeStepStream) Close() error {
	s.closed.Store(true)
	return nil
}

func assertRuntimeCategory(t *testing.T, err error, want aimodelruntime.ErrorCategory) {
	t.Helper()
	var runtimeErr *aimodelruntime.RuntimeError
	if !errors.As(err, &runtimeErr) || runtimeErr.Category != want {
		t.Fatalf("error=%v category=%v, want %s", err, runtimeErr, want)
	}
}

func jsonComplete(value []byte) bool {
	var target any
	return len(value) > 0 && json.Unmarshal(value, &target) == nil
}
