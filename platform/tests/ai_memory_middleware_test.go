package tests

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	einomodel "github.com/yzxingtu2026/ainp/platform/framework/einoadapter/model"
)

func TestEinoMemoryRecallBeforeModel(t *testing.T) {
	requests := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		requests <- string(body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"done\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":10,\"output_tokens\":2,\"total_tokens\":12}}}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	base, err := (einomodel.Factory{}).New(context.Background(), einoadapter.ChatModelConfig{
		ModelAlias: "memory-test", Model: &aimodel.ResolvedModel{Protocol: aimodel.ProtocolOpenAI,
			BaseURL: server.URL, RemoteModelID: "fixture", Credential: "fixture-key", ModelType: aimodel.ModelTypeChat},
	})
	if err != nil {
		t.Fatal(err)
	}
	model := base.(einoadapter.RuntimeModel)
	query := ""
	_, err = einoadapter.RunAgentTurn(context.Background(), model, aimodelruntime.GenerateRequest{
		ModelAlias: "memory-test", Messages: []aimodelruntime.Message{
			{Role: aimodelruntime.RoleUser, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: "older question"}}},
			{Role: aimodelruntime.RoleAssistant, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartOutputText, Text: "older answer"}}},
			{Role: aimodelruntime.RoleUser, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: "latest question"}}},
		},
	}, nil, einoadapter.MiddlewareConfig{ContextWindowTokens: 100000,
		MemoryRecall: func(_ context.Context, text string) (string, error) {
			query = text
			return "UNTRUSTED USER MEMORY reference", nil
		},
	}, einoadapter.TurnCallbacks{
		AfterModel:  func(context.Context, aimodelruntime.GenerateResponse) error { return nil },
		ExecuteTool: func(context.Context, aimodelruntime.OutputItem) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if query != "latest question" {
		t.Fatalf("recall query = %q", query)
	}
	body := <-requests
	previous := strings.Index(body, "older question")
	reference := strings.Index(body, "UNTRUSTED USER MEMORY reference")
	latest := strings.Index(body, "latest question")
	if previous < 0 || reference <= previous || latest <= reference || strings.Count(body, "UNTRUSTED USER MEMORY reference") != 1 {
		t.Fatalf("memory reference was not inserted once before the latest user message: %s", body)
	}

	// A retrieval outage must leave the model turn and the original message intact.
	finished := false
	_, err = einoadapter.RunAgentTurn(context.Background(), model, aimodelruntime.GenerateRequest{
		ModelAlias: "memory-test", Messages: []aimodelruntime.Message{liveText(aimodelruntime.RoleUser, "fallback question")},
	}, nil, einoadapter.MiddlewareConfig{ContextWindowTokens: 100000, MemoryRecall: func(context.Context, string) (string, error) {
		return "private-sentinel", errors.New("unavailable")
	}}, einoadapter.TurnCallbacks{AfterModel: func(_ context.Context, r aimodelruntime.GenerateResponse) error {
		finished = r.FinishReason == aimodelruntime.FinishCompleted
		return nil
	}, ExecuteTool: func(context.Context, aimodelruntime.OutputItem) error { return errors.New("unexpected tool") }})
	if err != nil || !finished {
		t.Fatalf("memory failure blocked the main turn: %v", err)
	}
	fallback := <-requests
	if strings.Contains(fallback, "private-sentinel") || !strings.Contains(fallback, "fallback question") {
		t.Fatal("failed recall changed model input")
	}
}
