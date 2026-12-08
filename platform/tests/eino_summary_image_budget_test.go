package tests

import (
	"bytes"
	"context"
	"crypto/rand"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	einomodel "github.com/yzxingtu2026/ainp/platform/framework/einoadapter/model"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/conversation"
)

func TestEinoSummaryIgnoresLargeImageBytesAcrossTurns(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"OK\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":1200,\"output_tokens\":81,\"total_tokens\":1281}}}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	base, err := (einomodel.Factory{}).New(context.Background(), einoadapter.ChatModelConfig{
		ModelAlias: "image-budget", Model: &aimodel.ResolvedModel{Protocol: aimodel.ProtocolOpenAI,
			BaseURL: server.URL, RemoteModelID: "fixture", Credential: "fixture-key", ModelType: aimodel.ModelTypeChat},
	})
	if err != nil {
		t.Fatal(err)
	}
	model := base.(einoadapter.RuntimeModel)
	img := image.NewNRGBA(image.Rect(0, 0, 1400, 1400))
	if _, err := rand.Read(img.Pix); err != nil {
		t.Fatal(err)
	}
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, img); err != nil {
		t.Fatal(err)
	}
	if pngData.Len() < 5<<20 {
		t.Fatalf("fixture too small: %d bytes", pngData.Len())
	}
	imagePart := aimodelruntime.ContentPart{Type: aimodelruntime.PartInputImage, ImageAttachmentID: "image-1",
		AttachmentRevision: "rev-1", ResolvedImage: &aimodelruntime.ResolvedImage{MIME: "image/png", Size: int64(pngData.Len()), Data: pngData.Bytes()}}
	imageMessage := aimodelruntime.Message{Role: aimodelruntime.RoleUser, Content: []aimodelruntime.ContentPart{
		{Type: aimodelruntime.PartInputText, Text: "Describe the scene."}, imagePart,
	}}
	request := aimodelruntime.GenerateRequest{ModelAlias: "image-budget", Messages: []aimodelruntime.Message{imageMessage}}
	for turn := 0; turn < 2; turn++ {
		starts := 0
		_, err := einoadapter.RunAgentTurn(context.Background(), model, request, nil,
			einoadapter.MiddlewareConfig{ContextWindowTokens: 1_000_000, UsageBaselineTokens: 1281,
				OnSummaryStart: func(context.Context, int, int) error { starts++; return nil }},
			einoadapter.TurnCallbacks{AfterModel: func(context.Context, aimodelruntime.GenerateResponse) error { return nil },
				ExecuteTool: func(context.Context, aimodelruntime.OutputItem) error { return nil }})
		if err != nil || starts != 0 {
			t.Fatalf("turn %d: error=%v, summary starts=%d", turn+1, err, starts)
		}
		request.Messages = append(request.Messages, liveText(aimodelruntime.RoleAssistant, "OK"),
			aimodelruntime.Message{Role: aimodelruntime.RoleUser, Content: []aimodelruntime.ContentPart{
				{Type: aimodelruntime.PartInputText, Text: "Compare with this reference."}, imagePart,
			}})
	}
}

func TestEinoSummaryStillTriggersForLongText(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"summary\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	base, err := (einomodel.Factory{}).New(context.Background(), einoadapter.ChatModelConfig{
		ModelAlias: "text-budget", Model: &aimodel.ResolvedModel{Protocol: aimodel.ProtocolOpenAI,
			BaseURL: server.URL, RemoteModelID: "fixture", Credential: "fixture-key", ModelType: aimodel.ModelTypeChat},
	})
	if err != nil {
		t.Fatal(err)
	}
	starts := 0
	_, _ = einoadapter.RunAgentTurn(context.Background(), base.(einoadapter.RuntimeModel), aimodelruntime.GenerateRequest{
		ModelAlias: "text-budget", Messages: []aimodelruntime.Message{liveText(aimodelruntime.RoleUser, strings.Repeat("x", 35_000))},
	}, nil, einoadapter.MiddlewareConfig{ContextWindowTokens: 10_000,
		OnSummaryStart: func(_ context.Context, tokens, _ int) error {
			starts++
			if tokens < 8500 {
				t.Errorf("summary started below 0.85 threshold: %d", tokens)
			}
			return nil
		}}, einoadapter.TurnCallbacks{AfterModel: func(context.Context, aimodelruntime.GenerateResponse) error { return nil },
		ExecuteTool: func(context.Context, aimodelruntime.OutputItem) error { return nil }})
	if starts == 0 {
		t.Fatal("long text did not trigger summarization")
	}
}

func TestImageRequestBudgetUsesEinoMediaAllowance(t *testing.T) {
	service := conversation.NewContextCompactionService(nil, nil, nil)
	request := aimodelruntime.GenerateRequest{Messages: []aimodelruntime.Message{{Role: aimodelruntime.RoleUser,
		Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputImage, ImageAttachmentID: "image-1", AttachmentRevision: "rev-1"}}}}}
	tokens, err := service.EstimateRequestTokens(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	request.Messages[0].Content[0].ImageAttachmentID = ""
	withoutImage, err := service.EstimateRequestTokens(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if tokens-withoutImage < aimodelruntime.MultimodalTokenEstimate {
		t.Fatalf("image allowance = %d, want at least %d", tokens-withoutImage, aimodelruntime.MultimodalTokenEstimate)
	}
}

func TestEinoSummaryCountsGeneratedVideoAsText(t *testing.T) {
	video := testVideoPart()
	text, err := video.ProjectOutputVideo()
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, err := io.ReadAll(r.Body)
		if err != nil || !bytes.Contains(payload, []byte(video.VideoAttachmentID)) || bytes.Contains(payload, []byte("base64")) || bytes.Contains(payload, []byte("video_url")) {
			t.Error("provider received unexpected video content")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"OK\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	base, err := (einomodel.Factory{}).New(context.Background(), einoadapter.ChatModelConfig{ModelAlias: "video-summary", Model: &aimodel.ResolvedModel{Protocol: aimodel.ProtocolOpenAI, BaseURL: server.URL, RemoteModelID: "fixture", Credential: "fixture-key", ModelType: aimodel.ModelTypeChat}})
	if err != nil {
		t.Fatal(err)
	}
	req := aimodelruntime.GenerateRequest{ModelAlias: "video-summary", Messages: []aimodelruntime.Message{
		{Role: aimodelruntime.RoleAssistant, Content: []aimodelruntime.ContentPart{text}},
		liveText(aimodelruntime.RoleUser, "视频好了吗？"),
	}}
	_, err = einoadapter.RunAgentTurn(context.Background(), base.(einoadapter.RuntimeModel), req, nil, einoadapter.MiddlewareConfig{ContextWindowTokens: 1000, OnSummaryStart: func(context.Context, int, int) error { t.Error("video consumed native media allowance"); return nil }}, einoadapter.TurnCallbacks{AfterModel: func(context.Context, aimodelruntime.GenerateResponse) error { return nil }, ExecuteTool: func(context.Context, aimodelruntime.OutputItem) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
}
