package tests

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/imagegeneration"
)

func TestAssistantImageToolDeclarationsAndCanonicalOutput(t *testing.T) {
	for _, mode := range []aitool.AsyncMode{aitool.AsyncWait, aitool.AsyncDetached} {
		slot := imagegeneration.New(mode, nil, nil)
		definition := slot.Definition()
		if err := definition.Validate(); err != nil {
			t.Fatal(err)
		}
		if definition.AsyncMode != mode || definition.SideEffect != aitool.SideEffectPaid || !definition.RequiresConfirmation {
			t.Fatalf("unsafe image tool declaration: %#v", definition)
		}
		// The model routes sync vs background purely by these descriptions, so each
		// must state when to prefer the other mode instead of reading as a default.
		if mode == aitool.AsyncDetached {
			if !strings.Contains(definition.DescriptionForLLM, "用户要求后台生成") || !strings.Contains(definition.DescriptionForLLM, "image.generate") {
				t.Fatalf("detached image tool must state user-intent routing: %#v", definition)
			}
		} else if !strings.Contains(definition.DescriptionForLLM, "image.generate_background") {
			t.Fatalf("sync image tool must point to the background variant: %#v", definition)
		}
		if err := slot.Metadata().Validate(); err != nil {
			t.Fatal(err)
		}
	}
	part := aimodelruntime.ContentPart{Type: aimodelruntime.PartOutputImage, ImageAttachmentID: "attachment-1", AttachmentRevision: "sha256-1"}
	if err := aimodelruntime.ValidateMessage(aimodelruntime.Message{Role: aimodelruntime.RoleAssistant, Content: []aimodelruntime.ContentPart{part}}); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []aimodelruntime.ContentPart{
		{Type: aimodelruntime.PartOutputImage, ImageAttachmentID: "attachment-1"},
		{Type: aimodelruntime.PartOutputImage, ImageAttachmentID: "attachment-1", AttachmentRevision: "sha256-1", Text: "inline data"},
	} {
		if err := aimodelruntime.ValidateMessage(aimodelruntime.Message{Role: aimodelruntime.RoleAssistant, Content: []aimodelruntime.ContentPart{invalid}}); err == nil {
			t.Fatalf("invalid image part accepted: %#v", invalid)
		}
	}
	if err := aimodelruntime.ValidateMessage(aimodelruntime.Message{Role: aimodelruntime.RoleUser, Content: []aimodelruntime.ContentPart{part}}); err == nil {
		t.Fatal("user cannot forge an output image")
	}
}

type imageAliasStore struct{ alias string }

func (s *imageAliasStore) Get(context.Context, string, string) (*setting.StoredValue, error) {
	return &setting.StoredValue{SchemaVersion: 1, Revision: 1, Values: map[string]any{"model_alias": s.alias}}, nil
}
func (*imageAliasStore) Put(context.Context, string, string, int64, int, map[string]any, string) (*setting.StoredValue, error) {
	return nil, fmt.Errorf("read only test store")
}
func (*imageAliasStore) Delete(context.Context, string, string, int64) error {
	return fmt.Errorf("read only test store")
}

type generatedImageResolver struct{ images map[string][]byte }

func (r generatedImageResolver) Resolve(_ context.Context, req aimodelruntime.AssetResolveRequest) (*aimodelruntime.ResolvedImage, error) {
	data, ok := r.images[req.AttachmentID]
	if !ok {
		return nil, fmt.Errorf("not found")
	}
	hash := sha256.Sum256(data)
	return &aimodelruntime.ResolvedImage{AttachmentID: req.AttachmentID, Revision: hex.EncodeToString(hash[:]), MIME: "image/png", Data: append([]byte(nil), data...)}, nil
}

