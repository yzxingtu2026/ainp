package tests

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
)

func TestProviderEndpointNormalizationKeepsVersionAndBackfillsLegacyRoots(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"", ""},
		{"https://api.example.com", "https://api.example.com/v1"},
		{"https://api.example.com/", "https://api.example.com/v1"},
		{"  https://api.example.com  ", "https://api.example.com/v1"},
		{"https://api.example.com/v1", "https://api.example.com/v1"},
		{"https://api.example.com/v1/", "https://api.example.com/v1"},
		{"https://ark.cn-beijing.volces.com/api/v3", "https://ark.cn-beijing.volces.com/api/v3"},
		{"https://dashscope.aliyuncs.com/compatible-mode/v1", "https://dashscope.aliyuncs.com/compatible-mode/v1"},
		{"https://api.v1.example.com", "https://api.v1.example.com/v1"},
	} {
		if got := aimodel.NormalizeEndpoint(tc.in); got != tc.want {
			t.Fatalf("NormalizeEndpoint(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	for _, tc := range []struct{ in, want string }{
		{"", ""},
		{"https://api.anthropic.com", "https://api.anthropic.com"},
		{"https://api.anthropic.com/v1", "https://api.anthropic.com"},
		{"https://api.anthropic.com/v1/", "https://api.anthropic.com"},
	} {
		if got := aimodel.AnthropicEndpoint(tc.in); got != tc.want {
			t.Fatalf("AnthropicEndpoint(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestProviderSuppliedVersionSegmentReachesEveryAdapter(t *testing.T) {
	chatServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/chat/completions" {
			t.Errorf("unexpected chat path %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"id\":\"chat-1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"hello\"},\"finish_reason\":\"stop\"}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer chatServer.Close()
	chat := newEinoTestModel(t, aimodel.ProtocolOpenAICompatible, chatServer.URL+"/api/v3")
	stream, err := chat.Stream(context.Background(), einoTestRequest())
	if err != nil {
		t.Fatal(err)
	}
	var text string
	for _, event := range collectEinoEvents(t, stream) {
		if event.Type == aimodelruntime.EventOutputTextDelta {
			text += event.Delta
		}
	}
	if text != "hello" {
		t.Fatalf("versioned chat endpoint did not answer: %q", text)
	}

	imageServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/images/generations" {
			t.Errorf("unexpected image path %s", r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"data":[{"b64_json":"`+base64.StdEncoding.EncodeToString(testPNG)+`"}]}`)
	}))
	defer imageServer.Close()
	images, err := aimodelruntime.NewOpenAICompatibleImageAdapter(imageServer.Client()).Generate(context.Background(), imageAdapterInput(imageServer.URL+"/api/v3"))
	if err != nil || len(images.Images) != 1 {
		t.Fatalf("versioned image endpoint failed: %#v %v", images, err)
	}

	embeddingServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/embeddings" {
			t.Errorf("unexpected embedding path %s", r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"data":[{"index":0,"embedding":[1,2]}]}`)
	}))
	defer embeddingServer.Close()
	vectors, err := aimodelruntime.NewOpenAICompatibleEmbeddingAdapter(embeddingServer.Client()).Embed(context.Background(), aimodelruntime.EmbeddingAdapterRequest{
		Request: aimodelruntime.EmbeddingRequest{ModelAlias: "embed", Inputs: []aimodelruntime.EmbeddingItem{{ID: "a", Text: "one"}}},
		Model:   &aimodel.ResolvedModel{BaseURL: embeddingServer.URL + "/api/v3", Credential: "secret", RemoteModelID: "m"},
	})
	if err != nil || len(vectors.Vectors) != 1 {
		t.Fatalf("versioned embedding endpoint failed: %#v %v", vectors, err)
	}

	discovery := aimodel.NewHTTPDiscoveryAdapter(aimodel.ProtocolOpenAICompatible)
	discovery.Client = &http.Client{Transport: discoveryTransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "example.com":
			if r.URL.Path != "/api/v3/models" {
				t.Errorf("unexpected discovery path %s", r.URL.Path)
			}
			return discoveryResponse(200, `{"data":[{"id":"doubao-seedream-4-0-260415"}]}`), nil
		case "openrouter.ai":
			return discoveryResponse(200, `{"data":[]}`), nil
		}
		t.Errorf("unexpected discovery host %s", r.URL.Host)
		return nil, nil
	})}
	page, err := discovery.Discover(context.Background(), aimodel.DiscoveryRequest{BaseURL: "https://example.com/api/v3", ProviderCode: "ark"})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("versioned discovery endpoint failed: %#v %v", page, err)
	}
}

func TestAnthropicEndpointAcceptsVersionedInputWithoutDuplicatingVersion(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Errorf("unexpected anthropic path %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg-1\",\"type\":\"message\",\"role\":\"assistant\",\"content\":[],\"model\":\"fixture\",\"stop_reason\":null,\"usage\":{\"input_tokens\":2,\"output_tokens\":0}}}\n\n")
		fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
		fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"hello\"}}\n\n")
		fmt.Fprint(w, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
		fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":1}}\n\n")
		fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	defer server.Close()
	for _, base := range []string{server.URL, server.URL + "/v1"} {
		chat := newEinoTestModel(t, aimodel.ProtocolAnthropic, base)
		stream, err := chat.Stream(context.Background(), einoTestRequest())
		if err != nil {
			t.Fatal(err)
		}
		var text string
		for _, event := range collectEinoEvents(t, stream) {
			if event.Type == aimodelruntime.EventOutputTextDelta {
				text += event.Delta
			}
		}
		if text != "hello" {
			t.Fatalf("anthropic base %q did not answer: %q", base, text)
		}
	}
}
