package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

func TestWorkflowImagePresetsOnWire(t *testing.T) {
	_, models, _ := generationFixture(t)
	view, _, err := aimodelruntime.ProjectGeneration(models["image-a"])
	if err != nil {
		t.Fatal(err)
	}
	size := view.Parameters["size"]
	if size.Default != "1024x1024" || len(size.Sizing.Presets) != 15 {
		t.Fatal(size)
	}
	want := strings.Fields("1536x864 2048x1152 2560x1440 864x1536 1152x2048 1440x2560 1024x1024 1536x1536 2048x2048 1280x960 1792x1344 2304x1728 960x1280 1344x1792 1728x2304")
	for i, preset := range size.Sizing.Presets {
		if preset.Size != want[i] || !size.MatchesText(preset.Size) {
			t.Fatal(preset)
		}
		data, err := imageProfilePayload(t, gatewayImageBase, nil, aimodelruntime.ImageGenerateRequest{Size: preset.Size})
		if err != nil || data["size"] != want[i] || data["quality"] != nil || data["aspect_ratio"] != nil {
			t.Fatal(i, err)
		}
	}
	router := models["router"]
	delete(router.Limits.ImageParameters, "resolution")
	view, _, err = aimodelruntime.ProjectGeneration(router)
	if err != nil || view.Parameters["size"].Type != "" || view.Parameters["aspect_ratio"].Default != "1:1" {
		t.Fatal(view, err)
	}
}

func TestWorkflowImageSeedreamLimitsAndDynamicCalls(t *testing.T) {
	ctx, models, svc := generationFixture(t)
	m := models["image-b"]
	m.RemoteModelID = "doubao-seedream-5-5-261028"
	view, _, err := aimodelruntime.ProjectGeneration(m)
	if err != nil {
		t.Fatal(err)
	}
	size := view.Parameters["size"]
	for _, value := range []string{"1024x1024", "1280*720", "960x960", "2880x2880", "3840x2160", "3840x240", "1.5K"} {
		if !size.MatchesText(value) {
			t.Error("rejected", value)
		}
	}
	calls := 0
	svc.Image = imageRuntimeFunc(func(_ context.Context, r aimodelruntime.ImageGenerateRequest) (*aimodelruntime.ImageGenerateResponse, error) {
		calls++
		if r.ModelAlias != "image-b" || r.Size != "1024x1024" {
			t.Fatal("wrong resolved request")
		}
		return &aimodelruntime.ImageGenerateResponse{Images: []aimodelruntime.GeneratedImage{{MediaType: "image/png", Data: batchPNG(t, calls)}}}, nil
	})
	args := map[string]any{"model_alias": "image-b", "prompt": "fixture"}
	node := workflow.Node{ID: "draw", Type: "image.generate", Config: map[string]any{"arguments": args, "waive_confirmation": true}}
	for _, value := range []string{"900x900", "959x960", "2881x2880", "4000x240", "0x10", "1.5x2", "-1x4", "99999999999999999999999999x2", "x", ""} {
		args["size"] = value
		if e := svc.Validate(ctx, node); e == nil || !strings.Contains(e.Error(), "size") {
			t.Error(value, e)
		}
		raw, _ := json.Marshal(args)
		if _, e := generateMedia(ctx, svc, node.Type, raw); e == nil {
			t.Fatal(value)
		}
	}
	node.Config["mapping"] = map[string]any{"size": "$input/size", "model_alias": "$input/model"}
	if err = svc.Validate(ctx, node); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		value := "1024x1024"
		if i == 0 {
			value = "900x900"
		}
		raw, err := workflow.Arguments(node, json.RawMessage(`{"model":"image-b","size":"`+value+`"}`), nil)
		if err != nil {
			t.Fatal(err)
		}
		out, err := generateMedia(ctx, svc, node.Type, raw)
		if i == 0 {
			var f *aimodelruntime.MediaFailure
			if !errors.As(err, &f) || f.Size != value || f.Recommended != "1024x1024" || calls != 0 {
				t.Fatal("unsafe or missing preflight", err)
			}
		} else if err != nil || out.Count != 1 || calls != i {
			t.Fatal("wrong batch", i, calls, err)
		}
	}
	m.RemoteModelID = "unrelated"
	m.Limits.ImagePixels = &aimodel.ImagePixelLimits{MinWidth: 1200, MaxWidth: 1600, MinHeight: 800, MaxHeight: 1600, Step: 16, MaxPixels: 1920000}
	view, _, err = aimodelruntime.ProjectGeneration(m)
	size = view.Parameters["size"]
	if err != nil || size.Default != nil || !size.MatchesText("1200x1600") || size.MatchesText("1600x1600") || size.MatchesText("1201x800") || size.MatchesText("1184x800") {
		t.Fatal(size, err)
	}
	for _, preset := range size.Sizing.Presets {
		if !size.MatchesText(preset.Size) {
			t.Fatal("invalid preset", preset)
		}
	}
	m.Limits.ImagePixels = nil
	view, _, _ = aimodelruntime.ProjectGeneration(m)
	if !view.Parameters["size"].MatchesText("900x900") {
		t.Fatal("version rule leaked to other models")
	}
}

