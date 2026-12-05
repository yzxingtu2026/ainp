package einoadapter

import (
	"context"
	"fmt"
	"sync"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"
)

type pocMemoryCheckpoint struct {
	mu   sync.Mutex
	data map[string][]byte
}

func (s *pocMemoryCheckpoint) Get(_ context.Context, key string) ([]byte, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.data[key]
	return append([]byte(nil), v...), ok, nil
}
func (s *pocMemoryCheckpoint) Set(_ context.Context, key string, v []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data[key] = append([]byte(nil), v...)
	return nil
}

type pocInterruptAgent struct{}

func (pocInterruptAgent) Name(context.Context) string        { return "poc_interrupt" }
func (pocInterruptAgent) Description(context.Context) string { return "checkpoint feasibility probe" }
func (pocInterruptAgent) Run(ctx context.Context, _ *adk.AgentInput, _ ...adk.AgentRunOption) *adk.AsyncIterator[*adk.AgentEvent] {
	iter, gen := adk.NewAsyncIteratorPair[*adk.AgentEvent]()
	gen.Send(adk.Interrupt(ctx, "approval"))
	gen.Close()
	return iter
}
func (pocInterruptAgent) Resume(_ context.Context, _ *adk.ResumeInfo, _ ...adk.AgentRunOption) *adk.AsyncIterator[*adk.AgentEvent] {
	iter, gen := adk.NewAsyncIteratorPair[*adk.AgentEvent]()
	gen.Send(adk.EventFromMessage(schema.AssistantMessage("resumed", nil), nil, schema.Assistant, ""))
	gen.Close()
	return iter
}

// ProbePoCInterruptResume verifies the ADK checkpoint contract without a DB.
// The same Get/Set interface can be backed by a Postgres row keyed by tenant/run.
func ProbePoCInterruptResume(ctx context.Context) (bool, error) {
	store := &pocMemoryCheckpoint{data: map[string][]byte{}}
	runner := adk.NewRunner(ctx, adk.RunnerConfig{Agent: pocInterruptAgent{}, CheckPointStore: store, EnableStreaming: true})
	iter := runner.Run(ctx, []*schema.Message{schema.UserMessage("approve")}, adk.WithCheckPointID("issue6"))
	interrupted := false
	for ev, ok := iter.Next(); ok; ev, ok = iter.Next() {
		if ev.Err != nil {
			return false, ev.Err
		}
		if ev.Action != nil && ev.Action.Interrupted != nil {
			interrupted = true
		}
	}
	_, stored, _ := store.Get(ctx, "issue6")
	if !interrupted || !stored {
		return false, fmt.Errorf("interrupt was not checkpointed")
	}
	resumed, err := runner.Resume(ctx, "issue6")
	if err != nil {
		return false, err
	}
	answer := false
	for ev, ok := resumed.Next(); ok; ev, ok = resumed.Next() {
		if ev.Err != nil {
			return false, ev.Err
		}
		if ev.Output != nil && ev.Output.MessageOutput != nil {
			answer = true
		}
	}
	return answer, nil
}
