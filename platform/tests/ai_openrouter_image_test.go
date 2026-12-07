package tests

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
)

func imageParam(kind string, min, max int64, values ...string) aimodel.ImageParameter {
	return aimodel.ImageParameter{Type: kind, Min: &min, Max: &max, Values: values}
}

func openRouterImageInput(references ...aimodelruntime.ImageReference) aimodelruntime.ImageAdapterRequest {
	return aimodelruntime.ImageAdapterRequest{
		Request: aimodelruntime.ImageGenerateRequest{ModelAlias: "product-image", Prompt: "a cup", Size: "1K", AspectRatio: "1:1", OutputFormat: "png", N: 1, References: references},
		Model: &aimodel.ResolvedModel{Protocol: aimodel.ProtocolOpenRouterImage, BaseURL: "https://example.com/api/v1", Credential: "test-secret", RemoteModelID: "acme/image", Limits: aimodel.Limits{ImageParameters: map[string]aimodel.ImageParameter{
			"resolution": imageParam("enum", 0, 0, "1K", "2K"), "aspect_ratio": imageParam("enum", 0, 0, "1:1"), "output_format": imageParam("enum", 0, 0, "png"), "n": imageParam("range", 1, 1), "input_references": imageParam("range", 0, 2),
		}}},
	}
}

func TestOpenRouterImageRequestResponseAndCost(t *testing.T) {
	client := imageHTTPClient(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/api/v1/images" || req.Method != http.MethodPost || req.Header.Get("Authorization") != "Bearer test-secret" {
			t.Errorf("unexpected request %s", req.URL)
		}
		var payload map[string]any
		if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		refs, ok := payload["input_references"].([]any)
		if !ok || len(refs) != 1 || refs[0].(map[string]any)["type"] != "image_url" || refs[0].(map[string]any)["image_url"].(map[string]any)["url"] != "data:image/png;base64,"+base64.StdEncoding.EncodeToString(testPNG) {
			t.Errorf("references: %#v", payload)
		}
		if payload["resolution"] != "1K" || payload["aspect_ratio"] != "1:1" || payload["output_format"] != "png" || payload["n"] != float64(1) {
			t.Errorf("parameters: %#v", payload)
		}
		body := `{"id":"img-1","data":[{"b64_json":"` + base64.StdEncoding.EncodeToString(testWebP) + `","media_type":"image/webp"}],"usage":{"cost":0.000012345678901}}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	})
	resp, err := aimodelruntime.NewOpenRouterImageAdapter(client).Generate(context.Background(), openRouterImageInput(aimodelruntime.ImageReference{Data: testPNG}))
	if err != nil {
		t.Fatal(err)
	}
	if resp.Images[0].MediaType != "image/webp" || resp.Usage.CostUSD == nil || *resp.Usage.CostUSD != "0.000012345678901" || !resp.Usage.Reported {
		t.Fatalf("response: %+v", resp)
	}
}

func TestOpenRouterImageRejectsUnknownLimitsAndMediaMismatch(t *testing.T) {
	input := openRouterImageInput(aimodelruntime.ImageReference{Data: testPNG}, aimodelruntime.ImageReference{Data: testPNG}, aimodelruntime.ImageReference{Data: testPNG})
	adapter := aimodelruntime.NewOpenRouterImageAdapter(imageHTTPClient(func(*http.Request) (*http.Response, error) {
		t.Fatal("invalid request reached provider")
		return nil, nil
	}))
	for _, mutate := range []func(*aimodelruntime.ImageAdapterRequest){
		func(*aimodelruntime.ImageAdapterRequest) {},
		func(in *aimodelruntime.ImageAdapterRequest) { in.Request.References = nil; in.Request.Size = "4K" },
		func(in *aimodelruntime.ImageAdapterRequest) {
			in.Request.References = nil
			delete(in.Model.Limits.ImageParameters, "resolution")
		},
	} {
		candidate := input
		candidate.Model = &aimodel.ResolvedModel{}
		*candidate.Model = *input.Model
		candidate.Model.Limits.ImageParameters = make(map[string]aimodel.ImageParameter)
		for key, value := range input.Model.Limits.ImageParameters {
			candidate.Model.Limits.ImageParameters[key] = value
		}
		mutate(&candidate)
		_, err := adapter.Generate(context.Background(), candidate)
		var re *aimodelruntime.RuntimeError
		if !errors.As(err, &re) || re.Category != aimodelruntime.ErrorCapabilityNotSupported || !strings.Contains(re.Message, "choose") {
			t.Fatalf("expected actionable error, got %v", err)
		}
	}
	input = openRouterImageInput()
	client := imageHTTPClient(func(req *http.Request) (*http.Response, error) {
		body := `{"data":[{"b64_json":"` + base64.StdEncoding.EncodeToString(testPNG) + `","media_type":"image/jpeg"}]}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	})
	_, err := aimodelruntime.NewOpenRouterImageAdapter(client).Generate(context.Background(), input)
	var re *aimodelruntime.RuntimeError
	if !errors.As(err, &re) || re.Category != aimodelruntime.ErrorResponseMismatch {
		t.Fatalf("media mismatch: %v", err)
	}
}

