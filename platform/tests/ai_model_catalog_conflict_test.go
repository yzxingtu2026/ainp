package tests

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/modelruntime"
)

func catalogConflictFixture(t *testing.T) (*modelruntime.Service, context.Context) {
	t.Helper()
	db := openOutboxTestDB(t)
	if err := db.Exec(`CREATE TABLE tenants(id varchar(64) PRIMARY KEY)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO tenants(id) VALUES ('conflict-tenant')`).Error; err != nil {
		t.Fatal(err)
	}
	if err := ai.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	types := aimodel.NewProviderTypeRegistry()
	if err := aimodel.RegisterBuiltinProviderTypes(types); err != nil {
		t.Fatal(err)
	}
	cipher, err := aimodel.NewAESGCMCredentialCipher(base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	if err != nil {
		t.Fatal(err)
	}
	catalog := ai.NewService(db, types, cipher)
	ctx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, TenantID: "conflict-tenant", PrincipalID: "conflict-user", Realm: auth.RealmTenant})
	return catalog, ctx
}

func assertAppError(t *testing.T, err error, code int, key, messagePart string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error with key %s", key)
	}
	appErr, ok := errs.AsAppError(err)
	if !ok || appErr.Code != code || appErr.MessageKey != key || !strings.Contains(appErr.Message, messagePart) {
		t.Fatalf("expected code=%d key=%s message containing %q, got %v", code, key, messagePart, err)
	}
}

func TestVideoFailureSummarySeparatesProtocolFromCapability(t *testing.T) {
	protocol := aimodelruntime.VideoFailureSummary("model_protocol_unsupported")
	capability := aimodelruntime.VideoFailureSummary("capability_not_supported")
	if protocol == capability {
		t.Fatal("protocol unsupported must not reuse the capability guidance")
	}
	if !strings.Contains(protocol, "供应商") || !strings.Contains(protocol, "ark_video") || !strings.Contains(protocol, "dashscope_video") {
		t.Fatalf("protocol guidance must name the video provider types, got %q", protocol)
	}
	if !strings.Contains(capability, "参数或参考帧") {
		t.Fatalf("capability guidance must keep parameter/retry advice, got %q", capability)
	}
}

func TestProviderAndDeploymentCodeConflictMessagesPostgres(t *testing.T) {
	catalog, ctx := catalogConflictFixture(t)
	if _, err := catalog.CreateProvider(ctx, ai.ProviderCreateRequest{Code: "ark", Name: "兼容协议", Protocols: []string{aimodel.ProtocolOpenAICompatible}, BaseURL: "https://ark.cn-beijing.volces.com/api/v3", Credential: "fixture-secret", Status: "enabled"}); err != nil {
		t.Fatal(err)
	}
	_, err := catalog.CreateProvider(ctx, ai.ProviderCreateRequest{Code: "ark", Name: "重复代码", Protocols: []string{aimodel.ProtocolArkVideo}, BaseURL: "https://ark.cn-beijing.volces.com/api/v3", Credential: "fixture-secret", Status: "enabled"})
	assertAppError(t, err, errs.CodeConflict, "ai.provider.code_conflict", "供应商代码")

	created, err := catalog.CreateProvider(ctx, ai.ProviderCreateRequest{Code: "ark-video", Name: "Ark video", Protocols: []string{aimodel.ProtocolArkVideo}, BaseURL: "https://ark.cn-beijing.volces.com/api/v3", Credential: "fixture-secret", Status: "enabled"})
	if err != nil {
		t.Fatal(err)
	}
	provider := created.(modelruntime.Provider)
	videoCapabilities := aimodel.Capabilities{InputModalities: []aimodel.Modality{aimodel.ModalityText, aimodel.ModalityImage}, OutputModalities: []aimodel.Modality{aimodel.ModalityVideo}, Features: []aimodel.Feature{aimodel.FeatureVideoGeneration}}
	if _, err := catalog.CreateDeployment(ctx, ai.DeploymentCreateRequest{ProviderID: provider.ID, Code: "seedance", RemoteModelID: "doubao-seedance-2-5-flash-261115", DisplayName: "Seedance", ModelType: aimodel.ModelTypeVideo, Status: "enabled", Capabilities: videoCapabilities}); err != nil {
		t.Fatal(err)
	}
	_, err = catalog.CreateDeployment(ctx, ai.DeploymentCreateRequest{ProviderID: provider.ID, Code: "seedance", RemoteModelID: "doubao-seedance-2-5-261000", DisplayName: "重复代码", ModelType: aimodel.ModelTypeVideo, Status: "enabled", Capabilities: videoCapabilities})
	assertAppError(t, err, errs.CodeConflict, "ai.deployment.code_conflict", "模型代码")
	_, err = catalog.CreateDeployment(ctx, ai.DeploymentCreateRequest{ProviderID: provider.ID, Code: "seedance-other", RemoteModelID: "doubao-seedance-2-5-flash-261115", DisplayName: "重复远端 ID", ModelType: aimodel.ModelTypeVideo, Status: "enabled", Capabilities: videoCapabilities})
	assertAppError(t, err, errs.CodeConflict, "ai.deployment.code_conflict", "远端模型 ID")
}

func TestVideoDeploymentRejectsCompatibleProtocolPostgres(t *testing.T) {
	types := aimodel.NewProviderTypeRegistry()
	if err := aimodel.RegisterBuiltinProviderTypes(types); err != nil {
		t.Fatal(err)
	}
	compatible, ok := types.Get(aimodel.ProtocolOpenAICompatible)
	if !ok {
		t.Fatal("compatible provider type missing")
	}
	for _, feature := range compatible.Capabilities.Features {
		if feature == aimodel.FeatureVideoGeneration {
			t.Fatal("openai_compatible must not declare video generation without a video adapter")
		}
	}
	for _, modality := range compatible.Capabilities.OutputModalities {
		if modality == aimodel.ModalityVideo {
			t.Fatal("openai_compatible must not declare video output without a video adapter")
		}
	}

	catalog, ctx := catalogConflictFixture(t)
	created, err := catalog.CreateProvider(ctx, ai.ProviderCreateRequest{Code: "compat", Name: "兼容协议", Protocols: []string{aimodel.ProtocolOpenAICompatible}, BaseURL: "https://ark.cn-beijing.volces.com/api/v3", Credential: "fixture-secret", Status: "enabled"})
	if err != nil {
		t.Fatal(err)
	}
	provider := created.(modelruntime.Provider)
	videoCapabilities := aimodel.Capabilities{InputModalities: []aimodel.Modality{aimodel.ModalityText, aimodel.ModalityImage}, OutputModalities: []aimodel.Modality{aimodel.ModalityVideo}, Features: []aimodel.Feature{aimodel.FeatureVideoGeneration}}
	_, err = catalog.CreateDeployment(ctx, ai.DeploymentCreateRequest{ProviderID: provider.ID, Code: "seedance", RemoteModelID: "doubao-seedance-2-5-flash-261115", DisplayName: "Seedance", ModelType: aimodel.ModelTypeVideo, Status: "enabled", Capabilities: videoCapabilities})
	assertAppError(t, err, errs.CodeValidation, "ai.deployment.video_protocol_required", "ark_video")
}
