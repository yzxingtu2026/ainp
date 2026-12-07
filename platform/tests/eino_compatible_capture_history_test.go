package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/model"
)

// The resumed page-capture turn contains a trusted attachment manifest, a
// completed tool call, and a native image. A strict Chat Completions endpoint
// rejects developer instructions and instructions inside the tool history.
func TestEinoCompatibleResumedCaptureRequestShape(t *testing.T) {
	const imageBytes = "fixture-image-bytes"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role      string          `json:"role"`
				Content   json.RawMessage `json:"content"`
				ToolCalls []struct {
					ID string `json:"id"`
				} `json:"tool_calls"`
				ToolCallID string `json:"tool_call_id"`
			} `json:"messages"`
		}
		if r.URL.Path != "/v1/chat/completions" || json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("invalid compatible request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		roles := make([]string, len(body.Messages))
		for i, message := range body.Messages {
			roles[i] = message.Role
		}
		if got := strings.Join(roles, ","); got != "system,system,user,assistant,tool,user" {
			t.Errorf("unsafe compatible message order: %s", got)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if len(body.Messages[3].ToolCalls) != 1 || body.Messages[3].ToolCalls[0].ID != "call-capture" || body.Messages[4].ToolCallID != "call-capture" {
			t.Error("page capture tool history lost its call/result pairing")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var parts []struct {
			Type     string `json:"type"`
			ImageURL struct {
				URL string `json:"url"`
			} `json:"image_url"`
		}
		if err := json.Unmarshal(body.Messages[5].Content, &parts); err != nil || len(parts) != 2 || parts[0].Type != "text" || parts[1].Type != "image_url" || !strings.HasPrefix(parts[1].ImageURL.URL, "data:image/png;base64,") {
			t.Errorf("resumed image was not encoded as a Chat Completions image: %s", body.Messages[5].Content)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"id\":\"capture-1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"我看到了页面\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	resolved := &aimodel.ResolvedModel{Protocol: aimodel.ProtocolOpenAICompatible, BaseURL: server.URL, RemoteModelID: "fixture", Credential: "fixture-key", ModelType: aimodel.ModelTypeChat}
	chat, err := (model.Factory{}).New(context.Background(), einoadapter.ChatModelConfig{Model: resolved, ModelAlias: "tenant-chat"})
	if err != nil {
		t.Fatal(err)
	}
	request := aimodelruntime.GenerateRequest{ModelAlias: "tenant-chat", Instructions: "trusted agent contract", Messages: []aimodelruntime.Message{
		{Role: aimodelruntime.RoleUser, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: "查看当前页面"}}},
		{Role: aimodelruntime.RoleAssistant, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartToolCall, ToolCallID: "call-capture", ToolName: "builtin__page_capture", Arguments: json.RawMessage(`{}`)}}},
		{Role: aimodelruntime.RoleTool, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartToolResult, ToolCallID: "call-capture", Result: json.RawMessage(`{"status":"completed"}`)}}},
		{Role: aimodelruntime.RoleDeveloper, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: "trusted attachment reference manifest"}}},
		{Role: aimodelruntime.RoleUser, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: "Captured page:"}, {Type: aimodelruntime.PartInputImage, ImageAttachmentID: "attachment", AttachmentRevision: "revision", ResolvedImage: &aimodelruntime.ResolvedImage{MIME: "image/png", Data: []byte(imageBytes)}}}},
	}}
	result, err := einoadapter.RunAgentTurn(context.Background(), chat.(einoadapter.RuntimeModel), request, nil,
		einoadapter.MiddlewareConfig{ContextWindowTokens: 100000}, einoadapter.TurnCallbacks{
			AfterModel:  func(context.Context, aimodelruntime.GenerateResponse) error { return nil },
			ExecuteTool: func(context.Context, aimodelruntime.OutputItem) error { return nil },
		})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Response.Output) != 1 || result.Response.Output[0].Text != "我看到了页面" {
		t.Fatalf("resumed page capture did not finish with a vision answer: %+v", result.Response)
	}
}
