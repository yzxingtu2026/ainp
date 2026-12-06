package tests

import (
	"context"
	"encoding/json"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"io"
	"net/http"
	"strings"
	"testing"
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

func TestDiscoveryMetadataMapping(t *testing.T) {
	cases := []struct {
		id, codes string
		want      aimodel.ModelType
	}{
		{"qwen3.7-plus", `["TG","Reasoning","VU"]`, aimodel.ModelTypeChat},
		{"qwen3.7-text-embedding", `["TR"]`, aimodel.ModelTypeEmbedding},
		{"qwen3.7-text-rerank", `["TR"]`, aimodel.ModelTypeRerank},
		{"wan2.6-t2i", `["IG"]`, aimodel.ModelTypeImage},
		{"cosyvoice-v3.5", `["TTS"]`, aimodel.ModelTypeSpeech},
		{"paraformer-v2", `["ASR"]`, aimodel.ModelTypeTranscription},
		{"realtime-asr", `["Realtime-ASR"]`, aimodel.ModelTypeTranscription},
		{"multimodal-embed", `["ME"]`, aimodel.ModelTypeEmbedding},
		{"future-video", `["VG"]`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			v := aimodel.ParseDiscoveryMetadata(tc.id, aimodel.ProtocolOpenAICompatible, json.RawMessage(`{"capabilities":`+tc.codes+`}`))
			if v.SuggestedType != tc.want {
				t.Fatalf("type=%q, want %q", v.SuggestedType, tc.want)
			}
		})
	}
	anth := aimodel.ParseDiscoveryMetadata("claude-sonnet", aimodel.ProtocolAnthropic, json.RawMessage(`{"max_input_tokens":200000,"max_tokens":8192,"capabilities":{"tool_use":true,"structured_outputs":{"enabled":true}}}`))
	if !anth.MetadataConfirmed || anth.MetadataSource != aimodel.MetadataProviderAPI || anth.SuggestedLimits.ContextWindow != 200000 || anth.SuggestedLimits.MaxOutputTokens != 8192 || !hasDiscoveryFeature(anth.SuggestedCapabilities.Features, aimodel.FeatureToolCalling) || !hasDiscoveryFeature(anth.SuggestedCapabilities.Features, aimodel.FeatureStructuredOutput) {
		t.Fatalf("anthropic: %+v", anth)
	}
	rich := aimodel.ParseDiscoveryMetadata("router-chat", aimodel.ProtocolOpenAICompatible, json.RawMessage(`{"context_length":32768,"architecture":{"input_modalities":["text","image"],"output_modalities":["text"]},"supported_parameters":["tools","response_format"]}`))
	if !rich.MetadataConfirmed || rich.SuggestedLimits.ContextWindow != 32768 || !hasDiscoveryFeature(rich.SuggestedCapabilities.Features, aimodel.FeatureVision) {
		t.Fatalf("rich: %+v", rich)
	}
	for _, tc := range []struct {
		id, want string
		max      int64
	}{{"qwen3.7-plus", aimodel.MetadataBuiltinCatalog, 131072}, {"other-chat", aimodel.MetadataDefault, 512}} {
		v := aimodel.ParseDiscoveryMetadata(tc.id, aimodel.ProtocolOpenAICompatible, json.RawMessage(`{"id":"`+tc.id+`"}`))
		if v.MetadataConfirmed || v.MetadataSource != tc.want || v.SuggestedLimits.MaxOutputTokens != tc.max {
			t.Fatalf("fallback: %+v", v)
		}
	}
}
func TestDiscoveryNativeMetadataAndFallback(t *testing.T) {
	calls := 0
	failNative := false
	a := aimodel.NewHTTPDiscoveryAdapter(aimodel.ProtocolOpenAICompatible)
	a.Client = &http.Client{Transport: discoveryTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Header.Get("Authorization") != "Bearer fixture-key" {
			t.Errorf("credential not reused")
		}
		if r.URL.Path == "/compatible-mode/v1/models" {
			return discoveryResponse(200, `{"data":[{"id":"qwen3.7-plus"}]}`), nil
		}
		if r.URL.Path != "/api/v1/models" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if failNative {
			return discoveryResponse(503, `{}`), nil
		}
		return discoveryResponse(200, `{"data":[{"id":"qwen3.7-plus","model_info":{"context_window":1000000,"max_output_tokens":131072},"capabilities":["TG","Reasoning","VU"],"inference_metadata":{"request_modality":["Text","Image","Video"],"response_modality":["Text"]}}]}`), nil
	})}
	in := aimodel.DiscoveryRequest{BaseURL: "https://test.us-east-1.maas.aliyuncs.com/compatible-mode", APIKey: "fixture-key"}
	page, err := a.Discover(context.Background(), in)
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("discover: %v %+v", err, page)
	}
	v := page.Items[0]
	if !v.MetadataConfirmed || v.MetadataSource != aimodel.MetadataProviderAPI || v.SuggestedLimits.MaxOutputTokens != 131072 || !hasDiscoveryFeature(v.SuggestedCapabilities.Features, aimodel.FeatureVision) || !hasDiscoveryFeature(v.SuggestedCapabilities.Features, aimodel.FeatureReasoning) || !hasDiscoveryModality(v.SuggestedCapabilities.InputModalities, aimodel.ModalityVideo) {
		t.Fatalf("native: %+v", v)
	}
	failNative = true
	page, err = a.Discover(context.Background(), in)
	if err != nil || page.Items[0].MetadataSource != aimodel.MetadataBuiltinCatalog {
		t.Fatalf("fallback: %v %+v", err, page)
	}
	if calls != 4 {
		t.Fatalf("requests=%d", calls)
	}
}
func TestDiscoveryNativeMetadataForResponsesProtocolOnMaas(t *testing.T) {
	a := aimodel.NewHTTPDiscoveryAdapter(aimodel.ProtocolOpenAI)
	a.Client = &http.Client{Transport: discoveryTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/compatible-mode/v1/models" {
			return discoveryResponse(200, `{"data":[{"id":"qwen4-max"}]}`), nil
		}
		if r.URL.Path != "/api/v1/models" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		return discoveryResponse(200, `{"data":[{"id":"qwen4-max","model_info":{"context_window":262144,"max_output_tokens":65536},"capabilities":["TG","Reasoning"]}]}`), nil
	})}
	in := aimodel.DiscoveryRequest{BaseURL: "https://test.cn-beijing.maas.aliyuncs.com/compatible-mode", APIKey: "fixture-key"}
	page, err := a.Discover(context.Background(), in)
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("discover: %v %+v", err, page)
	}
	v := page.Items[0]
	if v.MetadataSource != aimodel.MetadataProviderAPI || v.SuggestedLimits.ContextWindow != 262144 || v.SuggestedLimits.MaxOutputTokens != 65536 {
		t.Fatalf("Responses protocol on maas must use native limits, got %+v", v)
	}
}

func TestDiscoveryBodyLimitAndUnsafeEndpoint(t *testing.T) {
	a := aimodel.NewHTTPDiscoveryAdapter(aimodel.ProtocolOpenAI)
	a.Client = &http.Client{Transport: discoveryTransport(func(*http.Request) (*http.Response, error) {
		return discoveryResponse(200, strings.Repeat("x", aimodel.MaxDiscoveryBody+1)), nil
	})}
	if _, err := a.Discover(context.Background(), aimodel.DiscoveryRequest{BaseURL: "https://api.openai.com"}); err == nil {
		t.Fatal("oversized response accepted")
	}
	if _, err := a.Discover(context.Background(), aimodel.DiscoveryRequest{BaseURL: "https://127.0.0.1"}); err == nil {
		t.Fatal("loopback endpoint accepted")
	}
}
