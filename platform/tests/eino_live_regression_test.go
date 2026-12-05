package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	einomodel "github.com/yzxingtu2026/ainp/platform/framework/einoadapter/model"
)

type liveLLMConfig struct {
	protocol, baseURL, model, apiKey string
}

func liveLLMFromEnv(prefix, protocol string) (liveLLMConfig, bool) {
	c := liveLLMConfig{protocol: protocol, baseURL: strings.TrimSpace(os.Getenv(prefix + "BASE_URL")),
		model: strings.TrimSpace(os.Getenv(prefix + "MODEL")), apiKey: strings.TrimSpace(os.Getenv(prefix + "API_KEY"))}
	return c, c.baseURL != "" && c.model != "" && c.apiKey != ""
}

func TestLiveLLMIncompleteConfig(t *testing.T) {
	for _, key := range []string{"BASE_URL", "MODEL", "API_KEY"} {
		t.Setenv("AINP_TEST_LLM_"+key, "")
	}
	if _, ok := liveLLMFromEnv("AINP_TEST_LLM_", aimodel.ProtocolOpenAICompatible); ok {
		t.Fatal("incomplete OpenAI-compatible configuration was accepted")
	}
	for _, key := range []string{"BASE_URL", "MODEL", "API_KEY"} {
		t.Setenv("AINP_TEST_LLM_RESPONSES_"+key, "")
	}
	if _, ok := liveLLMFromEnv("AINP_TEST_LLM_RESPONSES_", aimodel.ProtocolAnthropic); ok {
		t.Fatal("incomplete Anthropic configuration was accepted")
	}
}

type observedLiveModel struct {
	einoadapter.RuntimeModel
	summaries atomic.Int32
}

func (m *observedLiveModel) EinoModel() model.BaseChatModel {
	return &countedLiveModel{BaseChatModel: m.RuntimeModel.EinoModel(), summaries: &m.summaries}
}

type countedLiveModel struct {
	model.BaseChatModel
	summaries *atomic.Int32
}

func (m *countedLiveModel) Generate(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	answer, err := m.BaseChatModel.Generate(ctx, input, opts...)
	if err == nil && answer != nil && answer.Content != "" {
		m.summaries.Add(1)
	}
	return answer, err
}

func newObservedLiveModel(t *testing.T, c liveLLMConfig) *observedLiveModel {
	t.Helper()
	base, err := (einomodel.Factory{}).New(context.Background(), einoadapter.ChatModelConfig{
		ModelAlias: "live-regression", Model: &aimodel.ResolvedModel{
			Protocol: c.protocol, BaseURL: c.baseURL, RemoteModelID: c.model,
			Credential: c.apiKey, ModelType: aimodel.ModelTypeChat,
		},
	})
	if err != nil {
		t.Fatal("cannot initialize live model adapter")
	}
	runtimeModel, ok := base.(einoadapter.RuntimeModel)
	if !ok {
		t.Fatal("live model adapter has no ADK bridge")
	}
	return &observedLiveModel{RuntimeModel: runtimeModel}
}

func liveText(role aimodelruntime.Role, text string) aimodelruntime.Message {
	partType := aimodelruntime.PartInputText
	if role == aimodelruntime.RoleAssistant {
		partType = aimodelruntime.PartOutputText
	}
	return aimodelruntime.Message{Role: role, Content: []aimodelruntime.ContentPart{{Type: partType, Text: text}}}
}