func TestWorkflowMediaSafeAdapterFailures(t *testing.T) {
	for _, tc := range []struct {
		status   int
		category aimodelruntime.ErrorCategory
		param    string
		retry    bool
	}{
		{400, aimodelruntime.ErrorInvalidRequest, "size", false}, {400, aimodelruntime.ErrorInvalidRequest, "", false},
		{429, aimodelruntime.ErrorRateLimited, "", true}, {503, aimodelruntime.ErrorProviderUnavailable, "", true}, {408, aimodelruntime.ErrorTimeout, "", true},
	} {
		body := `{"error":{"message":"SECRET_MARKER https://test.invalid/?signature=private","param":"SECRET_MARKER","code":"SECRET_MARKER"}}`
		if tc.param != "" {
			body = `{"error":{"code":"InvalidParameter","param":"size","message":"SECRET_MARKER"}}`
		}
		client := imageHTTPClient(func(req *http.Request) (*http.Response, error) {
			return &http.Response{Request: req, StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{"X-Request-Id": []string{"req-1234"}}}, nil
		})
		ctx := context.Background()
		_, img := aimodelruntime.NewOpenAICompatibleImageAdapter(client).Generate(ctx, aimodelruntime.ImageAdapterRequest{Request: aimodelruntime.ImageGenerateRequest{Prompt: "SECRET_MARKER", N: 1}, Model: &aimodel.ResolvedModel{Protocol: aimodel.ProtocolOpenAICompatible, BaseURL: gatewayImageBase, Credential: "SECRET_MARKER"}})
		_, router := aimodelruntime.NewOpenRouterImageAdapter(client).Generate(ctx, openRouterImageInput())
		_, video := aimodelruntime.NewArkVideoAdapter(client).Submit(ctx, arkVideoInput())
		for _, err := range []error{img, router, video} {
			var re *aimodelruntime.RuntimeError
			if !errors.As(err, &re) || re.Category != tc.category || re.Retryable != tc.retry {
				t.Fatal(tc, err)
			}
			f := aimodelruntime.NewMediaFailure(ctx, err, "alias", "trace-1234")
			if f.HTTPStatus != tc.status || f.Parameter != tc.param || f.ProviderRequestID != "req-1234" || f.TraceID != "trace-1234" || f.Reason == "" || f.Suggestion == "" {
				t.Fatal(tc, f)
			}
			if (f.ProviderCode == "InvalidParameter") != (tc.param != "") {
				t.Fatal(f)
			}
			raw, _ := json.Marshal([]any{re, f, f.Error(), err.Error()})
			if bytes.Contains(raw, []byte("SECRET_MARKER")) || bytes.Contains(raw, []byte("signature")) || tc.param == "" && bytes.Contains(raw, []byte("尺寸")) {
				t.Fatal("unsafe diagnostic or invented cause")
			}
		}
	}
}
