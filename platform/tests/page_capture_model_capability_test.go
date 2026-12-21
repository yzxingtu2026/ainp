package tests

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/pagecapture"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/tooling"
)

func TestPageCaptureBuiltinProviderVisionIntersection(t *testing.T) {
	types := aimodel.NewProviderTypeRegistry()
	if err := aimodel.RegisterBuiltinProviderTypes(types); err != nil {
		t.Fatal(err)
	}
	vision := aimodel.Capabilities{InputModalities: []aimodel.Modality{aimodel.ModalityText, aimodel.ModalityImage}, OutputModalities: []aimodel.Modality{aimodel.ModalityText}, Features: []aimodel.Feature{aimodel.FeatureVision}}
	textOnly := aimodel.Capabilities{InputModalities: []aimodel.Modality{aimodel.ModalityText}, OutputModalities: []aimodel.Modality{aimodel.ModalityText}}
	for _, protocol := range []string{aimodel.ProtocolOpenAICompatible, aimodel.ProtocolOpenAI, aimodel.ProtocolAnthropic} {
		provider, ok := types.Get(protocol)
		if !ok || !aimodel.Satisfies(aimodel.Intersect(provider.Capabilities, vision), pagecapture.VisionModelRequirements()) {
			t.Fatalf("%s must preserve declared vision", protocol)
		}
		if aimodel.Satisfies(aimodel.Intersect(provider.Capabilities, textOnly), pagecapture.VisionModelRequirements()) {
			t.Fatalf("%s must not grant vision to a text-only deployment", protocol)
		}
	}
}

// Exercises the registered provider capabilities through Service.Resolve and
// both tool entry points. The deployment remains the final vision gate.
func TestPageCaptureCompatibleModelCapabilityProjectionPostgres(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	admin, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "ainp_capture_models_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	if err := admin.Exec(fmt.Sprintf(`CREATE SCHEMA %q`, schema)).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Exec(fmt.Sprintf(`DROP SCHEMA %q CASCADE`, schema)).Error })
	db, err := database.Open(dsn + " search_path=" + schema)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE tenants(id varchar(64) PRIMARY KEY)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO tenants(id) VALUES ('tenant-capture')`).Error; err != nil {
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
	models := ai.NewService(db, types, cipher)
	actor := &auth.Context{Authenticated: true, TenantID: "tenant-capture", PrincipalID: "user-capture", Principal: auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: "user-capture"}, ClientSurface: auth.TenantConsoleSurface, Audience: auth.TenantAudience, Realm: auth.RealmTenant, SessionID: "session-capture", AuthVersion: 1}
	ctx := auth.WithContext(context.Background(), actor)
	slot := pagecapture.New(models, nil)
	registry := aitool.NewRegistry()
	if err := registry.RegisterSlot(slot); err != nil {
		t.Fatal(err)
	}
	signer, err := aitool.NewHandleSigner("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	tools := ai.NewToolService(db, registry, signer, nil)
	vision := aimodel.Capabilities{InputModalities: []aimodel.Modality{aimodel.ModalityText, aimodel.ModalityImage}, OutputModalities: []aimodel.Modality{aimodel.ModalityText}, Features: []aimodel.Feature{aimodel.FeatureToolCalling, aimodel.FeatureVision}}
	textOnly := aimodel.Capabilities{InputModalities: []aimodel.Modality{aimodel.ModalityText}, OutputModalities: []aimodel.Modality{aimodel.ModalityText}, Features: []aimodel.Feature{aimodel.FeatureToolCalling}}
	for _, tc := range []struct {
		name, protocol string
		capabilities   aimodel.Capabilities
		visible        bool
	}{
		{"compatible_vision", aimodel.ProtocolOpenAICompatible, vision, true},
		{"compatible_text", aimodel.ProtocolOpenAICompatible, textOnly, false},
		{"openai_vision", aimodel.ProtocolOpenAI, vision, true},
		{"anthropic_vision", aimodel.ProtocolAnthropic, vision, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			providerValue, err := models.CreateProvider(ctx, ai.ProviderCreateRequest{Code: tc.name, Name: tc.name, Protocols: []string{tc.protocol}, Credential: "test-credential", Status: "enabled"})
			if err != nil {
				t.Fatal(err)
			}
			provider := providerValue.(ai.Provider)
			deploymentValue, err := models.CreateDeployment(ctx, ai.DeploymentCreateRequest{ProviderID: provider.ID, Code: tc.name, RemoteModelID: tc.name, DisplayName: tc.name, ModelType: aimodel.ModelTypeChat, Capabilities: tc.capabilities, Limits: aimodel.Limits{ContextWindow: 8192, MaxOutputTokens: 1024}, Status: "enabled"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := models.UpsertAlias(ctx, ai.AliasUpsertRequest{Code: tc.name, DeploymentID: deploymentValue.(ai.Deployment).ID}); err != nil {
				t.Fatal(err)
			}
			_, resolveErr := models.Resolve(ctx, tc.name, pagecapture.VisionModelRequirements())
			if (resolveErr == nil) != tc.visible {
				t.Fatalf("Resolve vision: visible=%v err=%v", tc.visible, resolveErr)
			}
			scope := tooling.ToolScope{ID: uuid.NewString(), TenantID: actor.TenantID, PrincipalID: actor.PrincipalID, PrincipalKind: string(auth.PrincipalKindAccount), ClientSurface: actor.ClientSurface, Audience: actor.Audience, Realm: string(actor.Realm), SessionID: actor.SessionID, AuthVersion: actor.AuthVersion, AllowedToolsJSON: json.RawMessage(`["builtin:page.capture"]`), LoadedToolsJSON: json.RawMessage(`[]`), ExpiresAt: time.Now().Add(time.Minute)}
			migrationDB, err := tenantdata.MigrationDB(db)
			if err != nil {
				t.Fatal(err)
			}
			if err := migrationDB.Create(&scope).Error; err != nil {
				t.Fatal(err)
			}
			modelCtx := aimodelruntime.WithModelAlias(ctx, tc.name)
			_, projected, err := tools.ProjectModelTools(modelCtx, scope.ID)
			if err != nil {
				t.Fatal(err)
			}
			projectionVisible := slices.ContainsFunc(projected, func(def aimodelruntime.ToolDefinition) bool { return def.Name == "builtin__page_capture" })
			if projectionVisible != tc.visible {
				t.Fatalf("page capture projection: got %v, want %v", projectionVisible, tc.visible)
			}
			found, err := tools.Search(modelCtx, tooling.ToolSearchRequest{ScopeID: scope.ID, Query: "查看当前页面"})
			if err != nil {
				t.Fatal(err)
			}
			searchVisible := slices.ContainsFunc(found.(tooling.ToolSearchResponse).Items, func(item aitool.Candidate) bool { return item.ID == pagecapture.ToolID })
			if searchVisible != tc.visible {
				t.Fatalf("page capture search: got %v, want %v", searchVisible, tc.visible)
			}
			if tc.visible {
				result, err := slot.Execute(aitool.WithScopeID(modelCtx, scope.ID), aitool.LoadedTool{}, json.RawMessage(`{}`))
				if err != nil || result.Status != aitool.ResultStatusClientFulfillmentRequired {
					t.Fatalf("page capture must request client fulfillment: result=%#v err=%v", result, err)
				}
			}
		})
	}
}
