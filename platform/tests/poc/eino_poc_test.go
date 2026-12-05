package poc_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	"github.com/yzxingtu2026/ainp/platform/modules/demo/showcase"
)

type pocCheckpoints struct {
	mu   sync.Mutex
	data map[string][]byte
}

func (s *pocCheckpoints) Get(_ context.Context, id string) ([]byte, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.data[id]
	return append([]byte(nil), v...), ok, nil
}
func (s *pocCheckpoints) Set(_ context.Context, id string, v []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data[id] = append([]byte(nil), v...)
	return nil
}

func pocAction(t *testing.T) *einoadapter.PoCActionTool {
	t.Helper()
	a := app.New(nil, nil, nil, nil)
	if err := showcase.Register(a); err != nil {
		t.Fatal(err)
	}
	return &einoadapter.PoCActionTool{Registry: a.Actions, ID: "demo.hello", Name: "demo_hello", Description: "Read a greeting for a name"}
}
func pocActor() context.Context {
	return auth.WithContext(context.Background(), &auth.Context{TenantID: "poc", PrincipalID: "poc-user", Authenticated: true, Permissions: []string{"demo.hello"}})
}

func TestEinoPoCRealShowcaseAction(t *testing.T) {
	if err := i18n.LoadDir("../../i18n"); err != nil {
		t.Fatal(err)
	}
	tool := pocAction(t)
	result, err := tool.InvokableRun(pocActor(), `{"name":"PoC"}`)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Message  string `json:"message"`
		TenantID string `json:"tenant_id"`
		UserID   string `json:"user_id"`
	}
	if err := json.Unmarshal([]byte(result), &got); err != nil {
		t.Fatal(err)
	}
	if got.Message != "你好 PoC" || got.TenantID != "poc" || got.UserID != "poc-user" {
		t.Fatalf("unexpected showcase Action result: %+v", got)
	}
	unauthenticated := auth.WithContext(context.Background(), &auth.Context{TenantID: "poc", PrincipalID: "poc-user"})
	if _, err := tool.InvokableRun(unauthenticated, `{"name":"PoC"}`); err == nil {
		t.Fatal("showcase Action accepted an unauthenticated actor")
	}
}