func TestEinoLiveLongDialogueSurvivesRepeatedSummaries(t *testing.T) {
	for _, tc := range []struct{ name, prefix, protocol string }{
		{"openai_compatible", "AINP_TEST_LLM_", aimodel.ProtocolOpenAICompatible},
		{"anthropic", "AINP_TEST_LLM_RESPONSES_", aimodel.ProtocolAnthropic},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config, ok := liveLLMFromEnv(tc.prefix, tc.protocol)
			if !ok {
				t.Skip("live LLM variables are incomplete")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()
			m := newObservedLiveModel(t, config)
			const fact = "amber-742"
			messages := []aimodelruntime.Message{liveText(aimodelruntime.RoleUser, "Remember this exact project code: "+fact+". Preserve it when summarizing.")}
			for round := 0; round < 3; round++ {
				for i := 0; i < 8; i++ {
					filler := fmt.Sprintf("Meeting note %d.%d: ", round, i) + strings.Repeat("The inventory count was reviewed and no action was required. ", 24)
					messages = append(messages, liveText(aimodelruntime.RoleUser, filler), liveText(aimodelruntime.RoleAssistant, "Acknowledged the inventory note."))
				}
				question := "Reply with OK."
				if round == 2 {
					question = "What exact project code did I ask you to remember at the start? Reply with only the code."
				}
				messages = append(messages, liveText(aimodelruntime.RoleUser, question))
				var answer string
				result, err := einoadapter.RunAgentTurn(ctx, m, aimodelruntime.GenerateRequest{
					ModelAlias: "live-regression", Instructions: "Preserve the project code through summaries. Answer the latest user question concisely.", Messages: messages,
				}, nil, einoadapter.MiddlewareConfig{ContextWindowTokens: 1200, SummaryRetries: 2, FailoverRetries: 1},
					einoadapter.TurnCallbacks{AfterModel: func(_ context.Context, response aimodelruntime.GenerateResponse) error {
						for _, item := range response.Output {
							if item.Type == aimodelruntime.PartOutputText {
								answer += item.Text
							}
						}
						return nil
					}, ExecuteTool: func(context.Context, aimodelruntime.OutputItem) error { return fmt.Errorf("unexpected tool call") }})
				if err != nil || result.Interrupted {
					t.Fatalf("long dialogue turn %d failed (provider details omitted): %T", round+1, err)
				}
				if round == 2 && !strings.Contains(answer, fact) {
					t.Fatal("project code was lost after repeated summaries")
				}
				messages = append(messages, liveText(aimodelruntime.RoleAssistant, answer))
			}
			if got := m.summaries.Load(); got < 2 {
				t.Fatalf("only %d successful summaries across three turns", got)
			}
		})
	}
}

func TestEinoLiveLongTaskCompletesFiftyToolCalls(t *testing.T) {
	for _, tc := range []struct{ name, prefix, protocol string }{
		{"openai_compatible", "AINP_TEST_LLM_", aimodel.ProtocolOpenAICompatible},
		{"anthropic", "AINP_TEST_LLM_RESPONSES_", aimodel.ProtocolAnthropic},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config, ok := liveLLMFromEnv(tc.prefix, tc.protocol)
			if !ok {
				t.Skip("live LLM variables are incomplete")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
			defer cancel()
			m := newObservedLiveModel(t, config)
			messages := []aimodelruntime.Message{liveText(aimodelruntime.RoleUser, "Call increment once per turn until it reports completed=50. Then reply DONE. Do not stop early.")}
			tool := aimodelruntime.ToolDefinition{Name: "increment", Description: "Advance the test counter by exactly one and return its completed count", Parameters: json.RawMessage(`{"type":"object","properties":{}}`)}
			completed := 0
			var final string
			err := einoadapter.RunTurnLoop(ctx, func(ctx context.Context) (bool, error) {
				response, err := einoadapter.RunAgentTurn(ctx, m, aimodelruntime.GenerateRequest{
					ModelAlias: "live-regression", Instructions: "You must call increment exactly once per turn while completed is below 50. The tool result is authoritative. When completed reaches 50, answer DONE without another call.", Messages: messages,
				}, []aimodelruntime.ToolDefinition{tool}, einoadapter.MiddlewareConfig{ContextWindowTokens: 100000},
					einoadapter.TurnCallbacks{AfterModel: func(_ context.Context, result aimodelruntime.GenerateResponse) error {
						parts := make([]aimodelruntime.ContentPart, 0, len(result.Output))
						for _, item := range result.Output {
							switch item.Type {
							case aimodelruntime.PartToolCall:
								parts = append(parts, aimodelruntime.ContentPart{Type: aimodelruntime.PartToolCall, ToolCallID: item.ToolCallID, ToolName: item.ToolName, Arguments: item.Arguments})
							case aimodelruntime.PartOutputText:
								final += item.Text
							}
						}
						if len(parts) > 0 {
							messages = append(messages, aimodelruntime.Message{Role: aimodelruntime.RoleAssistant, Content: parts})
						}
						return nil
					}, ExecuteTool: func(_ context.Context, call aimodelruntime.OutputItem) error {
						if call.ToolName != "increment" || call.ToolCallID == "" || completed >= 50 {
							return fmt.Errorf("unexpected or excess tool call")
						}
						completed++
						payload := json.RawMessage(fmt.Sprintf(`{"completed":%d,"target":50}`, completed))
						messages = append(messages, aimodelruntime.Message{Role: aimodelruntime.RoleTool, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartToolResult, ToolCallID: call.ToolCallID, Result: payload}}})
						return nil
					}})
				if err != nil {
					return false, err
				}
				return response.Response.FinishReason == aimodelruntime.FinishToolCall, nil
			})
			if err != nil {
				t.Fatalf("long task stopped after %d tool calls (provider details omitted): %T", completed, err)
			}
			if completed != 50 || !strings.Contains(strings.ToUpper(final), "DONE") {
				t.Fatalf("long task stopped early: tool calls=%d, final answer present=%t", completed, final != "")
			}
		})
	}
}
