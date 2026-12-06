package tests

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
)

func TestAgentRunModelOptionsDefaultProjection(t *testing.T) {
	start := ai.AgentRunStartRequest{ConversationID: "conversation", TriggerMessageID: "message"}
	if err := start.Validate(context.Background()); err != nil {
		t.Fatal(err)
	}
	startJSON, err := json.Marshal(start)
	if err != nil {
		t.Fatal(err)
	}
	requestJSON, err := json.Marshal(einoTestRequest())
	if err != nil {
		t.Fatal(err)
	}
	for _, payload := range [][]byte{startJSON, requestJSON} {
		if strings.Contains(string(payload), "reasoning_effort") || strings.Contains(string(payload), "model_alias_override") {
			t.Fatalf("default projection gained model options: %s", payload)
		}
	}
	var request aimodelruntime.GenerateRequest
	if err := json.Unmarshal(requestJSON, &request); err != nil || request.ReasoningEffort != "" {
		t.Fatalf("default effort changed: %#v, %v", request, err)
	}
}

func TestAgentRunModelOptionsRejectInvalidEffort(t *testing.T) {
	request := ai.AgentRunStartRequest{ConversationID: "conversation", TriggerMessageID: "message", ReasoningEffort: "unlimited"}
	if err := request.Validate(context.Background()); err == nil {
		t.Fatal("unknown effort must be rejected")
	}
}
