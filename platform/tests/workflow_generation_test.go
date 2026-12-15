package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/workflowmedia"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/modelruntime"
	workflowmodule "github.com/yzxingtu2026/ainp/platform/modules/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

type generationModels map[string]*aimodel.ResolvedModel

func (models generationModels) Resolve(ctx context.Context, alias string, req aimodel.CapabilityRequirements) (*aimodel.ResolvedModel, error) {
	m := models[alias]
	if auth.MustFromContext(ctx).TenantID != "tenant-a" || m == nil || m.ModelType != req.ModelType || !aimodel.Satisfies(m.Capabilities, req) {
		return nil, errors.New("unavailable")
	}
	return m, nil
}
func (models generationModels) GenerationModels(ctx context.Context) ([]aimodelruntime.GenerationModel, error) {
	var result []aimodelruntime.GenerationModel
	if auth.MustFromContext(ctx).TenantID != "tenant-a" {
		return result, nil
	}
	for alias, model := range models {
		view, _, err := aimodelruntime.ProjectGeneration(model)
		if err != nil {
			continue
		}
		view.Alias = alias
		view.DisplayName = "测试 " + alias
		result = append(result, view)
	}
	return result, nil
}
func generationFixture(t *testing.T) (context.Context, generationModels, *workflowmedia.Service) {
	t.Helper()
	ctx := videoToolContext()
	ac := auth.MustFromContext(ctx)
	ac.Permissions = []string{"workflow.node_catalog", workflowmedia.AliasPermission}
	ac.WorkflowRunID = "run"
	ac.WorkflowNodeRunID = "node"
	images := aimodel.Capabilities{InputModalities: []aimodel.Modality{aimodel.ModalityText, aimodel.ModalityImage}, OutputModalities: []aimodel.Modality{aimodel.ModalityImage}, Features: []aimodel.Feature{aimodel.FeatureImageGeneration}}
	videos := aimodel.Capabilities{InputModalities: images.InputModalities, OutputModalities: []aimodel.Modality{aimodel.ModalityVideo}, Features: []aimodel.Feature{aimodel.FeatureVideoGeneration}}
	models := generationModels{
		"image-a":       {ModelType: aimodel.ModelTypeImage, Protocol: aimodel.ProtocolOpenAI, Capabilities: images},
		"image-b":       {ModelType: aimodel.ModelTypeImage, Protocol: aimodel.ProtocolOpenAICompatible, Config: map[string]any{"image_profile": "ark"}, Capabilities: images},
		"router":        {ModelType: aimodel.ModelTypeImage, Protocol: aimodel.ProtocolOpenRouterImage, Capabilities: images, Limits: aimodel.Limits{ImageParameters: map[string]aimodel.ImageParameter{"resolution": {Type: "enum", Values: []string{"2K", "4K"}}, "aspect_ratio": {Type: "enum", Values: []string{"1:1"}}}}},
		"empty":         {ModelType: aimodel.ModelTypeImage, Protocol: aimodel.ProtocolOpenRouterImage, Capabilities: images},
		"video-default": {ModelType: aimodel.ModelTypeVideo, Protocol: aimodel.ProtocolDashScopeVideo, Config: map[string]any{"video_profile": "bailian"}, Capabilities: videos},
		"ark":           {ModelType: aimodel.ModelTypeVideo, Protocol: aimodel.ProtocolArkVideo, Config: map[string]any{"video_profile": "ark", "video_model_family": "seedance-2-5-fast"}, Capabilities: videos},
	}
	for alias, m := range models {
		m.DeploymentID = "internal-" + alias
		m.RemoteModelID = "internal-remote"
		m.ProviderID = "internal-provider"
		m.Credential = "internal-credential"
		m.BaseURL = "https://internal.invalid"
	}
	save := func(_ context.Context, id, _, _ string, _ []byte) (string, string, error) { return id, "revision", nil }
	svc := &workflowmedia.Service{Models: models, Settings: newImageTestSettings(t), SaveImage: save, SaveVideo: save, LookupVideo: func(context.Context, string) (*aimodelruntime.ContentPart, error) { return nil, nil }}
	return ctx, models, svc
}

