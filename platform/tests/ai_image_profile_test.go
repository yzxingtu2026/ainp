package tests

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/imagegeneration"
)

const (
	arkImageBase     = "https://ark.cn-beijing.volces.com/api/v3"
	bailianImageBase = "https://ws-x.cn-beijing.maas.aliyuncs.com/compatible-mode"
	gatewayImageBase = "https://www.micuapi.ai/v1"
)

func imageProfilePayload(t *testing.T, base string, config map[string]any, intent aimodelruntime.ImageGenerateRequest) (map[string]any, error) {
	t.Helper()
	intent.ModelAlias, intent.Prompt = "product-image", "a cup"
	if intent.N == 0 {
		intent.N = 1
	}
	encoded := base64.StdEncoding.EncodeToString(testPNG)
	images := make([]string, intent.N)
	for i := range images {
		images[i] = `{"b64_json":"` + encoded + `"}`
	}
	body := `{"data":[` + strings.Join(images, ",") + `]}`
	var payload map[string]any
	client := imageHTTPClient(func(r *http.Request) (*http.Response, error) {
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	_, err := aimodelruntime.NewOpenAICompatibleImageAdapter(client).Generate(context.Background(), aimodelruntime.ImageAdapterRequest{
		Request: intent,
		Model:   &aimodel.ResolvedModel{BaseURL: base, Protocol: aimodel.ProtocolOpenAICompatible, Credential: "k", RemoteModelID: "m", Config: config},
	})
	return payload, err
}

func TestImageProfileSendsOnlyProviderAcceptedParameters(t *testing.T) {
	payload, err := imageProfilePayload(t, arkImageBase, nil, aimodelruntime.ImageGenerateRequest{Size: "1328*1328", AspectRatio: "1:1", Background: "transparent"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := payload["n"]; ok {
		t.Fatalf("ark must not receive n: %#v", payload)
	}
	if _, ok := payload["aspect_ratio"]; ok {
		t.Fatalf("generations endpoints must not receive aspect_ratio: %#v", payload)
	}
	if payload["watermark"] != false || payload["size"] != "1328x1328" || payload["background"] != "transparent" {
		t.Fatalf("ark intent mapping wrong: %#v", payload)
	}

	for _, base := range []string{bailianImageBase, "https://dashscope.aliyuncs.com/compatible-mode"} {
		payload, err = imageProfilePayload(t, base, nil, aimodelruntime.ImageGenerateRequest{OutputFormat: "png", N: 2})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := payload["output_format"]; ok {
			t.Fatalf("bailian fixes png and must not receive output_format: %#v", payload)
		}
		if payload["n"] != float64(2) || payload["watermark"] != false {
			t.Fatalf("bailian intent mapping wrong: %#v", payload)
		}
	}

	payload, err = imageProfilePayload(t, gatewayImageBase, nil, aimodelruntime.ImageGenerateRequest{OutputFormat: "webp", Background: "opaque"})
	if err != nil {
		t.Fatal(err)
	}
	if payload["output_format"] != "webp" || payload["background"] != "opaque" || payload["n"] != float64(1) {
		t.Fatalf("unknown gateway must keep the OpenAI public set: %#v", payload)
	}
	if _, ok := payload["watermark"]; ok {
		t.Fatalf("OpenAI public set has no watermark: %#v", payload)
	}

	payload, err = imageProfilePayload(t, gatewayImageBase, map[string]any{"image_profile": "ark"}, aimodelruntime.ImageGenerateRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := payload["n"]; ok {
		t.Fatalf("pinned ark profile must drop n: %#v", payload)
	}
	if payload["watermark"] != false {
		t.Fatalf("pinned ark profile must send watermark=false: %#v", payload)
	}

	on := true
	payload, err = imageProfilePayload(t, arkImageBase, nil, aimodelruntime.ImageGenerateRequest{Watermark: &on})
	if err != nil {
		t.Fatal(err)
	}
	if payload["watermark"] != true {
		t.Fatalf("explicit watermark must survive: %#v", payload)
	}
}

func TestImageProfileRejectsContradictingIntent(t *testing.T) {
	for _, tc := range []struct {
		name   string
		base   string
		intent aimodelruntime.ImageGenerateRequest
		field  string
	}{
		{"ark_webp", arkImageBase, aimodelruntime.ImageGenerateRequest{OutputFormat: "webp"}, "output_format"},
		{"ark_multi_image", arkImageBase, aimodelruntime.ImageGenerateRequest{N: 2}, "n"},
		{"bailian_transparent", bailianImageBase, aimodelruntime.ImageGenerateRequest{Background: "transparent"}, "background"},
		{"bailian_jpeg", bailianImageBase, aimodelruntime.ImageGenerateRequest{OutputFormat: "jpeg"}, "output_format"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := imageProfilePayload(t, tc.base, nil, tc.intent)
			var runtimeErr *aimodelruntime.RuntimeError
			if !errors.As(err, &runtimeErr) || runtimeErr.Category != aimodelruntime.ErrorCapabilityNotSupported {
				t.Fatalf("expected capability rejection, got %v", err)
			}
			if !strings.Contains(runtimeErr.Message, tc.field) {
				t.Fatalf("rejection must name the parameter: %s", runtimeErr.Message)
			}
		})
	}
	if err := (aimodelruntime.ImageGenerateRequest{ModelAlias: "a", Prompt: "p", Background: "checkerboard"}).Validate(context.Background()); err == nil {
		t.Fatal("invalid background mode accepted")
	}
}

func TestImageToolForwardsBackgroundAndWatermarkToRuntime(t *testing.T) {
	registry := setting.NewRegistry()
	if err := registry.RegisterCategory(setting.Category{Key: "ai", Title: "AI", Icon: "mdi:brain", Surface: auth.RealmTenant}); err != nil {
		t.Fatal(err)
	}
	if err := registry.RegisterDefinition(setting.Definition{Key: imagegeneration.SettingKey, CategoryKey: "ai", Title: "Image model", Scope: setting.ScopeTenant, Surface: auth.RealmTenant, SchemaVersion: 1, Fields: []setting.Field{{Key: "model_alias", Type: setting.FieldText, Label: "Alias", Default: ""}}}); err != nil {
		t.Fatal(err)
	}
	settings := setting.NewProvider(registry, &imageAliasStore{alias: "image-a"})
	var pngBytes bytes.Buffer
	if err := png.Encode(&pngBytes, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	var received aimodelruntime.ImageGenerateRequest
	runtime := imageRuntimeFunc(func(_ context.Context, req aimodelruntime.ImageGenerateRequest) (*aimodelruntime.ImageGenerateResponse, error) {
		received = req
		return &aimodelruntime.ImageGenerateResponse{Images: []aimodelruntime.GeneratedImage{{Data: append([]byte(nil), pngBytes.Bytes()...), MediaType: "image/png"}}}, nil
	})
	save := func(_ context.Context, id, _, _ string, _ []byte) (string, string, error) { return id, "rev", nil }
	executor := imagegeneration.Executor(settings, nil, runtime, save, func(context.Context) string { return "task-profile" })
	ctx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, TenantID: "tenant-a", PrincipalID: "user-a", Principal: auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: "user-a"}, Realm: auth.RealmTenant, ClientSurface: auth.TenantConsoleSurface})
	watermark := true
	payload, _ := json.Marshal(imagegeneration.Input{Prompt: "transparent logo", Background: "transparent", Watermark: &watermark, Size: "1328x1328"})
	if _, _, err := executor(ctx, payload, nil); err != nil {
		t.Fatal(err)
	}
	if received.Background != "transparent" || received.Watermark == nil || !*received.Watermark || received.Size != "1328x1328" {
		t.Fatalf("tool intent did not reach the runtime: %#v", received)
	}
}
