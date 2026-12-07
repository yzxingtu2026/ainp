package tests

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/diagnostic"
)

// The provider UI turns these diagnostics into actionable guidance, so the
// category and upstream status must survive the adapter boundary.
func TestDiscoveryUpstreamFailuresCarryActionableDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   int
		body     string
		category diagnostic.Category
	}{
		{"credential_rejected", 401, `{"error":"invalid api key"}`, diagnostic.UpstreamHTTPStatus},
		{"endpoint_not_found", 404, ``, diagnostic.UpstreamHTTPStatus},
		{"upstream_error", 500, ``, diagnostic.UpstreamHTTPStatus},
		{"rate_limited", 429, ``, diagnostic.RateLimited},
		{"invalid_response", 200, `not json`, diagnostic.UpstreamInvalidResponse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			adapter := aimodel.NewHTTPDiscoveryAdapter(aimodel.ProtocolOpenAICompatible)
			adapter.Client = &http.Client{Transport: discoveryTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == "openrouter.ai" {
					return discoveryResponse(200, `{"data":[]}`), nil
				}
				return discoveryResponse(tc.status, tc.body), nil
			})}
			_, err := adapter.Discover(context.Background(), aimodel.DiscoveryRequest{BaseURL: "https://example.com/v1", ProviderCode: "micu"})
			var diagnosed *diagnostic.Error
			if !errors.As(err, &diagnosed) {
				t.Fatalf("discovery failure lost its diagnostic: %v", err)
			}
			if diagnosed.Category != tc.category {
				t.Fatalf("category = %s, want %s", diagnosed.Category, tc.category)
			}
			if diagnosed.Attributes["upstream_status"] != tc.status {
				t.Fatalf("upstream_status = %v, want %d", diagnosed.Attributes["upstream_status"], tc.status)
			}
			if diagnosed.Attributes["upstream_host"] != "example.com" {
				t.Fatalf("upstream host lost: %#v", diagnosed.Attributes)
			}
		})
	}
}