func TestEinoPoCStreamingToolLoopAndSecondTurn(t *testing.T) {
	ctx := pocActor()
	tool := pocAction(t)
	store := &pocCheckpoints{data: map[string][]byte{}}
	first, err := einoadapter.RunPoC(ctx, einoadapter.NewScriptedPoCModel(), tool, store, "poc-first", []einoadapter.PoCMessage{{Role: "user", Content: "greet PoC"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if first.ToolEvents < 1 || first.AssistantEvents < 2 || first.Chunks < 2 {
		t.Fatalf("incomplete tool loop: %+v", first)
	}
	second, err := einoadapter.RunPoC(ctx, einoadapter.NewScriptedPoCModel(), tool, store, "poc-second", []einoadapter.PoCMessage{{Role: "user", Content: "greet PoC"}, {Role: "assistant", Content: "tool result received"}, {Role: "user", Content: "second turn"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if second.AssistantEvents < 1 || second.ToolEvents != 0 {
		t.Fatalf("second turn failed: %+v", second)
	}
}

func TestEinoPoCRealProviders(t *testing.T) {
	for _, tc := range []struct{ name, prefix, protocol string }{
		{"openai_compatible", "AINP_TEST_LLM_", "openai_compatible"},
		{"anthropic", "AINP_TEST_LLM_RESPONSES_", "anthropic"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := os.Getenv(tc.prefix + "BASE_URL")
			model := os.Getenv(tc.prefix + "MODEL")
			key := os.Getenv(tc.prefix + "API_KEY")
			if base == "" || model == "" || key == "" {
				t.Skip("test provider variables are incomplete")
			}
			ctx := pocActor()
			m, err := einoadapter.NewPoCModel(ctx, einoadapter.PoCModelConfig{Protocol: tc.protocol, BaseURL: base, Model: model, APIKey: key})
			if err != nil {
				t.Fatal(err)
			}
			trace, err := einoadapter.RunPoC(ctx, m, pocAction(t), nil, "", []einoadapter.PoCMessage{{Role: "user", Content: "Call demo_hello for name PoC, then report its message."}}, false)
			if err != nil {
				t.Fatal(err)
			}
			if trace.AssistantEvents == 0 || trace.Chunks == 0 || trace.ToolEvents == 0 {
				t.Fatalf("provider did not complete streaming tool loop: %+v", trace)
			}
		})
	}
}

func TestEinoPoCProviderConfigRejectsUnknownProtocol(t *testing.T) {
	_, err := einoadapter.NewPoCModel(context.Background(), einoadapter.PoCModelConfig{Protocol: "responses", BaseURL: "https://example.test", Model: "m", APIKey: "x"})
	if err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("unexpected config result: %v", err)
	}
}

func TestEinoPoCAnthropicSendsPositiveMaxTokens(t *testing.T) {
	var maxTokens int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			MaxTokens int `json:"max_tokens"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode Anthropic request: %v", err)
		}
		maxTokens = request.MaxTokens
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()
	m, err := einoadapter.NewPoCModel(context.Background(), einoadapter.PoCModelConfig{Protocol: "anthropic", BaseURL: server.URL, Model: "fake", APIKey: "fake-key"})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = einoadapter.RunPoC(context.Background(), m, nil, nil, "", []einoadapter.PoCMessage{{Role: "user", Content: "hello"}}, false)
	if maxTokens != 1024 {
		t.Fatalf("Anthropic request max_tokens = %d, want 1024", maxTokens)
	}
}

func TestEinoPoCResponsesStreamingToolLoop(t *testing.T) {
	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Path != "/v1/responses" || r.Header.Get("Authorization") != "Bearer fake-key" {
			t.Errorf("wrong Responses request path or authorization")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var request struct {
			Input  []map[string]any `json:"input"`
			Stream bool             `json:"stream"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || !request.Stream {
			t.Errorf("invalid streaming request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		seenResult := false
		for _, item := range request.Input {
			if item["type"] == "function_call_output" {
				seenResult = true
			}
		}
		if seenResult {
			_, _ = w.Write([]byte("data: {\"type\":\"response.output_text.delta\",\"delta\":\"hello\"}\n\n"))
			_, _ = w.Write([]byte("data: {\"type\":\"response.completed\"}\n\n"))
		} else {
			_, _ = w.Write([]byte("data: {\"type\":\"response.output_item.done\",\"item\":{\"type\":\"function_call\",\"call_id\":\"call-1\",\"name\":\"demo_hello\",\"arguments\":\"{\\\"name\\\":\\\"PoC\\\"}\"}}\n\n"))
			_, _ = w.Write([]byte("data: {\"type\":\"response.completed\"}\n\n"))
		}
	}))
	defer server.Close()
	model := einoadapter.NewResponsesPoCModel(server.URL, "fake", "fake-key")
	trace, err := einoadapter.RunPoC(pocActor(), model, pocAction(t), nil, "", []einoadapter.PoCMessage{{Role: "user", Content: "Call demo_hello"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if requests != 2 || trace.ToolEvents < 1 || trace.Chunks < 2 {
		t.Fatalf("Responses tool loop incomplete: requests=%d trace=%+v", requests, trace)
	}
}

func TestEinoPoCMiddlewareAndCheckpoint(t *testing.T) {
	result, err := einoadapter.ProbePoCMiddleware(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !result.SummaryRetried || !result.FallbackUsed || !result.UserPreserved || !result.ToolTruncated {
		t.Fatalf("middleware probe incomplete: %+v", result)
	}
	resumed, err := einoadapter.ProbePoCInterruptResume(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !resumed {
		t.Fatal("checkpoint resume did not return an answer")
	}
}