func TestAssistantImageTaskUsesCurrentAliasAndIdempotentAttachmentForMockBusinessBind(t *testing.T) {
	registry := setting.NewRegistry()
	if err := registry.RegisterCategory(setting.Category{Key: "ai", Title: "AI", Icon: "mdi:brain", Surface: auth.RealmTenant}); err != nil {
		t.Fatal(err)
	}
	if err := registry.RegisterDefinition(setting.Definition{Key: imagegeneration.SettingKey, CategoryKey: "ai", Title: "Image model", Scope: setting.ScopeTenant, Surface: auth.RealmTenant, SchemaVersion: 1, Fields: []setting.Field{{Key: "model_alias", Type: setting.FieldText, Label: "Alias", Default: ""}}}); err != nil {
		t.Fatal(err)
	}
	store := &imageAliasStore{alias: "image-a"}
	settings := setting.NewProvider(registry, store)
	generated := image.NewRGBA(image.Rect(0, 0, 1, 1))
	generated.Set(0, 0, color.RGBA{R: 255, A: 255})
	var pngBytes bytes.Buffer
	if err := png.Encode(&pngBytes, generated); err != nil {
		t.Fatal(err)
	}
	images := map[string][]byte{}
	resolver := generatedImageResolver{images: images}
	var aliases []string
	runtime := imageRuntimeFunc(func(_ context.Context, req aimodelruntime.ImageGenerateRequest) (*aimodelruntime.ImageGenerateResponse, error) {
		aliases = append(aliases, req.ModelAlias)
		return &aimodelruntime.ImageGenerateResponse{Images: []aimodelruntime.GeneratedImage{{Data: append([]byte(nil), pngBytes.Bytes()...), MediaType: "image/png"}}}, nil
	})
	save := func(_ context.Context, id, _, media string, data []byte) (string, string, error) {
		if media != "image/png" {
			return "", "", fmt.Errorf("unexpected MIME")
		}
		images[id] = append([]byte(nil), data...)
		hash := sha256.Sum256(data)
		return id, hex.EncodeToString(hash[:]), nil
	}
	taskID := "task-a"
	executor := imagegeneration.Executor(settings, resolver, runtime, save, func(context.Context) string { return taskID })
	ctx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, TenantID: "tenant-a", PrincipalID: "user-a", Principal: auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: "user-a"}, Realm: auth.RealmTenant, ClientSurface: auth.TenantConsoleSurface})
	payload, _ := json.Marshal(imagegeneration.Input{Prompt: "red product image"})
	ref, _, err := executor(ctx, payload, nil)
	if err != nil || len(aliases) != 1 || aliases[0] != "image-a" {
		t.Fatalf("first image generation: ref=%s aliases=%v err=%v", ref, aliases, err)
	}
	// The mock business tool accepts the generated attachment ID through the
	// same resource reference that a real attachment.bind call would consume.
	bind := func(resourceRef string) error {
		if len(resourceRef) < len("attachment:") || resourceRef[:len("attachment:")] != "attachment:" {
			return fmt.Errorf("invalid resource reference")
		}
		if len(images[resourceRef[len("attachment:"):]]) == 0 {
			return fmt.Errorf("attachment does not exist")
		}
		return nil
	}
	if err := bind(ref); err != nil {
		t.Fatal(err)
	}
	if replay, _, err := executor(ctx, payload, nil); err != nil || replay != ref || len(aliases) != 1 {
		t.Fatalf("retry charged or changed attachment: ref=%s replay=%s calls=%d err=%v", ref, replay, len(aliases), err)
	}
	store.alias = "image-b"
	settings.Invalidate("tenant-a", imagegeneration.SettingKey)
	taskID = "task-b"
	if _, _, err := executor(ctx, payload, nil); err != nil || len(aliases) != 2 || aliases[1] != "image-b" {
		t.Fatalf("new alias not applied: aliases=%v err=%v", aliases, err)
	}
	store.alias = ""
	settings.Invalidate("tenant-a", imagegeneration.SettingKey)
	taskID = "task-c"
	if _, _, err := executor(ctx, payload, nil); err == nil || len(aliases) != 2 {
		t.Fatalf("missing alias did not fail closed: aliases=%v err=%v", aliases, err)
	}
	store.alias = "image-a"
	settings.Invalidate("tenant-a", imagegeneration.SettingKey)
	attachmentID := ref[len("attachment:"):]
	resolved, err := resolver.Resolve(ctx, aimodelruntime.AssetResolveRequest{AttachmentID: attachmentID, Purpose: "model_input"})
	if err != nil {
		t.Fatal(err)
	}
	slot := imagegeneration.New(aitool.AsyncWait, settings, resolver, func(_ context.Context, scopeID, id, revision string) bool {
		return scopeID == "scope-a" && id == attachmentID && revision == resolved.Revision
	})
	input, _ := json.Marshal(imagegeneration.Input{Prompt: "variation", References: []imagegeneration.Reference{{AttachmentID: attachmentID, Revision: resolved.Revision}}})
	toolCtx := aitool.WithScopeID(ctx, "scope-a")
	result, err := slot.Execute(toolCtx, aitool.LoadedTool{}, input)
	if err != nil || result.Status != aitool.ResultStatusBackgroundTaskRequested {
		t.Fatalf("conversation reference rejected: %#v %v", result, err)
	}
	wrongRevision, _ := json.Marshal(imagegeneration.Input{Prompt: "variation", References: []imagegeneration.Reference{{AttachmentID: attachmentID, Revision: "stale"}}})
	result, err = slot.Execute(toolCtx, aitool.LoadedTool{}, wrongRevision)
	if err != nil || result.Status != aitool.ResultStatusFailed {
		t.Fatalf("stale reference accepted: %#v %v", result, err)
	}
}

func TestImageFailureSummaryGivesReferenceRecoveryGuidance(t *testing.T) {
	withRefs := imagegeneration.FailureSummary("capability_not_supported", 1)
	if !strings.Contains(withRefs, "参考图") || !strings.Contains(withRefs, "更换") {
		t.Fatalf("capability rejection with references must give recovery guidance: %s", withRefs)
	}
	noRefs := imagegeneration.FailureSummary("capability_not_supported", 0)
	if strings.Contains(noRefs, "去掉参考图") {
		t.Fatalf("text-only capability rejection must not advise dropping references: %s", noRefs)
	}
	if imagegeneration.FailureSummary("provider_unavailable", 0) == "Image generation failed" {
		t.Fatal("failure summary must not remain generic English")
	}
}
