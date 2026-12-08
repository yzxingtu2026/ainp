package tests

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
)

func TestAnthropicImageAgentTurnProjectsJPEG(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var jpegData bytes.Buffer
	if err := jpeg.Encode(&jpegData, img, nil); err != nil {
		t.Fatal(err)
	}
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		var body struct {
			System []struct {
				Text string `json:"text"`
			} `json:"system"`
			Tools    []any `json:"tools"`
			Messages []struct {
				Content []struct {
					Type   string `json:"type"`
					Source struct {
						Type      string `json:"type"`
						MediaType string `json:"media_type"`
						Data      string `json:"data"`
					} `json:"source"`
				} `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		found := false
		for _, msg := range body.Messages {
			for _, part := range msg.Content {
				if part.Type == "image" {
					decoded, err := base64.StdEncoding.DecodeString(part.Source.Data)
					if err != nil || part.Source.Type != "base64" || part.Source.MediaType != "image/jpeg" || !bytes.Equal(decoded, jpegData.Bytes()) {
						t.Errorf("invalid projected JPEG image: source type=%q MIME=%q decode error=%v", part.Source.Type, part.Source.MediaType, err)
					}
					found = true
				}
			}
		}
		if !found {
			t.Error("agent turn omitted image")
		}
		if len(body.Tools) != 1 {
			t.Errorf("agent turn omitted projected tool: count=%d", len(body.Tools))
		}
		if len(body.System) == 0 || body.System[len(body.System)-1].Text != "trusted attachment manifest" {
			t.Errorf("attachment manifest was not projected as a trusted system instruction")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg-1\",\"type\":\"message\",\"role\":\"assistant\",\"content\":[],\"model\":\"fixture\",\"usage\":{\"input_tokens\":2,\"output_tokens\":0}}}\n\n")
		fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
		fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"red square\"}}\n\n")
		fmt.Fprint(w, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
		fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":2}}\n\n")
		fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	defer server.Close()
	m := newEinoTestModel(t, aimodel.ProtocolAnthropic, server.URL).(einoadapter.RuntimeModel)
	req := einoTestRequest()
	req.Messages = append([]aimodelruntime.Message{{Role: aimodelruntime.RoleDeveloper, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: "trusted attachment manifest"}}}}, req.Messages...)
	req.Messages[1].Content = []aimodelruntime.ContentPart{
		{Type: aimodelruntime.PartInputText, Text: "Describe the image."},
		{Type: aimodelruntime.PartInputImage, ImageAttachmentID: "att", AttachmentRevision: "rev", ResolvedImage: &aimodelruntime.ResolvedImage{MIME: "image/jpeg", Size: int64(jpegData.Len()), Data: jpegData.Bytes()}},
	}
	result, err := einoadapter.RunAgentTurn(context.Background(), m, req,
		[]aimodelruntime.ToolDefinition{{Name: "inspect_image", Parameters: json.RawMessage(`{"type":"object","properties":{}}`)}},
		einoadapter.MiddlewareConfig{ContextWindowTokens: 100000},
		einoadapter.TurnCallbacks{AfterModel: func(context.Context, aimodelruntime.GenerateResponse) error { return nil }, ExecuteTool: func(context.Context, aimodelruntime.OutputItem) error { return nil }})
	if err != nil {
		t.Fatalf("image agent turn failed: %v", err)
	}
	if requests != 1 || len(result.Response.Output) != 1 || result.Response.Output[0].Text != "red square" {
		t.Fatalf("unexpected turn result: requests=%d, output=%+v", requests, result.Response.Output)
	}
}

func TestAnthropicImageRejectionKeepsInvalidRequestCategory(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"type":"error","error":{"type":"invalid_request_error","message":"bad image"}}`)
	}))
	defer server.Close()
	m := newEinoTestModel(t, aimodel.ProtocolAnthropic, server.URL).(einoadapter.RuntimeModel)
	req := einoTestRequest()
	req.Messages[0].Content = append(req.Messages[0].Content, aimodelruntime.ContentPart{
		Type: aimodelruntime.PartInputImage, ImageAttachmentID: "att", AttachmentRevision: "rev",
		ResolvedImage: &aimodelruntime.ResolvedImage{MIME: "image/jpeg", Size: 3, Data: []byte{1, 2, 3}},
	})
	_, err := einoadapter.RunAgentTurn(context.Background(), m, req, nil,
		einoadapter.MiddlewareConfig{ContextWindowTokens: 100000},
		einoadapter.TurnCallbacks{AfterModel: func(context.Context, aimodelruntime.GenerateResponse) error { return nil }, ExecuteTool: func(context.Context, aimodelruntime.OutputItem) error { return nil }})
	var runtimeErr *aimodelruntime.RuntimeError
	if !errors.As(err, &runtimeErr) || runtimeErr.Category != aimodelruntime.ErrorInvalidRequest || runtimeErr.ProviderCode != "http_400" {
		t.Fatalf("Anthropic 400 category = %v, want invalid_request/http_400", liveErrorDiagnostic(err))
	}
}

func TestAnthropicLiveImageAgentTurn(t *testing.T) {
	config, ok := liveLLMFromEnv("AINP_TEST_LLM_RESPONSES_", aimodel.ProtocolAnthropic)
	if !ok {
		t.Skip("Anthropic live LLM variables are incomplete")
	}
	img := image.NewRGBA(image.Rect(0, 0, 128, 128))
	for y := 0; y < 128; y++ {
		for x := 0; x < 128; x++ {
			img.Set(x, y, color.RGBA{R: 255, A: 255})
		}
	}
	var jpegData bytes.Buffer
	if err := jpeg.Encode(&jpegData, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	request := aimodelruntime.GenerateRequest{ModelAlias: "live-regression", Instructions: "Answer the user's image question briefly.",
		Messages: []aimodelruntime.Message{{Role: aimodelruntime.RoleDeveloper, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: "trusted attachment manifest"}}}, {Role: aimodelruntime.RoleUser, Content: []aimodelruntime.ContentPart{
			{Type: aimodelruntime.PartInputText, Text: "What color fills this image?"},
			{Type: aimodelruntime.PartInputImage, ImageAttachmentID: "live-image", AttachmentRevision: "fixture-revision",
				ResolvedImage: &aimodelruntime.ResolvedImage{MIME: "image/jpeg", Size: int64(jpegData.Len()), Data: jpegData.Bytes()}},
		}}}}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	result, err := einoadapter.RunAgentTurn(ctx, newObservedLiveModel(t, config), request, nil,
		einoadapter.MiddlewareConfig{ContextWindowTokens: 100000},
		einoadapter.TurnCallbacks{AfterModel: func(context.Context, aimodelruntime.GenerateResponse) error { return nil }, ExecuteTool: func(context.Context, aimodelruntime.OutputItem) error { return nil }})
	if err != nil {
		t.Fatalf("Anthropic image agent turn failed: %s", liveErrorDiagnostic(err))
	}
	if len(result.Response.Output) == 0 || !strings.Contains(strings.ToLower(result.Response.Output[0].Text), "red") {
		t.Fatal("Anthropic image agent turn did not identify the red image")
	}
}
