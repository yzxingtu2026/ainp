package tests

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
)

type runtimeSliceStream struct {
	events []aimodelruntime.StreamEvent
	index  int
}

func (s *runtimeSliceStream) Recv(context.Context) (aimodelruntime.StreamEvent, error) {
	if s.index >= len(s.events) {
		return aimodelruntime.StreamEvent{}, io.EOF
	}
	event := s.events[s.index]
	s.index++
	return event, nil
}
func (s *runtimeSliceStream) Close() error { return nil }

func TestEmbeddingDeploymentCapabilityContract(t *testing.T) {
	valid := aimodel.Capabilities{InputModalities: []aimodel.Modality{aimodel.ModalityText}, Features: []aimodel.Feature{aimodel.FeatureEmbeddings}}
	if err := aimodel.ValidateEmbeddingDeployment(aimodel.ModelTypeEmbedding, valid, aimodel.Limits{Dimensions: 1536, MaxDimensions: 3072}, true); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name         string
		modelType    aimodel.ModelType
		capabilities aimodel.Capabilities
		adapter      bool
	}{
		{name: "wrong type", modelType: aimodel.ModelTypeChat, capabilities: valid, adapter: true},
		{name: "missing feature", modelType: aimodel.ModelTypeEmbedding, capabilities: aimodel.Capabilities{InputModalities: []aimodel.Modality{aimodel.ModalityText}}, adapter: true},
		{name: "missing text", modelType: aimodel.ModelTypeEmbedding, capabilities: aimodel.Capabilities{Features: []aimodel.Feature{aimodel.FeatureEmbeddings}}, adapter: true},
		{name: "missing adapter", modelType: aimodel.ModelTypeEmbedding, capabilities: valid, adapter: false},
	}
	for _, test := range tests {
		if err := aimodel.ValidateEmbeddingDeployment(test.modelType, test.capabilities, aimodel.Limits{}, test.adapter); err == nil {
			t.Fatalf("%s must fail", test.name)
		}
	}
}

func TestGenerateRequestValidation(t *testing.T) {
	r := aimodelruntime.GenerateRequest{ModelAlias: "chat", Messages: []aimodelruntime.Message{{Role: aimodelruntime.RoleUser, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: "hello"}}}}}
	r.Normalize()
	if err := r.Validate(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.Messages[0].Content[0].Text = ""
	if err := r.Validate(context.Background()); err == nil {
		t.Fatal("empty input text must fail")
	}
}

func TestStructuredResponseValidationFailsClosed(t *testing.T) {
	for _, response := range []*aimodelruntime.GenerateResponse{
		{FinishReason: aimodelruntime.FinishLength, Output: []aimodelruntime.OutputItem{{Type: aimodelruntime.PartOutputText, Text: `{}`}}},
		{FinishReason: aimodelruntime.FinishCompleted, Output: []aimodelruntime.OutputItem{{Type: aimodelruntime.PartOutputText, Text: `not-json`}}},
		{FinishReason: aimodelruntime.FinishCompleted, Output: []aimodelruntime.OutputItem{{Type: aimodelruntime.PartToolCall}}},
	} {
		if err := aimodelruntime.ValidateStructuredResponse(response, &aimodelruntime.StructuredOutput{Name: "result", Schema: json.RawMessage(`{"type":"object"}`), Strict: true}); err == nil {
			t.Fatalf("invalid structured response passed: %#v", response)
		}
	}
	if err := aimodelruntime.ValidateStructuredResponse(&aimodelruntime.GenerateResponse{FinishReason: aimodelruntime.FinishCompleted, Output: []aimodelruntime.OutputItem{{Type: aimodelruntime.PartOutputText, Text: `{}`}}}, &aimodelruntime.StructuredOutput{Name: "result", Schema: json.RawMessage(`{"type":"object","required":["items"],"properties":{"items":{"type":"array"}},"additionalProperties":false}`), Strict: true}); err == nil {
		t.Fatal("schema mismatch must fail closed")
	}
}

func TestValidatedStreamRejectsEventAfterTerminal(t *testing.T) {
	source := &runtimeSliceStream{events: []aimodelruntime.StreamEvent{{Type: aimodelruntime.EventResponseStarted, Sequence: 1}, {Type: aimodelruntime.EventResponseCompleted, Sequence: 2}, {Type: aimodelruntime.EventUsageUpdated, Sequence: 3}}}
	stream := aimodelruntime.ValidateStream(source)
	if _, err := stream.Recv(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Recv(context.Background()); err == nil || !strings.Contains(err.Error(), "event after terminal") {
		t.Fatalf("expected post-terminal protocol error, got %v", err)
	}
}

func TestInvocationJSONContainsNoContentOrCredential(t *testing.T) {
	encoded, err := json.Marshal(ai.ModelInvocation{ID: "inv", ModelAlias: "chat", Status: "completed", InputAttachmentCount: 2, InputAttachmentBytes: 4096})
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"prompt", "output", "credential", "arguments", "secret", "document body", "attachment-secret", "revision-secret"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("sensitive field leaked: %s", encoded)
		}
	}
	if !strings.Contains(string(encoded), `"input_attachment_count":2`) || !strings.Contains(string(encoded), `"input_attachment_bytes":4096`) {
		t.Fatalf("controlled attachment statistics missing: %s", encoded)
	}
}
