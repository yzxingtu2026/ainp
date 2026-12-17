package tests

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aiagentruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	einomodel "github.com/yzxingtu2026/ainp/platform/framework/einoadapter/model"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
)

func TestResponsesProviderFailureClassificationAndSafeSummary(t *testing.T) {
	const secret = "sk-private-fixture-token"
	for _, tc := range []struct {
		name, code, message string
		status              int
		category            aimodelruntime.ErrorCategory
		retryable           bool
		wantDetail          string
	}{
		{"sse invalid parameter", "InvalidParameter", "<400> InternalError.Algo.InvalidParameter: Range of max_tokens should be [1, 131072]; key=" + secret, 200, aimodelruntime.ErrorInvalidRequest, false, "max_tokens range [1, 131072]"},
		{"sse authentication", "authentication_error", "Bearer " + secret, 200, aimodelruntime.ErrorAuthenticationFailed, false, ""},
		{"sse server", "server_error", "trace: " + secret, 200, aimodelruntime.ErrorProviderUnavailable, true, ""},
		{"http bad request", "InvalidParameter", "Range of max_tokens should be [1, 131072]", 400, aimodelruntime.ErrorInvalidRequest, false, "max_tokens range [1, 131072]"},
		{"http authentication", "invalid_api_key", "Bearer " + secret, 401, aimodelruntime.ErrorAuthenticationFailed, false, ""},
		{"http rate limit", "rate_limit_exceeded", "Bearer " + secret, 429, aimodelruntime.ErrorRateLimited, true, ""},
		{"http server", "server_error", "Bearer " + secret, 503, aimodelruntime.ErrorProviderUnavailable, true, ""},
		{"sse agent capabilities unsupported", "InvalidParameter", "<400> InternalError.Algo.InvalidParameter: Agent capabilities are not enabled for the current model.", 200, aimodelruntime.ErrorModelProtocolUnsupported, false, ""},
		{"http agent capabilities unsupported", "InvalidParameter", "Agent capabilities are not enabled for the current model.", 400, aimodelruntime.ErrorModelProtocolUnsupported, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				w.Header().Set("X-Request-ID", "req-12345678")
				w.WriteHeader(tc.status)
				if tc.status == 200 {
					fmt.Fprintf(w, "data: {\"type\":\"response.failed\",\"response\":{\"error\":{\"code\":%q,\"message\":%q}}}\n\n", tc.code, tc.message)
				} else {
					fmt.Fprintf(w, "{\"error\":{\"code\":%q,\"message\":%q}}", tc.code, tc.message)
				}
			}))
			defer server.Close()
			recorder := &invocationRecorderFake{}
			resolved := &aimodel.ResolvedModel{ProviderID: "provider", DeploymentID: "deployment", Protocol: aimodel.ProtocolOpenAI, BaseURL: server.URL, RemoteModelID: "fixture", Credential: "fixture-key", ModelType: aimodel.ModelTypeChat}
			model, err := (einomodel.Factory{Recorder: recorder}).New(context.Background(), einoadapter.ChatModelConfig{Model: resolved, ModelAlias: "tenant-chat"})
			if err != nil {
				t.Fatal(err)
			}
			_, err = model.Generate(context.Background(), einoTestRequest())
			var runtimeErr *aimodelruntime.RuntimeError
			if !errors.As(err, &runtimeErr) || runtimeErr.Category != tc.category || runtimeErr.Retryable != tc.retryable || runtimeErr.ProviderCode != tc.code {
				t.Fatalf("classification: got %#v (%v)", runtimeErr, err)
			}
			if !strings.Contains(runtimeErr.Message, tc.code) || !strings.Contains(runtimeErr.Message, tc.wantDetail) || strings.Contains(runtimeErr.Message, secret) || len(runtimeErr.Message) > 200 {
				t.Fatalf("unsafe or incomplete summary: %q", runtimeErr.Message)
			}
			if runtimeErr.ProviderRequestID != "req-12345678" || runtimeErr.HTTPStatus != tc.status {
				t.Fatal("private request metadata missing")
			}
			if runtimeErr.Cause == nil || !strings.Contains(runtimeErr.Cause.Error(), tc.message) {
				t.Fatal("provider cause was not preserved in process")
			}
			if len(recorder.results) != 1 || recorder.results[0].ErrorCategory != tc.category || recorder.results[0].SafeSummary != runtimeErr.Message {
				t.Fatalf("invocation diagnostic missing: %+v", recorder.results)
			}
			if tc.category == aimodelruntime.ErrorInvalidRequest {
				classified := job.ClassifyEmbeddingError("model.invoke", err)
				if !job.IsPermanent(classified) || job.IsRetryable(classified) {
					t.Fatalf("invalid request entered retry path: %v", classified)
				}
				decision := aiagentruntime.DecideTerminal(aiagentruntime.TerminalDecisionInput{Status: aiagentruntime.RunFailed, ErrorCategory: string(tc.category)})
				if decision.Retryable {
					t.Fatal("invalid request marked retryable in agent run")
				}
			}
			if tc.category == aimodelruntime.ErrorModelProtocolUnsupported {
				decision := aiagentruntime.DecideTerminal(aiagentruntime.TerminalDecisionInput{Status: aiagentruntime.RunFailed, ErrorCategory: string(tc.category)})
				if decision.Retryable || decision.UserMessageKey != "ai.run.terminal.model_protocol_unsupported" || decision.SafeSummary != "model_protocol_capability_unavailable" {
					t.Fatalf("model protocol unsupported terminal decision: %+v", decision)
				}
			}
		})
	}
}
