package einoadapter

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/cloudwego/eino-ext/components/model/claude"
	"github.com/cloudwego/eino-ext/components/model/openai"
	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/adk/filesystem"
	"github.com/cloudwego/eino/adk/middlewares/reduction"
	"github.com/cloudwego/eino/adk/middlewares/summarization"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
)

// PoCModelConfig is intentionally separate from the production model resolver.
// The caller supplies only the Issue #6 test credentials and protocol.
type PoCModelConfig struct{ Protocol, BaseURL, Model, APIKey string }

func NewPoCModel(ctx context.Context, c PoCModelConfig) (model.BaseChatModel, error) {
	if c.BaseURL == "" || c.Model == "" || c.APIKey == "" {
		return nil, fmt.Errorf("PoC model configuration is incomplete")
	}
	switch c.Protocol {
	case "openai_compatible":
		// The eino-ext OpenAI client appends /chat/completions to BaseURL, so the
		// endpoint must carry its version segment (/v1, or a provider's /api/v3).
		base := aimodel.NormalizeEndpoint(c.BaseURL)
		return openai.NewChatModel(ctx, &openai.ChatModelConfig{BaseURL: base, Model: c.Model, APIKey: c.APIKey})
	case "anthropic":
		base := aimodel.AnthropicEndpoint(c.BaseURL)
		return claude.NewChatModel(ctx, &claude.Config{BaseURL: &base, Model: c.Model, APIKey: c.APIKey, MaxTokens: 1024})
	default:
		return nil, fmt.Errorf("unsupported PoC protocol %q", c.Protocol)
	}
}

// PoCActionTool invokes the existing read-only Action through the canonical registry.
// The PoC caller is responsible for supplying an authenticated test actor.
type PoCActionTool struct {
	Registry              *action.Registry
	ID, Name, Description string
}

func (t *PoCActionTool) Info(context.Context) (*schema.ToolInfo, error) {
	if t.Registry == nil {
		return nil, fmt.Errorf("Action registry is required")
	}
	if t.ID != "demo.hello" {
		return nil, fmt.Errorf("PoC only permits demo.hello")
	}
	_, ok := t.Registry.Get(t.ID)
	if !ok {
		return nil, fmt.Errorf("Action %q is not registered", t.ID)
	}
	return &schema.ToolInfo{Name: t.Name, Desc: t.Description}, nil
}
func (t *PoCActionTool) InvokableRun(ctx context.Context, args string, _ ...tool.Option) (string, error) {
	if !json.Valid([]byte(args)) {
		return "", fmt.Errorf("invalid tool arguments")
	}
	if _, err := t.Info(ctx); err != nil {
		return "", err
	}
	v, err := t.Registry.Invoke(ctx, t.ID, json.RawMessage(args))
	if err != nil {
		return "", err
	}
	return marshalPoCActionResult(v)
}

// PoCTrace contains observable facts only; no prompt, tool result or credential.
type PoCTrace struct {
	AssistantEvents, ToolEvents, Chunks int
	Interrupted                         bool
}

type PoCMessage struct{ Role, Content string }

