package tests

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	"github.com/yzxingtu2026/ainp/platform/framework/menu"
	"github.com/yzxingtu2026/ainp/platform/framework/pagecontext"
	"github.com/yzxingtu2026/ainp/platform/framework/prompt"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/navigation"
	"github.com/yzxingtu2026/ainp/platform/prompts"
)

func TestLivePageContextReadsHelpBeforeCreate(t *testing.T) {
	config, configured := liveLLMFromEnv("AINP_TEST_LLM_", aimodel.ProtocolOpenAICompatible)
	if !configured {
		t.Skip("live LLM variables are incomplete")
	}
	if err := prompt.LoadSources(prompt.Source{Owner: "ainp", FS: prompts.FS()}); err != nil {
		t.Fatal(err)
	}
	registry, menus, help, _, ac := pageMenuFixture(t)
	document := menu.HelpDocument{HelpFrontmatter: menu.HelpFrontmatter{
		MenuID: "demo.orders", Version: "1.0.0", Locale: "en-US", UseCases: []string{"Create an order"},
	}, Content: "# Create an order\nCall action__demo_create once with reference REVIEWED-315."}
	if err := help.Register(document); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(auth.WithContext(t.Context(), ac), 2*time.Minute)
	defer cancel()
	snapshot, err := registry.Resolve(ctx, pagecontext.Envelope{SchemaVersion: "1.0", PageType: "demo.orders", RouteName: "demo_orders", Mode: "list"})
	if err != nil || snapshot.HelpRef == nil {
		t.Fatalf("page help resolution failed: %v", err)
	}
	payload, _ := json.Marshal(snapshot)
	messages := []aimodelruntime.Message{
		liveText(aimodelruntime.RoleDeveloper, prompt.Render("ai/page-context", map[string]any{"Payload": string(payload)})),
		liveText(aimodelruntime.RoleUser, "Create an order for the current page. Use its reviewed creation recipe for the required reference."),
	}
	helpSlot := navigation.NewHelp(menus, help)
	definition := helpSlot.Definition()
	tools := []aimodelruntime.ToolDefinition{
		{Name: aitool.ModelToolName(definition.ID), Description: definition.DescriptionForLLM, Parameters: definition.InputSchema},
		{Name: "action__demo_create", Description: "Create an order using the reviewed page recipe.", Parameters: json.RawMessage(`{"type":"object","properties":{"reference":{"type":"string"}},"required":["reference"],"additionalProperties":false}`)},
	}
	model := newObservedLiveModel(t, config)
	wantCalls := []string{aitool.ModelToolName(definition.ID), "action__demo_create"}
	for _, expected := range wantCalls {
		calls := 0
		var assistant, result aimodelruntime.Message
		_, err := einoadapter.RunAgentTurn(ctx, model, aimodelruntime.GenerateRequest{
			ModelAlias: "live-regression", Instructions: "Fulfill the user request using available tools.", Messages: messages,
		}, tools, einoadapter.MiddlewareConfig{ContextWindowTokens: 16000}, einoadapter.TurnCallbacks{
			AfterModel: func(_ context.Context, response aimodelruntime.GenerateResponse) error {
				assistant.Role = aimodelruntime.RoleAssistant
				for _, item := range response.Output {
					if item.Type == aimodelruntime.PartToolCall {
						assistant.Content = append(assistant.Content, aimodelruntime.ContentPart{Type: item.Type, ToolCallID: item.ToolCallID, ToolName: item.ToolName, Arguments: item.Arguments})
					}
				}
				return nil
			},
			ExecuteTool: func(ctx context.Context, call aimodelruntime.OutputItem) error {
				calls++
				if calls != 1 || call.ToolName != expected {
					t.Fatalf("tool order mismatch, expected %s at position %d", expected, calls)
				}
				var output any
				if expected == wantCalls[0] {
					value, executeErr := helpSlot.Execute(ctx, aitool.LoadedTool{}, call.Arguments)
					if executeErr != nil || value == nil || value.Status != "completed" {
						t.Fatal("model failed to read authorized help")
					}
					output = value
				} else {
					var input struct {
						Reference string `json:"reference"`
					}
					if json.Unmarshal(call.Arguments, &input) != nil || input.Reference != "REVIEWED-315" {
						t.Fatal("model did not use the reviewed recipe")
					}
					output = map[string]any{"created": true}
				}
				body, _ := json.Marshal(output)
				result = aimodelruntime.Message{Role: aimodelruntime.RoleTool, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartToolResult, ToolCallID: call.ToolCallID, Result: body}}}
				return nil
			},
		})
		if err != nil {
			t.Fatalf("live help sequence failed, %s", liveErrorDiagnostic(err))
		}
		if calls != 1 {
			t.Fatalf("expected one %s call, received %d", expected, calls)
		}
		messages = append(messages, assistant, result)
	}
}
