package einoadapter

import (
	"context"
	"errors"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/adk/middlewares/automemory/dream"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// DreamPlanner maps the native Dream prompt to the platform's metered model.
// The changed files are already hydrated. Return the structured plan as the
// Dream agent's final answer; the owner applies it after a transactional fence.
type DreamPlanner func(context.Context, string) (string, error)

func RunDreamPlan(ctx context.Context, c NativeMemoryConfig, plan DreamPlanner) (string, error) {
	if plan == nil {
		return "", errors.New("missing dream planner")
	}
	c.Model = dreamPlanModel{plan}
	if err := c.validate(); err != nil {
		return "", err
	}
	var body string
	collect := func(_ context.Context, iter *adk.AsyncIterator[*adk.AgentEvent]) error {
		for {
			e, more := iter.Next()
			if !more {
				break
			}
			if e.Err != nil {
				return e.Err
			}
			if e.Output == nil || e.Output.MessageOutput == nil {
				continue
			}
			msg, err := e.Output.MessageOutput.GetMessage()
			if err != nil {
				return err
			}
			if msg != nil && msg.Role == schema.Assistant {
				body = msg.Content
			}
		}
		if body == "" {
			return errors.New("empty dream result")
		}
		return nil
	}
	err := dream.Run(ctx, &dream.Config[*schema.Message]{MemoryDirectory: c.directory(), MemoryBackend: c.backend(), Model: c.Model, SessionID: c.SessionID, HandleIterator: collect}, &dream.RunRequest{SessionID: c.SessionID})
	return body, err
}

type dreamPlanModel struct{ plan DreamPlanner }

func (m dreamPlanModel) WithTools(_ []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}
func (m dreamPlanModel) Generate(ctx context.Context, messages []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	var instruction string
	for _, msg := range messages {
		if msg == nil {
			continue
		}
		if msg.Role == schema.User {
			instruction = msg.Content
		}
	}
	if instruction == "" {
		return nil, errors.New("missing dream instructions")
	}
	body, err := m.plan(ctx, instruction)
	if err != nil {
		return nil, err
	}
	return schema.AssistantMessage(body, nil), nil
}
func (m dreamPlanModel) Stream(ctx context.Context, messages []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	msg, err := m.Generate(ctx, messages, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{msg}), nil
}
