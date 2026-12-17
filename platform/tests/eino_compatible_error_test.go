package tests

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	einomodel "github.com/yzxingtu2026/ainp/platform/framework/einoadapter/model"
)

func TestEinoCompatibleProviderPreservesSafeHTTPFailureClassification(t *testing.T) {
	const secret = "sk-private-fixture-token"
	for _, tc := range []struct {
		status    int
		category  aimodelruntime.ErrorCategory
		retryable bool
	}{
		{400, aimodelruntime.ErrorInvalidRequest, false},
		{401, aimodelruntime.ErrorAuthenticationFailed, false},
		{403, aimodelruntime.ErrorPermissionDenied, false},
		{429, aimodelruntime.ErrorRateLimited, true},
		{503, aimodelruntime.ErrorProviderUnavailable, true},
	} {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = fmt.Fprintf(w, `{"error":{"message":"Bearer %s","type":"fixture_error","code":"fixture_error"}}`, secret)
			}))
			defer server.Close()

			resolved := &aimodel.ResolvedModel{
				ProviderID: "provider", DeploymentID: "deployment",
				Protocol: aimodel.ProtocolOpenAICompatible, BaseURL: server.URL,
				RemoteModelID: "fixture", Credential: secret, ModelType: aimodel.ModelTypeChat,
			}
			model, err := (einomodel.Factory{}).New(context.Background(), einoadapter.ChatModelConfig{Model: resolved, ModelAlias: "tenant-chat"})
			if err != nil {
				t.Fatal(err)
			}
			_, err = model.Generate(context.Background(), einoTestRequest())
			var runtimeErr *aimodelruntime.RuntimeError
			if !errors.As(err, &runtimeErr) || runtimeErr.Category != tc.category || runtimeErr.Retryable != tc.retryable {
				t.Fatalf("classification: got %#v (%v)", runtimeErr, err)
			}
			if runtimeErr.HTTPStatus != tc.status || runtimeErr.Cause == nil || !strings.Contains(runtimeErr.Cause.Error(), secret) {
				t.Fatal("private upstream cause or status missing")
			}
			if runtimeErr.Message != fmt.Sprintf("model provider returned HTTP %d", tc.status) || runtimeErr.ProviderCode != fmt.Sprintf("http_%d", tc.status) || strings.Contains(err.Error(), secret) {
				t.Fatalf("provider diagnostic was not safely summarized: %q", runtimeErr.Message)
			}
		})
	}
}
