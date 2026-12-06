package tests

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	einomodel "github.com/yzxingtu2026/ainp/platform/framework/einoadapter/model"
)

func responsesProjectionServer(t *testing.T, payload *map[string]any) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, payload)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":1,\"output_tokens\":1,\"total_tokens\":2}}}\n\n"))
	}))
}

func responsesProjectionModel(t *testing.T, baseURL string) einoadapter.ChatModel {
	t.Helper()
	model, err := (einomodel.Factory{}).New(context.Background(), einoadapter.ChatModelConfig{
		Model: &aimodel.ResolvedModel{
			ModelType:     aimodel.ModelTypeChat,
			Protocol:      aimodel.ProtocolOpenAI,
			BaseURL:       baseURL,
			RemoteModelID: "vision-model",
			Credential:    "key",
			DeploymentID:  "deployment",
		},
		ModelAlias: "vision",
	})
	if err != nil {
		t.Fatal(err)
	}
	return model
}

func drainResponsesStream(t *testing.T, stream aimodelruntime.EventStream) {
	t.Helper()
	defer stream.Close()
	for {
		event, err := stream.Recv(context.Background())
		if err == io.EOF {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		if event.Type == aimodelruntime.EventResponseFailed {
			t.Fatalf("stream failed: %v", event.Error)
		}
	}
}

// The Responses bridge must project multimodal user input as content parts;
// dropping them sends an empty content string that providers reject.
func TestResponsesModelProjectsMultimodalInputAsContentParts(t *testing.T) {
	var payload map[string]any
	server := responsesProjectionServer(t, &payload)
	defer server.Close()
	b64 := base64.StdEncoding.EncodeToString([]byte{1, 2, 3})
	stream, err := responsesProjectionModel(t, server.URL).Stream(context.Background(), aimodelruntime.GenerateRequest{
		ModelAlias: "vision",
		Messages: []aimodelruntime.Message{{
			Role: aimodelruntime.RoleUser,
			Content: []aimodelruntime.ContentPart{
				{Type: aimodelruntime.PartInputText, Text: "describe the capture"},
				{Type: aimodelruntime.PartInputImage, ImageAttachmentID: "att", AttachmentRevision: "rev", ResolvedImage: &aimodelruntime.ResolvedImage{MIME: "image/png", Size: 3, Data: []byte{1, 2, 3}}},
			},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	drainResponsesStream(t, stream)
	input, ok := payload["input"].([]any)
	if !ok || len(input) != 1 {
		t.Fatalf("expected one input item, got %#v", payload["input"])
	}
	content, ok := input[0].(map[string]any)["content"].([]any)
	if !ok || len(content) != 2 {
		t.Fatalf("multimodal input must be content parts, got %#v", input[0])
	}
	text, ok := content[0].(map[string]any)
	if !ok || text["type"] != "input_text" || text["text"] != "describe the capture" {
		t.Fatalf("unexpected text part %#v", content[0])
	}
	image, ok := content[1].(map[string]any)
	if !ok || image["type"] != "input_image" || image["image_url"] != "data:image/png;base64,"+b64 {
		t.Fatalf("unexpected image part %#v", content[1])
	}
}

// Runtime instruction sections (page context, trusted context, memory recall)
// use the developer role; the Responses bridge must project them, not reject.
func TestResponsesModelAcceptsDeveloperRoleInstructions(t *testing.T) {
	var payload map[string]any
	server := responsesProjectionServer(t, &payload)
	defer server.Close()
	stream, err := responsesProjectionModel(t, server.URL).Stream(context.Background(), aimodelruntime.GenerateRequest{
		ModelAlias: "vision",
		Messages: []aimodelruntime.Message{
			{Role: aimodelruntime.RoleDeveloper, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: "trusted runtime context"}}},
			{Role: aimodelruntime.RoleUser, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: "你好"}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	drainResponsesStream(t, stream)
	input, ok := payload["input"].([]any)
	if !ok || len(input) != 2 {
		t.Fatalf("expected two input items, got %#v", payload["input"])
	}
	if input[0].(map[string]any)["role"] != "developer" {
		t.Fatalf("developer role must be preserved, got %#v", input[0])
	}
}
