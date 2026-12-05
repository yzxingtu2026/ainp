package einoadapter

import (
	"context"
	"fmt"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"
)

// RunTurnLoop makes ADK's TurnLoop own the lifetime of a Run. The callback
// performs one durable model/tool turn and returns whether another turn is
// needed. TurnLoop supplies cancellation, sequencing and a Runner for turns.
func RunTurnLoop(ctx context.Context, turn func(context.Context) (bool, error)) error {
	if turn == nil {
		return fmt.Errorf("turn callback is required")
	}
	loop := adk.NewTurnLoop(adk.TurnLoopConfig[int, *schema.Message]{
		GenInput: func(_ context.Context, _ *adk.TurnLoop[int, *schema.Message], items []int) (*adk.GenInputResult[int, *schema.Message], error) {
			return &adk.GenInputResult[int, *schema.Message]{Consumed: items,
				Input: &adk.AgentInput{Messages: []*schema.Message{schema.UserMessage("continue")}}}, nil
		},
		PrepareAgent: func(_ context.Context, _ *adk.TurnLoop[int, *schema.Message], _ []int) (adk.Agent, error) {
			return &durableTurnAgent{turn: turn}, nil
		},
		OnAgentEvents: func(_ context.Context, tc *adk.TurnContext[int, *schema.Message], events *adk.AsyncIterator[*adk.AgentEvent]) error {
			continueRun := false
			for event, ok := events.Next(); ok; event, ok = events.Next() {
				if event.Err != nil {
					return event.Err
				}
				if event.Output != nil {
					value, valid := event.Output.CustomizedOutput.(bool)
					if !valid {
						return fmt.Errorf("turn result is invalid")
					}
					continueRun = value
				}
			}
			if continueRun {
				tc.Loop.Push(1)
			} else {
				tc.Loop.Stop()
			}
			return nil
		},
	})
	loop.Push(1)
	loop.Run(ctx)
	state := loop.Wait()
	return state.ExitReason
}

type durableTurnAgent struct {
	turn func(context.Context) (bool, error)
}

func (*durableTurnAgent) Name(context.Context) string { return "ainp_durable_turn" }
func (*durableTurnAgent) Description(context.Context) string {
	return "Executes one persisted agent turn"
}
func (a *durableTurnAgent) Run(ctx context.Context, _ *adk.AgentInput, _ ...adk.AgentRunOption) *adk.AsyncIterator[*adk.AgentEvent] {
	iter, generator := adk.NewAsyncIteratorPair[*adk.AgentEvent]()
	go func() {
		defer generator.Close()
		continueRun, err := a.turn(ctx)
		if err != nil {
			generator.Send(&adk.AgentEvent{Err: err})
			return
		}
		generator.Send(&adk.AgentEvent{Output: &adk.AgentOutput{CustomizedOutput: continueRun}})
	}()
	return iter
}
