package tests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/fixture"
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

// Provider error bodies can contain request data. Report only types and an
// exported HTTP status, never err.Error().
func liveErrorDiagnostic(err error) string {
	if err == nil {
		return "<nil>"
	}
	root, cause, status := fmt.Sprintf("%T", err), err, 0
	for current := err; current != nil; current = errors.Unwrap(current) {
		cause = current
		if withStatus, ok := current.(interface{ StatusCode() int }); ok {
			status = withStatus.StatusCode()
		}
		value := reflect.ValueOf(current)
		if value.Kind() == reflect.Pointer && !value.IsNil() {
			value = value.Elem()
		}
		if value.Kind() == reflect.Struct {
			for _, name := range []string{"StatusCode", "HTTPStatusCode"} {
				field := value.FieldByName(name)
				if field.IsValid() && field.CanInt() {
					status = int(field.Int())
				}
			}
		}
	}
	if status > 0 {
		return fmt.Sprintf("%s (cause %T, HTTP %d)", root, cause, status)
	}
	return fmt.Sprintf("%s (cause %T)", root, cause)
}

// The callback marker survives Eino wrappers that reduce callback errors to
// errors.errorString. Model failures are observed at the provider boundary.
func liveTaskFailureCategory(callbackCategory string, modelErr error) string {
	if callbackCategory != "" {
		return callbackCategory
	}
	if modelErr != nil {
		return "model_provider"
	}
	return "eino_execution"
}

func newObservedLiveModel(t *testing.T, c liveLLMConfig) *fixture.LiveObserver {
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
	return fixture.NewLiveObserver(runtimeModel)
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
			var previousSummaries int
			for round := 0; round < 3; round++ {
				compressed := &fixture.SummaryState{}
				starts, completions, failures := 0, 0, 0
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
				}, nil, einoadapter.MiddlewareConfig{ContextWindowTokens: 1200, SummaryRetries: 2, FailoverRetries: 1,
					OnSummaryStart: func(_ context.Context, tokens, messages int) error {
						if tokens <= 1020 || messages == 0 {
							t.Fatalf("invalid summary start: %d tokens, %d messages", tokens, messages)
						}
						starts++
						return nil
					},
					OnSummary: func(_ context.Context, event einoadapter.SummaryEvent) error {
						if event.BeforeMessages <= event.AfterMessages || event.AfterTokens <= 0 {
							t.Fatalf("invalid summary completion: %+v", event)
						}
						completions++
						return nil
					},
					OnSummaryFailed: func(context.Context) error { failures++; return nil },
					Extensions:      []einoadapter.MiddlewareExtension{compressed.Extension()}},
					einoadapter.TurnCallbacks{AfterModel: func(_ context.Context, response aimodelruntime.GenerateResponse) error {
						for _, item := range response.Output {
							if item.Type == aimodelruntime.PartOutputText {
								answer += item.Text
							}
						}
						return nil
					}, ExecuteTool: func(context.Context, aimodelruntime.OutputItem) error { return fmt.Errorf("unexpected tool call") }})
				if err != nil || result.Interrupted {
					t.Fatalf("long dialogue turn %d failed: interrupted=%t, %s", round+1, result.Interrupted, liveErrorDiagnostic(err))
				}
				count, summary := m.LatestSummary()
				if count <= previousSummaries {
					t.Fatalf("long dialogue turn %d did not produce a new summary", round+1)
				}
				if starts == 0 || completions == 0 || failures != 0 {
					t.Fatalf("summary lifecycle callbacks: starts=%d completions=%d failures=%d", starts, completions, failures)
				}
				if !strings.Contains(summary, fact) {
					t.Fatalf("summary after turn %d lost the project code", round+1)
				}
				stateMessages := compressed.Messages()
				if len(stateMessages) == 0 {
					t.Fatalf("long dialogue turn %d has no compressed state", round+1)
				}
				previousSummaries = count
				if round == 2 && !strings.Contains(answer, fact) {
					t.Fatal("project code was lost after repeated summaries")
				}
				// The next turn gets only the middleware's rewritten state and
				// this turn's answer, never the original uncompressed messages.
				messages = append(stateMessages, liveText(aimodelruntime.RoleAssistant, answer))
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
			start := liveText(aimodelruntime.RoleUser, "Call increment until it reports completed=50. Then reply DONE. Do not stop early.")
			messages := []aimodelruntime.Message{start}
			tool := aimodelruntime.ToolDefinition{Name: "increment", Description: "Advance the test counter by exactly one and return its completed count", Parameters: json.RawMessage(`{"type":"object","properties":{}}`)}
			completed := 0
			var final string
			var callbackCategory string
			err := einoadapter.RunTurnLoop(ctx, func(ctx context.Context) (bool, error) {
				var assistantCall aimodelruntime.Message
				callsThisTurn := 0
				var toolResults []aimodelruntime.Message
				response, err := einoadapter.RunAgentTurn(ctx, m, aimodelruntime.GenerateRequest{
					ModelAlias: "live-regression", Instructions: "Call increment until its completed count reaches 50. The tool result is authoritative. When completed reaches 50, answer DONE without another call.", Messages: messages,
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
						if len(parts) > 50-completed {
							callbackCategory = "model_output_excess_calls"
							return fmt.Errorf("model requested more calls than remaining")
						}
						for _, part := range parts {
							if part.ToolName != "increment" || part.ToolCallID == "" {
								callbackCategory = "model_output_invalid_call"
								return fmt.Errorf("model returned invalid tool call")
							}
						}
						if len(parts) > 0 {
							assistantCall = aimodelruntime.Message{Role: aimodelruntime.RoleAssistant, Content: parts}
						} else if completed < 50 {
							callbackCategory = "model_output_early_stop"
							return fmt.Errorf("model stopped before target count")
						}
						return nil
					}, ExecuteTool: func(_ context.Context, call aimodelruntime.OutputItem) error {
						callsThisTurn++
						if call.ToolName != "increment" || call.ToolCallID == "" || completed >= 50 {
							callbackCategory = "test_callback_invalid_call"
							return fmt.Errorf("unexpected or excess tool call")
						}
						completed++
						payload := json.RawMessage(fmt.Sprintf(`{"completed":%d,"target":50}`, completed))
						toolResults = append(toolResults, aimodelruntime.Message{Role: aimodelruntime.RoleTool, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartToolResult, ToolCallID: call.ToolCallID, Result: payload}}})
						return nil
					}})
				if err != nil {
					return false, err
				}
				if response.Response.FinishReason == aimodelruntime.FinishToolCall {
					if callsThisTurn != len(assistantCall.Content) {
						callbackCategory = "eino_tool_execution_mismatch"
						return false, fmt.Errorf("tool execution count differs from model output")
					}
					// Keep the initial goal and the latest paired tool exchange.
					// Result counts carry progress without unbounded history.
					messages = append([]aimodelruntime.Message{start, assistantCall}, toolResults...)
				}
				return response.Response.FinishReason == aimodelruntime.FinishToolCall, nil
			})
			if err != nil {
				t.Fatalf("long task stopped after %d tool calls: category=%s, %s", completed, liveTaskFailureCategory(callbackCategory, m.ModelError()), liveErrorDiagnostic(err))
			}
			if completed != 50 || !strings.Contains(strings.ToUpper(final), "DONE") {
				t.Fatalf("long task stopped early: tool calls=%d, final answer present=%t", completed, final != "")
			}
		})
	}
}
