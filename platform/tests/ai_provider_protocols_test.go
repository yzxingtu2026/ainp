package tests

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/response"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/migrations"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/modelruntime"
	"gorm.io/gorm"
)

func protocolRegistry(t *testing.T) *aimodel.ProviderTypeRegistry {
	t.Helper()
	r := aimodel.NewProviderTypeRegistry()
	if err := aimodel.RegisterBuiltinProviderTypes(r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestProviderProtocolSelection(t *testing.T) {
	r := protocolRegistry(t)
	all := []string{"openai", "anthropic", "ark_video", "openrouter_image", "openai_compatible", "dashscope_video"}
	for _, tc := range []struct {
		kind           aimodel.ModelType
		protocols      []string
		explicit, want string
		wantErr        error
	}{
		{"chat", all, "", "openai_compatible", nil},
		{"chat", all, "anthropic", "anthropic", nil},
		{"embedding", all, "", "openai_compatible", nil},
		{"embedding", all, "openai", "openai", nil},
		{"image", all, "", "openai_compatible", nil},
		{"image", all, "openrouter_image", "openrouter_image", nil},
		{"video", all, "", "", aimodel.ErrProtocolAmbiguous},
		{"video", all, "ark_video", "ark_video", nil},
		{"video", []string{"dashscope_video", "openai_compatible"}, "", "dashscope_video", nil},
		{"chat", []string{"openai", "anthropic"}, "", "", aimodel.ErrProtocolAmbiguous},
		{"chat", []string{"openai"}, "openai_compatible", "", aimodel.ErrProtocolUnavailable},
		{"video", []string{"openai"}, "", "", aimodel.ErrProtocolUnavailable},
		{"image", all, "anthropic", "", aimodel.ErrProtocolUnavailable},
		{"embedding", all, "anthropic", "", aimodel.ErrProtocolUnavailable},
		{"chat", all, "unknown", "", aimodel.ErrProtocolUnavailable},
	} {
		pt, err := r.DeploymentProtocol(tc.protocols, tc.kind, tc.explicit, true)
		if !errors.Is(err, tc.wantErr) || pt.Protocol != tc.want {
			t.Errorf("%s on %v explicit %q: got %q %v", tc.kind, tc.protocols, tc.explicit, pt.Protocol, err)
		}
	}
	if pt, err := r.DeploymentProtocol([]string{"anthropic"}, "embedding", "", false); err != nil || pt.Protocol != "anthropic" {
		t.Fatal("disabled Anthropic catalog entries should be editable")
	}
	video, _ := r.Get(aimodel.ProtocolArkVideo)
	video.Protocol = "future_video"
	if err := r.Register(video); err != nil {
		t.Fatal(err)
	}
	if pt, err := r.DeploymentProtocol([]string{"future_video", "openai"}, "video", "", true); err != nil || pt.Protocol != "future_video" {
		t.Fatal("new protocol was not classified by its capability declaration")
	}
	for _, tc := range []struct {
		protocols      []string
		explicit, want string
		wantErr        error
	}{
		{all, "", "openai_compatible", nil},
		{all, "anthropic", "anthropic", nil},
		{all, "ark_video", "", aimodel.ErrProtocolUnavailable},
		{[]string{"ark_video", "openrouter_image"}, "", "openrouter_image", nil},
		{[]string{"openai", "anthropic"}, "", "", aimodel.ErrProtocolAmbiguous},
		{[]string{"openai"}, "openai_compatible", "", aimodel.ErrProtocolUnavailable},
	} {
		pt, err := r.DiscoveryProtocol(tc.protocols, tc.explicit)
		if !errors.Is(err, tc.wantErr) || pt.Protocol != tc.want {
			t.Errorf("discovery %v %q: %q %v", tc.protocols, tc.explicit, pt.Protocol, err)
		}
	}
}

func TestProviderProtocolValidationAndLocalizedConflicts(t *testing.T) {
	svc := modelruntime.NewService(nil, protocolRegistry(t), nil)
	ctx := auth.WithContext(t.Context(), &auth.Context{Authenticated: true, TenantID: "tenant-a", Realm: auth.RealmTenant})
	for _, bad := range [][]string{nil, {}, {""}, {"openai", "unknown"}} {
		_, err := svc.CreateProvider(ctx, modelruntime.ProviderCreateRequest{Code: "provider", Protocols: bad})
		assertAppError(t, err, errs.CodeValidation, "ai.provider.invalid_protocols", "")
		_, err = svc.UpdateProvider(ctx, modelruntime.ProviderUpdateRequest{Protocols: bad})
		assertAppError(t, err, errs.CodeValidation, "ai.provider.invalid_protocols", "")
	}
	_, err := svc.CreateProvider(ctx, modelruntime.ProviderCreateRequest{Code: "provider", Protocols: []string{"openai"}, Config: map[string]any{"models_path": "/models"}})
	assertAppError(t, err, errs.CodeValidation, "ai.provider.invalid_config", "")
	if err := i18n.LoadDir("../i18n"); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx)
	response.Fail(c, errs.WithPublicCodes(errs.NewKey(errs.CodeConflict, "ai.provider.protocol_in_use", "conflict"), []string{"live-model", "disabled-model"}))
	var body response.Envelope
	if json.Unmarshal(rec.Body.Bytes(), &body) != nil || body.Code != errs.CodeConflict || !strings.Contains(body.Message, "live-model, disabled-model") || body.MessageKey != "ai.provider.protocol_in_use" {
		t.Fatalf("localized conflict lost deployment references: %s", rec.Body.String())
	}
}

func TestProviderProtocolLifecyclePostgres(t *testing.T) {
	svc, ctx := catalogConflictFixture(t)
	config := map[string]any{"models_path": "/models", "video_profile": "ark", "video_model_family": "seedance"}
	v, err := svc.CreateProvider(ctx, modelruntime.ProviderCreateRequest{Code: "multi", Name: "Multi", Credential: "fixture", Protocols: []string{"openai", "ark_video", "openai_compatible", "openai"}, Config: config})
	if err != nil {
		t.Fatal(err)
	}
	p := v.(modelruntime.Provider)
	id := modelruntime.IDRequest{ID: p.ID}
	if !slices.Equal(p.Protocols, []string{"openai", "ark_video", "openai_compatible"}) {
		t.Fatal(p.Protocols)
	}
	wire, _ := json.Marshal(p)
	if strings.Contains(string(wire), `"protocol":`) || !strings.Contains(string(wire), `"protocols":[`) || strings.Contains(string(wire), "fixture") {
		t.Fatal("unsafe or stale provider projection")
	}
	_, err = svc.DeleteProvider(ctx, id)
	assertAppError(t, err, errs.CodeConflict, "ai.provider.disable_first", "")
	edit := modelruntime.ProviderUpdateRequest{ID: p.ID, Revision: p.Revision, Name: "Edited", Protocols: []string{"openai", "openai_compatible", "openrouter_image", "openai"}, Config: config}
	_, err = svc.UpdateProvider(ctx, edit)
	assertAppError(t, err, errs.CodeValidation, "ai.provider.invalid_config", "")
	edit.Config = map[string]any{"models_path": "/models"}
	v, err = svc.UpdateProvider(ctx, edit)
	if err != nil {
		t.Fatal(err)
	}
	updated := v.(modelruntime.Provider)
	if !slices.Equal(updated.Protocols, edit.Protocols[:3]) || !updated.CredentialConfigured || updated.CredentialCiphertext != p.CredentialCiphertext || updated.Revision != p.Revision+1 {
		t.Fatal("edit lost protocol, credential or revision")
	}
	_, err = svc.UpdateProvider(ctx, edit)
	assertAppError(t, err, errs.CodeRevisionConflict, "common.revision_conflict", "")
	edit.Revision = updated.Revision
	req := modelruntime.DeploymentCreateRequest{ProviderID: p.ID, Code: "live", RemoteModelID: "live", DisplayName: "Live", ModelType: "chat", Limits: aimodel.Limits{ContextWindow: 8192, MaxOutputTokens: 1024}}
	v, err = svc.CreateDeployment(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	live := v.(modelruntime.Deployment)
	if live.Protocol != "openai_compatible" {
		t.Fatal("incorrect inferred pin", live.Protocol)
	}
	req.Status, req.Code, req.RemoteModelID = "disabled", "pending", "pending"
	invalid := req
	invalid.Code, invalid.RemoteModelID, invalid.Protocol = "bad-import", "bad-import", "ark_video"
	_, err = svc.ImportDeployments(ctx, modelruntime.ImportRequest{Items: []modelruntime.DeploymentCreateRequest{req, invalid}})
	assertAppError(t, err, errs.CodeValidation, "ai.deployment.invalid_protocol", "openai")
	// Reusing the first code also proves the failed batch was rolled back.
	v, err = svc.ImportDeployments(ctx, modelruntime.ImportRequest{Items: []modelruntime.DeploymentCreateRequest{req}})
	if err != nil {
		t.Fatal(err)
	}
	pending := v.([]modelruntime.Deployment)[0]
	if pending.Protocol != live.Protocol {
		t.Fatal("import omitted pin")
	}
	edit.Protocols, edit.Config = []string{"openai"}, nil
	_, err = svc.UpdateProvider(ctx, edit)
	assertAppError(t, err, errs.CodeConflict, "ai.provider.protocol_in_use", "live, pending")
	change := modelruntime.DeploymentUpdateRequest{ID: live.ID, DisplayName: live.DisplayName, ModelType: "chat", Limits: req.Limits, Protocol: "openrouter_image"}
	_, err = svc.UpdateDeployment(ctx, change)
	assertAppError(t, err, errs.CodeValidation, "ai.deployment.invalid_protocol", "openai_compatible")
	change.ModelType = "image"
	change.Capabilities = aimodel.Capabilities{InputModalities: []aimodel.Modality{"text"}, OutputModalities: []aimodel.Modality{"image"}, Features: []aimodel.Feature{"image_generation"}}
	_, err = svc.UpdateDeployment(ctx, change)
	assertAppError(t, err, errs.CodeValidation, "ai.deployment.image_parameters_required", "")
	change.Protocol = "openai"
	if _, err = svc.UpdateDeployment(ctx, change); err != nil {
		t.Fatal(err)
	}
	change.Protocol = ""
	v, err = svc.UpdateDeployment(ctx, change)
	if err != nil || v.(modelruntime.Deployment).Protocol != "openai" {
		t.Fatal("omitted protocol must preserve the pin", err)
	}
	_, err = svc.UpdateProvider(ctx, edit)
	assertAppError(t, err, errs.CodeConflict, "ai.provider.protocol_in_use", "(pending)")
	if _, err = svc.DeleteDeployment(ctx, modelruntime.IDRequest{ID: pending.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err = svc.UpdateProvider(ctx, edit); err != nil {
		t.Fatal(err)
	}
	_, err = svc.CreateDeployment(ctx, modelruntime.DeploymentCreateRequest{ProviderID: p.ID, Code: "video", ModelType: "video"})
	assertAppError(t, err, errs.CodeValidation, "ai.deployment.video_protocol_required", "(openai)")
	if _, err = svc.UpdateProviderStatus(ctx, modelruntime.StatusRequest{ID: p.ID, Status: "disabled"}); err != nil {
		t.Fatal(err)
	}
	_, err = svc.DeleteProvider(ctx, id)
	assertAppError(t, err, errs.CodeConflict, "ai.provider.clear_deployments", "")
	if _, err = svc.DeleteDeployment(ctx, modelruntime.IDRequest{ID: live.ID}); err != nil {
		t.Fatal(err)
	}
	other := auth.WithContext(t.Context(), &auth.Context{Authenticated: true, TenantID: "other", Realm: auth.RealmTenant})
	_, err = svc.DeleteProvider(other, id)
	assertAppError(t, err, errs.CodeNotFound, "common.not_found", "")
	if _, err = svc.DeleteProvider(ctx, id); err != nil {
		t.Fatal(err)
	}
	if ac := auth.MustFromContext(ctx); ac.AuditResourceType != "ai_provider" || ac.AuditResourceID != p.ID {
		t.Fatal("missing deletion audit resource")
	}
	_, err = svc.GetProvider(ctx, id)
	assertAppError(t, err, errs.CodeNotFound, "common.not_found", "")
}

func TestProviderDeleteMetadataPostgres(t *testing.T) {
	a, ok := openRegisteredTestHost(t).App.Actions.Get(ai.ActionProviderDelete)
	if !ok || a.Meta.AI == nil || a.Meta.AI.ExposeTool || a.Meta.AI.ExclusionReason != action.AIExcludeSensitiveCredential || a.Meta.AI.SideEffect != "destructive" || a.Meta.Audit == nil || !*a.Meta.Audit || a.Meta.AccessMode() != action.AccessPermission || a.Meta.HTTP.Path != "/api/v1/ai/providers/delete" {
		t.Fatal("provider deletion must be audited, permission restricted and excluded from AI")
	}
}

func protocolFixture(t *testing.T) (*gorm.DB, *modelruntime.Service, aimodel.CredentialCipher, context.Context) {
	t.Helper()
	db := openOutboxTestDB(t)
	if err := db.Exec("CREATE TABLE tenants(id varchar(64) PRIMARY KEY); INSERT INTO tenants VALUES ('tenant-a')").Error; err != nil {
		t.Fatal(err)
	}
	cipher, err := aimodel.NewAESGCMCredentialCipher(base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	if err != nil {
		t.Fatal(err)
	}
	ctx := auth.WithContext(t.Context(), &auth.Context{Authenticated: true, TenantID: "tenant-a", PrincipalID: "user-a", Realm: auth.RealmTenant})
	return db, modelruntime.NewService(db, protocolRegistry(t), cipher), cipher, ctx
}

func TestProviderProtocolMigrationPostgres(t *testing.T) {
	db, svc, cipher, ctx := protocolFixture(t)
	applyTestMigration(t, db, "0013_ai_model_governance.sql")
	sealed, err := cipher.Encrypt(ctx, "fixture", []byte("ai-provider:tenant-a:p"))
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Exec(`INSERT INTO ai_providers(id,tenant_id,code,name,protocol,credential_ciphertext)
		VALUES ('p','tenant-a','legacy','Legacy','openai',?)`, sealed).Error; err != nil {
		t.Fatal(err)
	}
	if err = db.Exec(`INSERT INTO ai_model_deployments(id,tenant_id,provider_id,code,remote_model_id,display_name,model_type,capabilities_json,limits_json)
		VALUES ('d','tenant-a','p','chat','legacy-remote','Chat','chat','{"input_modalities":["text"],"output_modalities":["text"],"features":["streaming"]}','{"context_window":8192,"max_output_tokens":1024}');
		INSERT INTO ai_model_aliases(id,tenant_id,code,deployment_id) VALUES ('a','tenant-a','legacy-chat','d')`).Error; err != nil {
		t.Fatal(err)
	}
	up, err := migrations.Find(114)
	if err != nil {
		t.Fatal(err)
	}
	down, err := os.ReadFile("../migrations/down/0114_provider_protocols.sql")
	if err != nil {
		t.Fatal(err)
	}
	apply := func(sql string) error {
		return db.Transaction(func(tx *gorm.DB) error { return tx.Exec(sql).Error })
	}
	for cycle := 0; cycle < 2; cycle++ {
		if err = apply(up.SQL); err != nil {
			t.Fatal(err)
		}
		if db.Migrator().HasColumn("ai_providers", "protocol") {
			t.Fatal("legacy provider column retained")
		}
		v, err := svc.GetProvider(ctx, modelruntime.IDRequest{ID: "p"})
		if err != nil || !slices.Equal(v.(modelruntime.Provider).Protocols, []string{"openai"}) {
			t.Fatal("provider backfill failed", err)
		}
		m, err := svc.Resolve(ctx, "legacy-chat", aimodel.CapabilityRequirements{ModelType: "chat", Features: []aimodel.Feature{"streaming"}})
		if err != nil || m.Protocol != "openai" || m.ProviderID != "p" || m.DeploymentID != "d" || m.RemoteModelID != "legacy-remote" || m.Limits.ContextWindow != 8192 || m.Credential != "fixture" {
			t.Fatal("legacy alias resolution changed", err)
		}
		if cycle == 0 {
			if err = apply(string(down)); err != nil {
				t.Fatal(err)
			}
			if db.Migrator().HasColumn("ai_model_deployments", "protocol") || db.Migrator().HasColumn("ai_providers", "protocols_json") {
				t.Fatal("rollback left new columns")
			}
		}
	}
	for _, invalid := range []string{`[]`, `[123]`, `[""]`, `null`, `{}`} {
		if err := db.Exec("UPDATE ai_providers SET protocols_json=?::jsonb WHERE id='p'", invalid).Error; err == nil {
			t.Fatal("invalid protocols accepted", invalid)
		}
	}
	if _, err = svc.UpdateProvider(ctx, modelruntime.ProviderUpdateRequest{ID: "p", Name: "Multi", Protocols: []string{"openai_compatible", "openai"}}); err != nil {
		t.Fatal(err)
	}
	if err = apply(string(down)); err == nil || !strings.Contains(err.Error(), "0114 rollback") {
		t.Fatal("lossy rollback was not refused", err)
	}
	m, err := svc.Resolve(ctx, "legacy-chat", aimodel.CapabilityRequirements{ModelType: "chat"})
	if err != nil || m.Protocol != "openai" {
		t.Fatal("a provider edit changed a legacy pin", err)
	}
}

func TestProviderProtocolDiscoveryPostgres(t *testing.T) {
	svc, ctx := catalogConflictFixture(t)
	v, err := svc.CreateProvider(ctx, modelruntime.ProviderCreateRequest{Code: "discovery", Name: "Discovery", Credential: "fixture", BaseURL: "https://8.8.8.8/v1", Protocols: []string{"anthropic", "openai_compatible", "ark_video"}})
	if err != nil {
		t.Fatal(err)
	}
	req := modelruntime.DiscoverRequest{ProviderID: v.(modelruntime.Provider).ID, Cursor: "page"}
	// Intercept both model discovery and the public metadata lookups. No live requests.
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	var routes []string
	http.DefaultTransport = discoveryTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "8.8.8.8" {
			switch {
			case r.Header.Get("Authorization") == "Bearer fixture" && r.URL.Query().Get("after") == "page":
				routes = append(routes, "compatible")
			case r.Header.Get("x-api-key") == "fixture" && r.URL.Query().Get("after_id") == "page":
				routes = append(routes, "anthropic")
			default:
				t.Error("incorrect discovery authentication or cursor")
			}
		}
		return discoveryResponse(200, `{"data":[]}`), nil
	})
	for _, protocol := range []string{"", "anthropic"} {
		req.Protocol = protocol
		if _, err = svc.Discover(ctx, req); err != nil {
			t.Fatal(err)
		}
	}
	for _, protocol := range []string{"ark_video", "openai"} {
		req.Protocol = protocol
		_, err = svc.Discover(ctx, req)
		assertAppError(t, err, errs.CodeValidation, "ai.provider_discovery.unsupported", "")
	}
	if !slices.Equal(routes, []string{"compatible", "anthropic"}) {
		t.Fatal(routes)
	}
}

func TestProviderProtocolInvocationRoutingPostgres(t *testing.T) {
	db, svc, _, ctx := protocolFixture(t)
	if err := ai.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	defs := outbox.NewDefinitionRegistry()
	if err := defs.Register(outbox.Definition{EventType: modelruntime.InvocationFinishedEvent, SchemaVersion: 1}); err != nil {
		t.Fatal(err)
	}
	inv := modelruntime.NewInvocationService(db, svc, outbox.NewWriter(defs))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("chat routed to %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chat-1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()
	v, err := svc.CreateProvider(ctx, modelruntime.ProviderCreateRequest{Code: "shared", Name: "Shared", Credential: "fixture", Protocols: []string{"openai", "ark_video", "openai_compatible", "dashscope_video"}})
	if err != nil {
		t.Fatal(err)
	}
	p := v.(modelruntime.Provider)
	// Only the isolated fixture uses a loopback HTTP server.
	if err := tenant.GuardedDB(db).WithContext(ctx).Model(&modelruntime.Provider{}).Where("id=?", p.ID).Update("base_url", server.URL).Error; err != nil {
		t.Fatal(err)
	}
	add := func(alias, protocol string, req aimodel.CapabilityRequirements, limits aimodel.Limits) {
		t.Helper()
		v, err := svc.CreateDeployment(ctx, modelruntime.DeploymentCreateRequest{ProviderID: p.ID, Code: alias, RemoteModelID: alias, DisplayName: alias, Protocol: protocol, ModelType: req.ModelType, Limits: limits, Capabilities: aimodel.Capabilities{InputModalities: req.InputModalities, OutputModalities: req.OutputModalities, Features: req.Features}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = svc.UpsertAlias(ctx, modelruntime.AliasUpsertRequest{Code: alias, DeploymentID: v.(modelruntime.Deployment).ID}); err != nil {
			t.Fatal(err)
		}
	}
	add("tenant-chat", "", aimodel.CapabilityRequirements{ModelType: "chat", InputModalities: []aimodel.Modality{"text"}, OutputModalities: []aimodel.Modality{"text"}, Features: []aimodel.Feature{"streaming", "tool_calling", "reasoning"}}, aimodel.Limits{ContextWindow: 8192, MaxOutputTokens: 2048})
	add("embed", "openai", aimodel.EmbeddingRequirements(), aimodel.Limits{Dimensions: 8})
	add("official", "openai", aimodel.ImageRequirements(true), aimodel.Limits{})
	add("edit", "", aimodel.ImageRequirements(true), aimodel.Limits{})
	add("movie", "ark_video", aimodel.VideoRequirements(false), aimodel.Limits{})
	if models, err := svc.ListAvailableChatModels(ctx, struct{}{}); err != nil || len(models.([]modelruntime.AvailableChatModel)) != 1 || !slices.Contains(models.([]modelruntime.AvailableChatModel)[0].AvailableEfforts, "off") {
		t.Fatal("chat effort projection used wrong protocol", err)
	}
	chat, err := inv.Generate(ctx, einoTestRequest())
	if err != nil || len(chat.(aimodelruntime.GenerateResponse).Output) == 0 || chat.(aimodelruntime.GenerateResponse).Output[0].Text != "hello" {
		t.Fatal("compatible chat failed", err)
	}
	embeddings := aimodelruntime.NewEmbeddingAdapterRegistry()
	if err := embeddings.Register("openai", aimodelruntime.NewFakeEmbeddingAdapter(8)); err != nil {
		t.Fatal(err)
	}
	inv.SetEmbeddingAdapters(embeddings)
	embed, err := inv.Embed(ctx, aimodelruntime.EmbeddingRequest{ModelAlias: "embed", Purpose: aimodelruntime.EmbeddingPurposeKnowledgeQuery, Inputs: []aimodelruntime.EmbeddingItem{{ID: "item", Text: "fixture"}}})
	if err != nil || embed.Model.Protocol != "openai" || embed.Dimensions != 8 {
		t.Fatal("embedding did not use override", err)
	}
	calls := 0
	client := imageHTTPClient(func(r *http.Request) (*http.Response, error) {
		calls++
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil || body["image"] == nil || body["model"] != "edit" {
			t.Error("missing compatible image reference")
		}
		return videoJSONResponse(r, `{"data":[{"b64_json":"`+base64.StdEncoding.EncodeToString(testPNG)+`"}]}`), nil
	})
	images := aimodelruntime.NewImageAdapterRegistry()
	if err := images.Register("openai", aimodelruntime.NewOpenAIImageAdapter(client)); err != nil {
		t.Fatal(err)
	}
	if err := images.Register("openai_compatible", aimodelruntime.NewOpenAICompatibleImageAdapter(client)); err != nil {
		t.Fatal(err)
	}
	inv.SetImageAdapters(images)
	img := aimodelruntime.ImageGenerateRequest{ModelAlias: "official", Prompt: "fixture", N: 1, References: []aimodelruntime.ImageReference{{MediaType: "image/png", Data: testPNG}}}
	_, err = inv.GenerateImage(ctx, img)
	var runtimeErr *aimodelruntime.RuntimeError
	if !errors.As(err, &runtimeErr) || runtimeErr.Category != aimodelruntime.ErrorCapabilityNotSupported || calls != 0 {
		t.Fatal("official adapter must reject references before sending", err)
	}
	img.ModelAlias = "edit"
	if result, err := inv.GenerateImage(ctx, img); err != nil || len(result.Images) != 1 || calls != 1 {
		t.Fatal("compatible image failed", err)
	}
	videos := aimodelruntime.NewVideoAdapterRegistry()
	fake := &aimodelruntime.FakeVideoAdapter{Response: &aimodelruntime.VideoGenerateResponse{Data: []byte("video"), MediaType: "video/mp4"}}
	if err := videos.Register("ark_video", fake); err != nil {
		t.Fatal(err)
	}
	inv.SetVideoAdapters(videos)
	_, err = aimodelruntime.RunVideoTask(ctx, modelruntime.VideoRuntime{Invocations: inv}, aimodelruntime.VideoGenerateRequest{ModelAlias: "movie", Prompt: "fixture"}, time.Minute, time.Millisecond)
	if err != nil || len(fake.Submissions) != 1 || fake.Submissions[0].Model.Protocol != "ark_video" || fake.FetchCalls != 1 {
		t.Fatal("video override failed", err)
	}
}

func TestProviderProtocolConcurrentRemovalPostgres(t *testing.T) {
	svc, ctx := catalogConflictFixture(t)
	v, err := svc.CreateProvider(ctx, modelruntime.ProviderCreateRequest{
		Code: "race", Name: "Race", Credential: "fixture", Protocols: []string{"openai", "openai_compatible"},
	})
	if err != nil {
		t.Fatal(err)
	}
	p := v.(modelruntime.Provider)
	// Use separate request audit contexts on the same tenant.
	start := make(chan struct{})
	created := make(chan error, 1)
	go func() {
		other := auth.WithContext(t.Context(), &auth.Context{Authenticated: true, TenantID: p.TenantID, PrincipalID: "other", Realm: auth.RealmTenant})
		<-start
		_, err := svc.CreateDeployment(other, modelruntime.DeploymentCreateRequest{
			ProviderID: p.ID, Protocol: "openai", Code: "concurrent", RemoteModelID: "concurrent", DisplayName: "Concurrent", ModelType: "chat", Status: "disabled",
		})
		created <- err
	}()
	close(start)
	_, removed := svc.UpdateProvider(ctx, modelruntime.ProviderUpdateRequest{ID: p.ID, Name: p.Name, Protocols: []string{"openai_compatible"}})
	if err := <-created; err == nil {
		assertAppError(t, removed, errs.CodeConflict, "ai.provider.protocol_in_use", "concurrent")
	} else {
		if removed != nil {
			t.Fatal("both operations failed", removed, err)
		}
		assertAppError(t, err, errs.CodeValidation, "ai.deployment.invalid_protocol", "openai_compatible")
	}
}
