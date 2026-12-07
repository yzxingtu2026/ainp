package tests

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/host"
)

var testPNG = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x00")
var testWebP = []byte("RIFF\x04\x00\x00\x00WEBP")

type imageHTTPClient func(*http.Request) (*http.Response, error)

func (f imageHTTPClient) Do(req *http.Request) (*http.Response, error) { return f(req) }

func imageAdapterInput(base string, references ...aimodelruntime.ImageReference) aimodelruntime.ImageAdapterRequest {
	return aimodelruntime.ImageAdapterRequest{Request: aimodelruntime.ImageGenerateRequest{ModelAlias: "product-image", Prompt: "a cup", N: 1, References: references}, Model: &aimodel.ResolvedModel{BaseURL: base, Protocol: aimodel.ProtocolOpenAICompatible, Credential: "test-secret", RemoteModelID: "seedream", DeploymentID: "dep"}}
}

func TestImageRequestValidationAndRegistry(t *testing.T) {
	req := imageAdapterInput("https://example.com/api/v3").Request
	req.Normalize()
	if err := req.Validate(context.Background()); err != nil {
		t.Fatal(err)
	}
	req.References = make([]aimodelruntime.ImageReference, aimodelruntime.MaxImageReferences+1)
	if err := req.Validate(context.Background()); err == nil {
		t.Fatal("reference ceiling was not enforced")
	}
	req.References = []aimodelruntime.ImageReference{{Data: testPNG, MediaType: "image/jpeg"}}
	if err := req.Validate(context.Background()); err == nil {
		t.Fatal("media type mismatch accepted")
	}
	req.References[0].MediaType = "image/png"
	if err := req.Validate(context.Background()); err != nil {
		t.Fatal(err)
	}
	registry := aimodelruntime.NewImageAdapterRegistry()
	if _, ok := registry.Get("unknown"); ok {
		t.Fatal("unknown image protocol resolved")
	}
	if err := registry.Register(aimodel.ProtocolOpenAICompatible, &aimodelruntime.FakeImageAdapter{Images: []aimodelruntime.GeneratedImage{{Data: testPNG, MediaType: "image/png"}}}); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(aimodel.ProtocolOpenAICompatible, &aimodelruntime.FakeImageAdapter{}); err == nil {
		t.Fatal("duplicate adapter accepted")
	}
}

func TestOpenAIImageJSONMappingAndBase64Response(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/images/generations" || r.Method != http.MethodPost {
			t.Errorf("wrong endpoint: %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-secret" {
			t.Error("missing bearer credential")
		}
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		if payload["model"] != "seedream" || payload["prompt"] != "a cup" || payload["n"] != float64(1) || payload["response_format"] != "b64_json" {
			t.Errorf("invalid mapping: %#v", payload)
		}
		if image, ok := payload["image"].(string); !ok || image != "data:image/png;base64,"+base64.StdEncoding.EncodeToString(testPNG) {
			t.Errorf("invalid SeedEdit reference: %#v", payload["image"])
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "img-1", "data": []map[string]any{{"b64_json": base64.StdEncoding.EncodeToString(testWebP)}}, "usage": map[string]any{"total_tokens": 7}})
	}))
	defer server.Close()
	adapter := aimodelruntime.NewOpenAICompatibleImageAdapter(server.Client())
	response, err := adapter.Generate(context.Background(), imageAdapterInput(server.URL+"/api/v3", aimodelruntime.ImageReference{Data: testPNG, MediaType: "image/png"}))
	if err != nil {
		t.Fatal(err)
	}
	if len(response.Images) != 1 || response.Images[0].MediaType != "image/webp" || string(response.Images[0].Data) != string(testWebP) {
		t.Fatalf("unexpected image: %#v", response.Images)
	}
	if !response.Usage.Reported || *response.Usage.TotalTokens != 7 || response.ProviderRequestID != "img-1" {
		t.Fatalf("unexpected usage: %#v", response)
	}
}

func TestOpenAIImageURLResponseAndFailures(t *testing.T) {
	client := imageHTTPClient(func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodGet {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(testPNG))), Request: req}, nil
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":[{"url":"https://example.com/output.png"}]}`)), Request: req}, nil
	})
	adapter := aimodelruntime.NewOpenAICompatibleImageAdapter(client)
	response, err := adapter.Generate(context.Background(), imageAdapterInput("https://example.com/api/v3"))
	if err != nil {
		t.Fatal(err)
	}
	if response.Images[0].MediaType != "image/png" {
		t.Fatalf("URL image not decoded: %#v", response.Images)
	}
	adapter.Client = imageHTTPClient(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader(`{"error":"secret provider body"}`)), Request: req}, nil
	})
	_, err = adapter.Generate(context.Background(), imageAdapterInput("https://example.com/api/v3"))
	var runtimeErr *aimodelruntime.RuntimeError
	if !errors.As(err, &runtimeErr) || runtimeErr.Category != aimodelruntime.ErrorInvalidRequest || runtimeErr.Retryable || strings.Contains(err.Error(), "secret") {
		t.Fatalf("unexpected error classification: %v", err)
	}
	_, err = aimodelruntime.NewOpenAICompatibleImageAdapter(client).Generate(context.Background(), imageAdapterInput(""))
	if !errors.As(err, &runtimeErr) || runtimeErr.Category != aimodelruntime.ErrorInvalidRequest {
		t.Fatalf("missing endpoint accepted: %v", err)
	}
}