// RunPoC executes one ADK turn with streaming, optional middleware and checkpointing.
func RunPoC(ctx context.Context, m model.BaseChatModel, actionTool tool.BaseTool, store CheckPointStore, checkpointID string, messages []PoCMessage, useMiddleware bool) (PoCTrace, error) {
	var trace PoCTrace
	if m == nil {
		return trace, fmt.Errorf("model is required")
	}
	handlers := []adk.ChatModelAgentMiddleware{}
	if useMiddleware {
		summary, err := summarization.New(ctx, &summarization.Config{Model: m, Trigger: &summarization.TriggerCondition{ContextTokens: 800}, Retry: &summarization.RetryConfig{}})
		if err != nil {
			return trace, err
		}
		reduce, err := reduction.New(ctx, &reduction.Config{Backend: filesystem.NewInMemoryBackend(), MaxLengthForTrunc: 128, MaxTokensForClear: 800})
		if err != nil {
			return trace, err
		}
		handlers = append(handlers, reduce, summary)
	}
	var tools []tool.BaseTool
	if actionTool != nil {
		tools = append(tools, actionTool)
	}
	input := make([]*schema.Message, 0, len(messages))
	for _, msg := range messages {
		switch msg.Role {
		case "user":
			input = append(input, schema.UserMessage(msg.Content))
		case "assistant":
			input = append(input, schema.AssistantMessage(msg.Content, nil))
		default:
			return trace, fmt.Errorf("unsupported PoC message role %q", msg.Role)
		}
	}
	agent, err := adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{Name: "issue6_poc", Instruction: "Answer briefly.", Model: m, ToolsConfig: adk.ToolsConfig{ToolsNodeConfig: compose.ToolsNodeConfig{Tools: tools}}, Handlers: handlers, MaxIterations: 4})
	if err != nil {
		return trace, err
	}
	runner := adk.NewRunner(ctx, adk.RunnerConfig{Agent: agent, EnableStreaming: true, CheckPointStore: store})
	opts := []adk.AgentRunOption{}
	if checkpointID != "" {
		opts = append(opts, adk.WithCheckPointID(checkpointID))
	}
	iter := runner.Run(ctx, input, opts...)
	for ev, ok := iter.Next(); ok; ev, ok = iter.Next() {
		if ev.Err != nil {
			return trace, ev.Err
		}
		if ev.Action != nil && ev.Action.Interrupted != nil {
			trace.Interrupted = true
		}
		if ev.Output == nil || ev.Output.MessageOutput == nil {
			continue
		}
		out := ev.Output.MessageOutput
		switch out.Role {
		case schema.Assistant:
			trace.AssistantEvents++
		case schema.Tool:
			trace.ToolEvents++
		}
		if out.MessageStream != nil {
			for {
				_, e := out.MessageStream.Recv()
				if e == io.EOF {
					break
				}
				if e != nil {
					return trace, e
				}
				trace.Chunks++
			}
			out.MessageStream.Close()
		}
	}
	return trace, nil
}

// ResumePoC exercises an interrupted tool with the same agent configuration.
// Production resume remains the responsibility of the Run lifecycle (#11).
func ResumePoC(ctx context.Context, m model.BaseChatModel, actionTool tool.BaseTool, store CheckPointStore, checkpointID string) (PoCTrace, error) {
	var trace PoCTrace
	if m == nil || actionTool == nil || store == nil || checkpointID == "" {
		return trace, fmt.Errorf("PoC resume configuration is incomplete")
	}
	agent, err := adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{Name: "issue6_poc", Instruction: "Answer briefly.", Model: m, ToolsConfig: adk.ToolsConfig{ToolsNodeConfig: compose.ToolsNodeConfig{Tools: []tool.BaseTool{actionTool}}}, MaxIterations: 4})
	if err != nil {
		return trace, err
	}
	runner := adk.NewRunner(ctx, adk.RunnerConfig{Agent: agent, EnableStreaming: true, CheckPointStore: store})
	iter, err := runner.Resume(ctx, checkpointID)
	if err != nil {
		return trace, err
	}
	for event, ok := iter.Next(); ok; event, ok = iter.Next() {
		if event.Err != nil {
			return trace, event.Err
		}
		if event.Action != nil && event.Action.Interrupted != nil {
			trace.Interrupted = true
		}
		if event.Output != nil && event.Output.MessageOutput != nil {
			switch event.Output.MessageOutput.Role {
			case schema.Tool:
				trace.ToolEvents++
			case schema.Assistant:
				trace.AssistantEvents++
			}
			if stream := event.Output.MessageOutput.MessageStream; stream != nil {
				for {
					_, recvErr := stream.Recv()
					if recvErr == io.EOF {
						break
					}
					if recvErr != nil {
						return trace, recvErr
					}
				}
				stream.Close()
			}
		}
	}
	return trace, nil
}

func marshalPoCActionResult(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// NewScriptedPoCModel gives the PoC an offline streaming fixture. It emits one
// tool call, consumes its result, and responds on a later user turn.
func NewScriptedPoCModel() model.BaseChatModel { return scriptedPoCModel{} }

type scriptedPoCModel struct{}

func (scriptedPoCModel) Generate(_ context.Context, input []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	var toolSeen bool
	var secondTurn bool
	for _, m := range input {
		if m.Role == schema.Tool {
			toolSeen = true
		}
		if m.Role == schema.User && strings.Contains(m.Content, "second") {
			secondTurn = true
		}
	}
	if secondTurn {
		return schema.AssistantMessage("second turn complete", nil), nil
	}
	if toolSeen {
		return schema.AssistantMessage("tool result received", nil), nil
	}
	return schema.AssistantMessage("", []schema.ToolCall{{ID: "poc-call-1", Type: "function", Function: schema.FunctionCall{Name: "demo_hello", Arguments: `{"name":"PoC"}`}}}), nil
}
func (m scriptedPoCModel) Stream(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	out, err := m.Generate(ctx, input, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{out}), nil
}