func TestWorkflowGenerationCatalog(t *testing.T) {
	ctx, models, svc := generationFixture(t)
	a := app.New(nil, nil, nil, nil)
	if err := workflowmodule.Register(a); err != nil {
		t.Fatal(err)
	}
	a.WorkflowMedia = svc
	result, err := a.Actions.Invoke(ctx, "workflow.node_catalog", nil)
	if err != nil {
		t.Fatal(err)
	}
	catalog := result.(studio.Catalog).MediaModels
	slices.SortFunc(catalog, func(a, b aimodelruntime.GenerationModel) int { return strings.Compare(a.Alias, b.Alias) })
	fixture, err := json.MarshalIndent(catalog, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/workflow/generation.json")
	if err != nil || !bytes.Equal(bytes.TrimSpace(want), fixture) {
		t.Fatal("workflow generation panel fixture drift", err)
	}
	raw, _ := json.Marshal(catalog)
	if len(catalog) != 5 || bytes.Contains(raw, []byte("internal")) || bytes.Contains(raw, []byte("video_profile")) {
		t.Fatalf("unsafe or incomplete projection: %s", raw)
	}
	for _, model := range catalog {
		if model.Default != (model.Alias == "image-a") {
			t.Fatalf("unexpected default %s", model.Alias)
		}
		_, watermark := model.Parameters["watermark"]
		if watermark != (model.Alias != "image-a" && model.Alias != "router") {
			t.Fatal(model.Alias)
		}
		if model.Alias == "ark" && (!slices.Equal(model.Parameters["resolution"].Enum, []string{"480p", "720p"}) || model.Parameters["duration"].Maximum != 30 || len(model.Modes) != 4) {
			t.Fatal(model)
		}
	}
	ctxOther := *auth.MustFromContext(ctx)
	ctxOther.TenantID = "tenant-b"
	if list, err := svc.Catalog(auth.WithContext(ctx, &ctxOther)); err != nil || len(list) > 0 {
		t.Fatal("cross-tenant catalog")
	}
	models["image-b"].Limits.MaxInputImages = 1
	m, _, err := aimodelruntime.ProjectGeneration(models["image-b"])
	if err != nil || m.Parameters["references"].Maximum != 1 {
		t.Fatal("deployment limit ignored")
	}
}

func TestWorkflowGenerationAliasBinding(t *testing.T) {
	ctx, models, svc := generationFixture(t)
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	var calls []aimodelruntime.ImageGenerateRequest
	svc.Image = imageRuntimeFunc(func(_ context.Context, r aimodelruntime.ImageGenerateRequest) (*aimodelruntime.ImageGenerateResponse, error) {
		calls = append(calls, r)
		result := &aimodelruntime.ImageGenerateResponse{}
		for range r.N {
			result.Images = append(result.Images, aimodelruntime.GeneratedImage{Data: bytes.Clone(buf.Bytes()), MediaType: "image/png"})
		}
		return result, nil
	})
	out, err := generateMedia(ctx, svc, "image.generate", json.RawMessage(`{"prompt":"test","n":2,"size":"1024x1024"}`))
	if err != nil || out.Count != 2 || len(out.Images) != 2 || out.Images[0].AttachmentID != out.AttachmentID || out.Images[0].AttachmentID == out.Images[1].AttachmentID || calls[0].ModelAlias != "image-a" {
		t.Fatal("default or count", err)
	}
	n := workflow.Node{ID: "draw", Type: "image.generate", Config: map[string]any{"waive_confirmation": true, "arguments": map[string]any{"prompt": "test", "model_alias": "image-a", "watermark": false}, "mapping": map[string]any{"model_alias": "$input/model"}}}
	registry := &workflow.Registry{}
	if err := workflow.RegisterBuiltins(registry); err != nil {
		t.Fatal(err)
	}
	if err := registry.ValidateConfig(n.Type, n.Config); err != nil {
		t.Fatal(err)
	}
	if err := svc.Validate(ctx, n); err != nil {
		t.Fatal(err)
	}
	for _, alias := range []string{"image-b", "image-a", "missing", ""} {
		raw, err := workflow.Arguments(n, json.RawMessage(`{"model":"`+alias+`"}`), nil)
		if err != nil {
			t.Fatal(err)
		}
		_, err = generateMedia(ctx, svc, n.Type, raw)
		if (err == nil) != (alias == "image-b") {
			t.Fatal(alias, err)
		}
	}
	if len(calls) != 2 || calls[1].ModelAlias != "image-b" || calls[1].Watermark == nil || *calls[1].Watermark {
		t.Fatal("wrong alias, dropped false or unexpected paid call")
	}
	delete(n.Config, "mapping")
	if err := svc.Validate(ctx, n); err == nil || !strings.Contains(err.Error(), "watermark") {
		t.Fatal("static unsupported field", err)
	}
	delete(models, "image-b")
	if _, err := generateMedia(ctx, svc, n.Type, json.RawMessage(`{"prompt":"test","model_alias":"image-b"}`)); err == nil || len(calls) != 2 {
		t.Fatal("disabled alias fell back")
	}
	auth.MustFromContext(ctx).Permissions = nil
	if list, _ := svc.Catalog(ctx); len(list) > 0 {
		t.Fatal("unauthorized projection")
	}
	if _, err := generateMedia(ctx, svc, n.Type, json.RawMessage(`{"prompt":"test","model_alias":"image-a"}`)); err == nil || len(calls) != 2 {
		t.Fatal("unauthorized explicit alias")
	}
	if _, err := generateMedia(ctx, svc, n.Type, json.RawMessage(`{"prompt":"legacy"}`)); err != nil || len(calls) != 3 {
		t.Fatal("legacy tenant default", err)
	}
}

func TestWorkflowGenerationRejectsBeforePayment(t *testing.T) {
	ctx, models, svc := generationFixture(t)
	svc.Settings, _ = newVideoTestSettings(t)
	adapter := &aimodelruntime.FakeVideoAdapter{Response: &aimodelruntime.VideoGenerateResponse{Data: []byte("clip"), MediaType: "video/mp4"}}
	svc.Video = fakeVideoRuntime{adapter: adapter, model: models["ark"]}
	imageCalls := 0
	svc.Image = imageRuntimeFunc(func(context.Context, aimodelruntime.ImageGenerateRequest) (*aimodelruntime.ImageGenerateResponse, error) {
		imageCalls++
		return nil, errors.New("unexpected call")
	})
	for _, tc := range []struct{ kind, alias, field, fragment string }{
		{"image", "image-a", "watermark", `"watermark":false`},
		{"image", "image-a", "n", `"n":0`},
		{"image", "image-a", "n", `"n":5`},
		{"image", "image-b", "n", `"n":1`},
		{"image", "image-a", "aspect_ratio", `"aspect_ratio":"1:1"`},
		{"image", "image-a", "metadata", `"metadata":{}`},
		{"image", "router", "size", `"size":"1K"`},
		{"image", "empty", "model_alias", `"size":"1K"`},
		{"image", "ark", "model_alias", `"size":"1K"`},
		{"video", "ark", "duration", `"duration":0`},
		{"video", "ark", "duration", `"duration":31`},
		{"video", "ark", "duration", `"duration":null`},
		{"video", "ark", "resolution", `"resolution":"1080p"`},
		{"video", "ark", "ratio", `"ratio":"16:9","references":[{"role":"first_frame","attachment_id":"id","revision":"rev"}]`},
		{"video", "ark", "references", `"references":[{"role":"first_frame","attachment_id":"id","revision":"rev"},{"role":"reference_image","attachment_id":"id2","revision":"rev"}]`},
		{"video", "video-default", "references", `"references":[{"role":"last_frame","attachment_id":"id","revision":"rev"}]`},
		{"video", "video-default", "generate_audio", `"generate_audio":false`},
		{"video", "video-default", "ratio", `"ratio":"16:9","references":[{"role":"first_frame","attachment_id":"id","revision":"rev"}]`},
	} {
		raw := json.RawMessage(`{"prompt":"test","model_alias":"` + tc.alias + `",` + tc.fragment + `}`)
		if _, err := generateMedia(ctx, svc, tc.kind+".generate", raw); err == nil || !strings.Contains(err.Error(), tc.field) {
			t.Errorf("expected field %s for %s: %v", tc.field, raw, err)
		}
	}
	if imageCalls != 0 || len(adapter.Submissions) != 0 {
		t.Fatal("invalid requests reached paid runtime")
	}
	for _, raw := range []string{`{"prompt":"test","watermark":false}`, `{"prompt":"test","model_alias":"ark","duration":-1,"generate_audio":false,"watermark":false}`} {
		if _, err := generateMedia(ctx, svc, "video.generate", json.RawMessage(raw)); err != nil {
			t.Fatal(err)
		}
	}
	a, b := adapter.Submissions[0].Request, adapter.Submissions[1].Request
	if a.ModelAlias != "video-default" || a.GenerateAudio != nil || b.ModelAlias != "ark" || b.Duration != -1 || b.GenerateAudio == nil || *b.GenerateAudio || b.Watermark == nil || *b.Watermark {
		t.Fatal("lost explicit flags or alias")
	}
}

func TestWorkflowGenerationRebindGuard(t *testing.T) {
	ctx, models, _ := generationFixture(t)
	_, target, err := aimodelruntime.ProjectGeneration(models["image-a"])
	if err != nil || target.Check(models["image-a"]) != nil {
		t.Fatal(err)
	}
	models["image-a"].DeploymentID = "changed"
	service := modelruntime.NewInvocationService(nil, models, nil)
	adapters := aimodelruntime.NewImageAdapterRegistry()
	paid := &aimodelruntime.FakeImageAdapter{}
	if err := adapters.Register(aimodel.ProtocolOpenAI, paid); err != nil {
		t.Fatal(err)
	}
	service.SetImageAdapters(adapters)
	_, err = service.GenerateImage(ctx, aimodelruntime.ImageGenerateRequest{Target: target, ModelAlias: "image-a", Prompt: "test"})
	if err == nil || !strings.Contains(err.Error(), "model_alias") || len(paid.Calls) > 0 {
		t.Fatal("alias changed after validation", err)
	}
}

func TestWorkflowGenerationReferenceRecheck(t *testing.T) {
	ctx, models, svc := generationFixture(t)
	svc.Settings, _ = newVideoTestSettings(t)
	assets := generatedImageResolver{images: map[string][]byte{"frame": testPNG}}
	svc.Assets = assets
	frame, err := assets.Resolve(ctx, aimodelruntime.AssetResolveRequest{AttachmentID: "frame"})
	if err != nil {
		t.Fatal(err)
	}
	adapter := &aimodelruntime.FakeVideoAdapter{Response: &aimodelruntime.VideoGenerateResponse{Data: []byte("clip"), MediaType: "video/mp4"}}
	svc.Video = fakeVideoRuntime{adapter: adapter, model: models["ark"]}
	node := workflow.Node{ID: "clip", Type: "video.generate", Config: map[string]any{"waive_confirmation": true, "arguments": map[string]any{"prompt": "test", "model_alias": "video-default", "ratio": "16:9"}, "mapping": map[string]any{"references": "$input/frames"}}}
	if err := svc.Validate(ctx, node); err == nil || !strings.Contains(err.Error(), "ratio") {
		t.Fatal("first-frame ratio conflict known before submission", err)
	}
	node.Config["arguments"] = map[string]any{"prompt": "test", "model_alias": "ark"}
	if err := svc.Validate(ctx, node); err != nil {
		t.Fatal(err)
	}
	for _, rev := range []string{"stale", frame.Revision} {
		raw, err := workflow.Arguments(node, json.RawMessage(`{"frames":[{"attachment_id":"frame","revision":"`+rev+`","role":"reference_image"}]}`), nil)
		if err != nil {
			t.Fatal(err)
		}
		_, err = generateMedia(ctx, svc, node.Type, raw)
		if (err == nil) != (rev == frame.Revision) {
			t.Fatal("reference revision", err)
		}
	}
	if len(adapter.Submissions) != 1 || len(adapter.Submissions[0].Request.References) != 1 || adapter.Submissions[0].Request.References[0].Role != aimodelruntime.VideoReferenceImage {
		t.Fatal("wrong reference or paid submission count")
	}
}

func generateMedia(ctx context.Context, svc workflow.MediaRuntime, kind string, raw json.RawMessage) (workflow.MediaOutput, error) {
	req, err := workflow.NewMediaRequest(workflow.Node{Type: kind, Config: map[string]any{"waive_confirmation": true}}, raw)
	if err != nil {
		return workflow.MediaOutput{}, err
	}
	return svc.Generate(ctx, req)
}