func TestImageEditRequiresCompatibleProtocolAndSafeURL(t *testing.T) {
	input := imageAdapterInput("https://example.com/v1", aimodelruntime.ImageReference{Data: testPNG, MediaType: "image/png"})
	input.Model.Protocol = aimodel.ProtocolOpenAI
	_, err := aimodelruntime.NewOpenAIImageAdapter(nil).Generate(context.Background(), input)
	var runtimeErr *aimodelruntime.RuntimeError
	if !errors.As(err, &runtimeErr) || runtimeErr.Category != aimodelruntime.ErrorCapabilityNotSupported || !strings.Contains(runtimeErr.Message, "SeedEdit") {
		t.Fatalf("official multipart edit must fail closed with guidance: %v", err)
	}
	client := imageHTTPClient(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":[{"url":"http://localhost/private.png"}]}`)), Request: req}, nil
	})
	_, err = aimodelruntime.NewOpenAICompatibleImageAdapter(client).Generate(context.Background(), imageAdapterInput("https://example.com/v1"))
	if !errors.As(err, &runtimeErr) || runtimeErr.Category != aimodelruntime.ErrorInvalidRequest || runtimeErr.Stage != "response" {
		t.Fatalf("unsafe image URL was accepted: %v", err)
	}
}

type downstreamImageModule struct{ invoked bool }

func (*downstreamImageModule) ID() string { return "imageconsumer" }
func (m *downstreamImageModule) Register(application *app.App) error {
	_, err := application.ImageRuntime.Generate(context.Background(), aimodelruntime.ImageGenerateRequest{ModelAlias: "product-image", Prompt: "a cup"})
	m.invoked = true
	return err
}
func TestDownstreamHostImageRuntimeContract(t *testing.T) {
	module := &downstreamImageModule{}
	if _, err := host.New(host.WithModules(module)); err != nil {
		t.Fatal(err)
	}
	application := &app.App{ImageRuntime: imageRuntimeFunc(func(context.Context, aimodelruntime.ImageGenerateRequest) (*aimodelruntime.ImageGenerateResponse, error) {
		return &aimodelruntime.ImageGenerateResponse{Images: []aimodelruntime.GeneratedImage{{Data: testPNG, MediaType: "image/png"}}}, nil
	})}
	if err := module.Register(application); err != nil || !module.invoked {
		t.Fatalf("downstream contract failed: %v", err)
	}
}

type imageRuntimeFunc func(context.Context, aimodelruntime.ImageGenerateRequest) (*aimodelruntime.ImageGenerateResponse, error)

func (f imageRuntimeFunc) Generate(ctx context.Context, req aimodelruntime.ImageGenerateRequest) (*aimodelruntime.ImageGenerateResponse, error) {
	return f(ctx, req)
}

func TestLiveOpenAICompatibleImageGeneration(t *testing.T) {
	base, model, key := os.Getenv("AINP_TEST_IMAGE_BASE_URL"), os.Getenv("AINP_TEST_IMAGE_MODEL"), os.Getenv("AINP_TEST_IMAGE_API_KEY")
	if base == "" || model == "" || key == "" {
		t.Skip("image endpoint variables are not set")
	}
	adapter := aimodelruntime.NewOpenAICompatibleImageAdapter(nil)
	in := imageAdapterInput(base)
	in.Model.RemoteModelID, in.Model.Credential = model, key
	response, err := adapter.Generate(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if len(response.Images) == 0 || len(response.Images[0].Data) == 0 || response.Images[0].MediaType == "" {
		t.Fatalf("invalid live image response")
	}
	edit := os.Getenv("AINP_TEST_IMAGE_EDIT_MODEL")
	if edit == "" {
		t.Skip("image edit model variable is not set")
	}
	in.Model.RemoteModelID = edit
	in.Request.References = []aimodelruntime.ImageReference{{Data: response.Images[0].Data, MediaType: response.Images[0].MediaType}}
	_, err = adapter.Generate(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
}
