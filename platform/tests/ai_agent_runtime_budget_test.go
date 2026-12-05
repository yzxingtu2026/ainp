package tests

import (
	"encoding/json"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
)

func TestAgentRunStartDoesNotAcceptClientBudget(t *testing.T) {
	var request ai.AgentRunStartRequest
	if err := json.Unmarshal([]byte(`{"conversation_id":"c1","trigger_message_id":"m1","budget":{"max_steps":100}}`), &request); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["budget"]; ok {
		t.Fatalf("client budget remains in start request: %s", encoded)
	}
}

func TestModelContextBudgetUsesDeploymentWindow(t *testing.T) {
	budget, err := ai.ResolveModelContextBudget(aimodel.Limits{ContextWindow: 32000, MaxOutputTokens: 4000})
	if err != nil {
		t.Fatal(err)
	}
	if budget.ReservedOutputTokens != 4000 || budget.SafetyMarginTokens != 3200 || budget.AvailableTokens != 24800 {
		t.Fatalf("unexpected context budget: %+v", budget)
	}
	if _, err = ai.ResolveModelContextBudget(aimodel.Limits{ContextWindow: 10000}); err == nil {
		t.Fatal("missing deployment max_output_tokens was accepted")
	}
}
