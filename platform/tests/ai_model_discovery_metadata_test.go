package tests

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
)

type discoveryTransport func(*http.Request) (*http.Response, error)

func (f discoveryTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func discoveryResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}
func hasDiscoveryFeature(features []aimodel.Feature, want aimodel.Feature) bool {
	for _, v := range features {
		if v == want {
			return true
		}
	}
	return false
}
func hasDiscoveryModality(modalities []aimodel.Modality, want aimodel.Modality) bool {
	for _, v := range modalities {
		if v == want {
			return true
		}
	}
	return false
}

func TestDiscoveryUsesOpenRouterAndProviderAwareLiteLLMFallback(t *testing.T) {
	adapter := aimodel.NewHTTPDiscoveryAdapter(aimodel.ProtocolOpenAICompatible)
	adapter.Client = &http.Client{Transport: discoveryTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "example.com" {
			return discoveryResponse(200, `{"data":[{"id":"glm-5"},{"id":"qwen4-max"},{"id":"not-listed"}]}`), nil
		}
		if r.URL.Host == "openrouter.ai" {
			return discoveryResponse(200, `{"data":[{"id":"z-ai/glm-5","context_length":204800,"top_provider":{"max_completion_tokens":131072},"architecture":{"input_modalities":["text"],"output_modalities":["text"]},"supported_parameters":["tools","structured_outputs","reasoning"]},{"id":"qwen/qwen4-max","context_length":1000000,"top_provider":{"max_completion_tokens":65536},"architecture":{"input_modalities":["text","image"],"output_modalities":["text"]},"supported_parameters":["tools"]}]}`), nil
		}
		t.Errorf("unexpected request %s", r.URL)
		return nil, nil
	})}
	page, err := adapter.Discover(context.Background(), aimodel.DiscoveryRequest{BaseURL: "https://example.com", ProviderCode: "zhipu"})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 3 {
		t.Fatalf("got %d models", len(page.Items))
	}
	glm, qwen, missing := page.Items[0], page.Items[1], page.Items[2]
	if glm.MetadataSource != aimodel.MetadataOpenRouter || glm.SuggestedLimits.ContextWindow != 204800 || glm.SuggestedLimits.MaxOutputTokens != 131072 || !hasDiscoveryFeature(glm.SuggestedCapabilities.Features, aimodel.FeatureToolCalling) || !hasDiscoveryFeature(glm.SuggestedCapabilities.Features, aimodel.FeatureStructuredOutput) || !hasDiscoveryFeature(glm.SuggestedCapabilities.Features, aimodel.FeatureReasoning) {
		t.Fatalf("OpenRouter mapping: %+v", glm)
	}
	if qwen.MetadataSource != aimodel.MetadataOpenRouter || !hasDiscoveryFeature(qwen.SuggestedCapabilities.Features, aimodel.FeatureVision) || !hasDiscoveryModality(qwen.SuggestedCapabilities.InputModalities, aimodel.ModalityImage) {
		t.Fatalf("OpenRouter vision mapping: %+v", qwen)
	}
	if missing.MetadataSource != "" || missing.MetadataConfirmed || missing.SuggestedLimits.ContextWindow != 0 || missing.SuggestedLimits.MaxOutputTokens != 0 {
		t.Fatalf("uncatalogued model should require manual entry: %+v", missing)
	}
}

func TestDiscoveryLiteLLMOfflineFallbackAndAmbiguity(t *testing.T) {
	adapter := aimodel.NewHTTPDiscoveryAdapter(aimodel.ProtocolOpenAICompatible)
	adapter.Client = &http.Client{Transport: discoveryTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "example.com" {
			return discoveryResponse(200, `{"data":[{"id":"qwen4-max"},{"id":"glm-5.2"},{"id":"not-listed"}]}`), nil
		}
		return nil, context.DeadlineExceeded
	})}
	page, err := adapter.Discover(context.Background(), aimodel.DiscoveryRequest{BaseURL: "https://example.com", ProviderCode: "dashscope"})
	if err != nil {
		t.Fatal(err)
	}
	if page.Items[0].MetadataSource != aimodel.MetadataLiteLLM || page.Items[0].SuggestedLimits.ContextWindow != 991808 || page.Items[0].SuggestedLimits.MaxOutputTokens != 131072 {
		t.Fatalf("LiteLLM provider match: %+v", page.Items[0])
	}
	if page.Items[1].MetadataSource != aimodel.MetadataLiteLLM || page.Items[1].SuggestedLimits.ContextWindow != 1048576 {
		t.Fatalf("provider prefix match: %+v", page.Items[1])
	}
	if page.Items[2].MetadataSource != "" {
		t.Fatalf("unexpected fallback for absent model: %+v", page.Items[2])
	}
}

func TestDiscoveryRejectsUnsafeEndpoint(t *testing.T) {
	adapter := aimodel.NewHTTPDiscoveryAdapter(aimodel.ProtocolOpenAI)
	if _, err := adapter.Discover(context.Background(), aimodel.DiscoveryRequest{BaseURL: "https://127.0.0.1"}); err == nil {
		t.Fatal("loopback endpoint accepted")
	}
}