func TestOpenRouterImageCatalogDiscovery(t *testing.T) {
	adapter := aimodel.NewHTTPDiscoveryAdapter(aimodel.ProtocolOpenRouterImage)
	adapter.Client = &http.Client{Transport: discoveryTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/api/v1/images/models" {
			t.Errorf("catalog path: %s", req.URL.Path)
		}
		return discoveryResponse(200, `{"data":[{"id":"acme/image","name":"Image","architecture":{"input_modalities":["text","image"],"output_modalities":["image"]},"supported_parameters":{"resolution":{"type":"enum","values":["1K","2K"]},"input_references":{"type":"range","min":0,"max":10},"n":{"type":"range","min":1,"max":1}}}]}`), nil
	})}
	page, err := adapter.Discover(context.Background(), aimodel.DiscoveryRequest{BaseURL: "https://example.com/api/v1", APIKey: "test-secret"})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || !page.Items[0].MetadataConfirmed || page.Items[0].MetadataSource != aimodel.MetadataOpenRouter || page.Items[0].SuggestedType != aimodel.ModelTypeImage || page.Items[0].SuggestedLimits.MaxInputImages != 10 || len(page.Items[0].SuggestedLimits.ImageParameters) != 3 {
		t.Fatalf("image catalog: %+v", page)
	}
}

func TestLiveOpenRouterImageAPI(t *testing.T) {
	key, model := os.Getenv("AINP_TEST_OPENROUTER_API_KEY"), os.Getenv("AINP_TEST_OPENROUTER_IMAGE_MODEL")
	if key == "" || model == "" {
		t.Skip("OpenRouter image variables are not set")
	}
	discovery := aimodel.NewHTTPDiscoveryAdapter(aimodel.ProtocolOpenRouterImage)
	page, err := discovery.Discover(context.Background(), aimodel.DiscoveryRequest{APIKey: key, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	var selected *aimodel.RemoteModel
	for i := range page.Items {
		if page.Items[i].ID == model {
			selected = &page.Items[i]
			break
		}
	}
	if selected == nil || !selected.MetadataConfirmed {
		t.Skip("configured image model was not on first catalog page")
	}
	in := openRouterImageInput()
	in.Model.BaseURL, in.Model.RemoteModelID, in.Model.Credential = "", model, key
	in.Model.Limits = selected.SuggestedLimits
	in.Request.Size, in.Request.AspectRatio, in.Request.OutputFormat = "", "", ""
	response, err := aimodelruntime.NewOpenRouterImageAdapter(nil).Generate(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if len(response.Images) != 1 || response.Images[0].MediaType == "" || response.Usage.CostUSD == nil {
		t.Fatalf("invalid live response")
	}
	if _, supportsReferences := selected.SuggestedLimits.ImageParameters["input_references"]; supportsReferences && aimodel.Satisfies(selected.SuggestedCapabilities, aimodel.ImageRequirements(true)) {
		in.Request.References = []aimodelruntime.ImageReference{{Data: response.Images[0].Data, MediaType: response.Images[0].MediaType}}
		if _, err := aimodelruntime.NewOpenRouterImageAdapter(nil).Generate(context.Background(), in); err != nil {
			t.Fatal(err)
		}
	}
}
