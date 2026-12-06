package tests

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cloudwego/eino/schema"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
)

// The Responses bridge must project multimodal user input as content parts;
// dropping them sends an empty content string that providers reject.
func TestResponsesModelProjectsMultimodalInputAsContentParts(t *testing.T) {
	var payload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &payload)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":1,\"output_tokens\":1,\"total_tokens\":2}}}\n\n"))
	}))
	defer server.Close()
	model := einoadapter.NewResponsesModel(server.URL, "vision-model", "key")
	b64 := base64.StdEncoding.EncodeToString([]byte{1, 2, 3})
	mime := "image/png"
	stream, err := model.Stream(context.Background(), []*schema.Message{{
		Role:    schema.User,
		Content: "",
		UserInputMultiContent: []schema.MessageInputPart{
			{Type: schema.ChatMessagePartTypeText, Text: "describe the capture"},
			{Type: schema.ChatMessagePartTypeImageURL, Image: &schema.MessageInputImage{MessagePartCommon: schema.MessagePartCommon{Base64Data: &b64, MIMEType: mime}}},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	for {
		_, err := stream.Recv()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	stream.Close()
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
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &payload)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":1,\"output_tokens\":1,\"total_tokens\":2}}}\n\n"))
	}))
	defer server.Close()
	model := einoadapter.NewResponsesModel(server.URL, "vision-model", "key")
	stream, err := model.Stream(context.Background(), []*schema.Message{
		{Role: schema.RoleType("developer"), Content: "trusted runtime context"},
		{Role: schema.User, Content: "你好"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for {
		_, err := stream.Recv()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	stream.Close()
	input, ok := payload["input"].([]any)
	if !ok || len(input) != 2 {
		t.Fatalf("expected two input items, got %#v", payload["input"])
	}
	if input[0].(map[string]any)["role"] != "developer" {
		t.Fatalf("developer role must be preserved, got %#v", input[0])
	}
}
