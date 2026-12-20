package downstream_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"example.com/ainp-downstream/composition"
	"example.com/ainp-downstream/modules/orders"
	"example.com/ainp-downstream/modules/orders/catalog"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aiagent"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/attachment"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/config"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/httpserver"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/pagecontext"
	"github.com/yzxingtu2026/ainp/platform/framework/platformresource"
	"github.com/yzxingtu2026/ainp/platform/framework/prompt"
	"github.com/yzxingtu2026/ainp/platform/host"
	"gorm.io/gorm"
)

func TestOneModuleDeclarationBuildsAPIAndWorkerCompositions(t *testing.T) {
	api, err := host.New(host.WithModules(composition.Modules...))
	if err != nil {
		t.Fatal(err)
	}
	worker, err := host.New(host.WithModules(composition.Modules...))
	if err != nil {
		t.Fatal(err)
	}
	if api.DemoEnabled() || worker.DemoEnabled() {
		t.Fatal("production downstream compositions must exclude Demo by default")
	}

	showcase, err := host.New(host.WithModules(composition.Modules...), host.WithDemo())
	if err != nil {
		t.Fatal(err)
	}
	if !showcase.DemoEnabled() {
		t.Fatal("downstream showcase must opt in to Demo explicitly")
	}
}

func TestDownstreamHostLoadsEmbeddedRuntimeAssetsFromArbitraryWorkingDirectory(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	root, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "ainp_downstream_assets_" + uuid.NewString()[:8]
	if err := root.Exec(fmt.Sprintf(`CREATE SCHEMA %q`, schema)).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Exec(fmt.Sprintf(`DROP SCHEMA %q CASCADE`, schema)).Error })

	previousDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(previousDir) })

	disabled := false
	cfg := &config.Config{
		Database: config.DatabaseConfig{DSN: dsn + " search_path=" + schema},
		Auth: config.AuthConfig{
			JWT:        config.JWTConfig{Secret: "downstream-assets-test", Issuer: "ainp-test", TTL: "15m"},
			RefreshTTL: "720h",
		},
		AI:      config.AIConfig{CredentialEncryptionKey: "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="},
		Storage: config.StorageConfig{Provider: "local", Local: config.StorageLocalConfig{RootDir: t.TempDir()}},
		Outbox:  config.OutboxConfig{Enabled: &disabled},
		Jobs:    config.JobsConfig{Enabled: &disabled},
	}
	platform, err := host.OpenInstalled(context.Background(), cfg, host.WithModules(composition.Modules...))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		platform.App.Outbox = nil
		_ = platform.Close()
	})
	routes := platform.App.Actions.HTTPRoutes()
	for _, want := range []string{"/api/v1/customer/auth/authenticate", "/api/v1/customer/auth/refresh", "/api/v1/customer/auth/logout", "/api/v1/customer/auth/sessions", "/api/v1/customer/auth/websocket-grants"} {
		found := false
		for _, route := range routes {
			if route.HTTP != nil && route.HTTP.Path == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("custom client surface auth route missing: %s", want)
		}
	}
	if target, ok := platform.App.WebSocketHandshakeTargets.ResolvePath("/api/v1/customer/events"); !ok || target.ID != "orders.customer-events" || platform.App.WebSocketHandshakeGrants == nil {
		t.Fatalf("websocket handshake composition is incomplete: target=%#v service=%T", target, platform.App.WebSocketHandshakeGrants)
	}
	sessionAction, ok := platform.App.Actions.Get("system.auth_session_list")
	if !ok || !slices.Contains(sessionAction.Meta.PrincipalKinds, "example.customer") || !slices.Contains(sessionAction.Meta.ClientSurfaces, "example.customer-client") {
		t.Fatalf("session action does not include downstream principal surface: %#v", sessionAction.Meta)
	}
	engine := httpserver.New(httpserver.Options{Mode: "test", Installed: &platform.App.Installed, Tokens: platform.App.Tokens, Authorization: platform.App.Authorization, ClientSurfaces: platform.App.ClientSurfaces, Actions: platform.App.Actions, Menus: platform.App.Menus, CodeSets: platform.App.CodeSets, DB: platform.DB, OnHTTP: platform.App.OnHTTP})
	authBody := []byte(`{"method":"example-sso","client":"example.customer-client","credentials":{}}`)
	missingOrigin := httptest.NewRequest(http.MethodPost, "/api/v1/customer/auth/authenticate", bytes.NewReader(authBody))
	missingOrigin.Header.Set("Content-Type", "application/json")
	missingOriginResponse := httptest.NewRecorder()
	engine.ServeHTTP(missingOriginResponse, missingOrigin)
	if missingOriginResponse.Code != http.StatusForbidden {
		t.Fatalf("cookie authentication without origin status=%d body=%s", missingOriginResponse.Code, missingOriginResponse.Body.String())
	}
	authRequest := httptest.NewRequest(http.MethodPost, "/api/v1/customer/auth/authenticate", bytes.NewReader(authBody))
	authRequest.Header.Set("Content-Type", "application/json")
	authRequest.Header.Set("Origin", "https://customer.example.com")
	authResponse := httptest.NewRecorder()
	engine.ServeHTTP(authResponse, authRequest)
	if authResponse.Code != http.StatusOK {
		t.Fatalf("custom surface authentication status=%d body=%s", authResponse.Code, authResponse.Body.String())
	}
	var authEnvelope struct {
		Code int `json:"code"`
		Data struct {
			RefreshToken string `json:"refresh_token"`
			CSRFToken    string `json:"csrf_token"`
		} `json:"data"`
	}
	if err := json.Unmarshal(authResponse.Body.Bytes(), &authEnvelope); err != nil || authEnvelope.Code != 0 || authEnvelope.Data.RefreshToken != "" || authEnvelope.Data.CSRFToken == "" {
		t.Fatalf("invalid custom authentication response: %s", authResponse.Body.String())
	}
	cookies := authResponse.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("authentication cookies=%#v", cookies)
	}
	refreshCookie := cookies[0]
	if refreshCookie.Name != auth.RefreshCookieName("example.customer-client") || refreshCookie.Value == "" || !refreshCookie.HttpOnly || !refreshCookie.Secure || refreshCookie.SameSite != http.SameSiteLaxMode || refreshCookie.Path != "/api/v1/customer/" || refreshCookie.Domain != "" {
		t.Fatalf("invalid refresh cookie: %#v", refreshCookie)
	}
	if strings.Contains(strings.ToLower(authResponse.Header().Get("Set-Cookie")), "domain=") {
		t.Fatalf("refresh cookie must not set Domain: %s", authResponse.Header().Get("Set-Cookie"))
	}
	wrongRequest := httptest.NewRequest(http.MethodPost, "/api/v1/system/auth/authenticate", bytes.NewReader(authBody))
	wrongRequest.Header.Set("Content-Type", "application/json")
	wrongResponse := httptest.NewRecorder()
	engine.ServeHTTP(wrongResponse, wrongRequest)
	var wrongEnvelope struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(wrongResponse.Body.Bytes(), &wrongEnvelope); err != nil || wrongEnvelope.Code == 0 {
		t.Fatalf("mismatched authentication path surface accepted: %s", wrongResponse.Body.String())
	}
	refreshBody := []byte(`{}`)
	wrongRefresh := httptest.NewRequest(http.MethodPost, "/api/v1/system/auth/refresh", bytes.NewReader(refreshBody))
	wrongRefresh.Header.Set("Content-Type", "application/json")
	wrongRefreshResponse := httptest.NewRecorder()
	engine.ServeHTTP(wrongRefreshResponse, wrongRefresh)
	if err := json.Unmarshal(wrongRefreshResponse.Body.Bytes(), &wrongEnvelope); err != nil || wrongEnvelope.Code == 0 {
		t.Fatalf("cross-surface refresh accepted: %s", wrongRefreshResponse.Body.String())
	}
	invalidCSRF := httptest.NewRequest(http.MethodPost, "/api/v1/customer/auth/refresh", bytes.NewReader(refreshBody))
	invalidCSRF.Header.Set("Content-Type", "application/json")
	invalidCSRF.Header.Set("Origin", "https://customer.example.com")
	invalidCSRF.Header.Set(auth.CSRFHeader, "invalid")
	invalidCSRF.AddCookie(refreshCookie)
	invalidCSRFResponse := httptest.NewRecorder()
	engine.ServeHTTP(invalidCSRFResponse, invalidCSRF)
	if invalidCSRFResponse.Code != http.StatusForbidden {
		t.Fatalf("invalid csrf status=%d body=%s", invalidCSRFResponse.Code, invalidCSRFResponse.Body.String())
	}
	validRefresh := httptest.NewRequest(http.MethodPost, "/api/v1/customer/auth/refresh", bytes.NewReader(refreshBody))
	validRefresh.Header.Set("Content-Type", "application/json")
	validRefresh.Header.Set("Origin", "https://customer.example.com")
	validRefresh.Header.Set(auth.CSRFHeader, authEnvelope.Data.CSRFToken)
	validRefresh.AddCookie(refreshCookie)
	validRefreshResponse := httptest.NewRecorder()
	engine.ServeHTTP(validRefreshResponse, validRefresh)
	var refreshEnvelope struct {
		Code int `json:"code"`
		Data struct {
			RefreshToken string `json:"refresh_token"`
			CSRFToken    string `json:"csrf_token"`
		} `json:"data"`
	}
	if err := json.Unmarshal(validRefreshResponse.Body.Bytes(), &refreshEnvelope); err != nil || refreshEnvelope.Code != 0 || refreshEnvelope.Data.RefreshToken != "" || refreshEnvelope.Data.CSRFToken == "" || refreshEnvelope.Data.CSRFToken == authEnvelope.Data.CSRFToken {
		t.Fatalf("custom surface refresh failed: %s", validRefreshResponse.Body.String())
	}
	rotatedCookies := validRefreshResponse.Result().Cookies()
	if len(rotatedCookies) != 1 || rotatedCookies[0].Value == refreshCookie.Value {
		t.Fatalf("refresh cookie did not rotate: %#v", rotatedCookies)
	}
	logout := httptest.NewRequest(http.MethodPost, "/api/v1/customer/auth/logout", bytes.NewReader([]byte(`{}`)))
	logout.Header.Set("Content-Type", "application/json")
	logout.Header.Set("Origin", "https://customer.example.com")
	logout.Header.Set(auth.CSRFHeader, refreshEnvelope.Data.CSRFToken)
	logout.AddCookie(rotatedCookies[0])
	logoutResponse := httptest.NewRecorder()
	engine.ServeHTTP(logoutResponse, logout)
	if logoutResponse.Code != http.StatusOK {
		t.Fatalf("cookie logout status=%d body=%s", logoutResponse.Code, logoutResponse.Body.String())
	}
	cleared := logoutResponse.Result().Cookies()
	if len(cleared) != 1 || cleared[0].Name != refreshCookie.Name || cleared[0].Path != refreshCookie.Path || cleared[0].MaxAge >= 0 {
		t.Fatalf("logout did not clear refresh cookie: %#v", cleared)
	}

	if prompt.Get("agent/system-operations") == "" || prompt.Get(orders.AgentPromptKey) == "" || prompt.Get("example.orders/order-summary") == "" {
		t.Fatal("built-in and downstream Prompts must both load from embedded filesystems")
	}
	if got := i18n.T("zh-CN", "example.orders.order_list"); got != "订单" {
		t.Fatalf("unexpected downstream translation: %q", got)
	}
	owners := map[string]bool{}
	for _, asset := range platform.RuntimeAssets {
		owners[asset.Owner] = true
		if !strings.HasPrefix(asset.Digest, "sha256:") {
			t.Fatalf("unsafe or missing asset digest: %#v", asset)
		}
	}
	if !owners["ainp"] || !owners[orders.ModuleID] {
		t.Fatalf("runtime asset manifest is missing owners: %#v", owners)
	}
	contract, ok := platform.App.AgentContracts.Get("system.operations", "1.0.0")
	if !ok || !slices.Contains(contract.AllowedToolCapabilities, orders.CapabilityID) {
		t.Fatalf("default Agent Contract is missing downstream capability: %#v", contract.AllowedToolCapabilities)
	}
	definition, ok := platform.App.ToolRegistry.Get(catalog.SummaryToolID)
	if !ok || definition.Capability != orders.CapabilityID || definition.Source != aitool.SourcePlugin {
		t.Fatalf("downstream summary Slot is missing: %#v", definition)
	}
	slot, ok := platform.App.AgentSlots.Get("workspace.default", "1.0.0")
	if !ok || slot.DefaultContractKey != "system.operations" || slot.DefaultContractVersion != "1.0.0" {
		t.Fatalf("workspace default Slot no longer resolves the builtin Contract: %#v", slot)
	}
	tenantID := "tenant-default-agent"
	userID := "user-default-agent"
	if err := platform.App.AgentTenantInitializer(context.Background(), platform.DB, tenantID, userID); err != nil {
		t.Fatal(err)
	}
	var catalogCount int64
	if err := platform.DB.Table("ai_tool_catalog").Where("tenant_id=? AND tool_id=?", tenantID, catalog.SummaryToolID).Count(&catalogCount).Error; err != nil || catalogCount != 1 {
		t.Fatalf("downstream Slot catalog reconcile count=%d error=%v", catalogCount, err)
	}
	var builtinCount int64
	if err := platform.DB.Table("ai_agents").Where("tenant_id=? AND source=? AND contract_key=?", tenantID, "builtin", "system.operations").Count(&builtinCount).Error; err != nil {
		t.Fatal(err)
	}
	if builtinCount != 1 {
		t.Fatalf("tenant initializer created %d builtin system operations Agents", builtinCount)
	}
}

func TestExternalModuleContributesAtomicAICreateToDefaultContract(t *testing.T) {
	assets := (orders.Module{}).RuntimeAssets()
	if err := prompt.LoadSources(prompt.Source{Owner: "ainp", FS: os.DirFS("../../../prompts")}, prompt.Source{Owner: orders.ModuleID, FS: assets.Prompts}); err != nil {
		t.Fatal(err)
	}
	application := app.New(&config.Config{}, nil, nil, nil)
	contract := aiagent.Contract{Key: "system.operations", Version: "1.0.0", Name: "System operations", BaseInstructions: prompt.MustGet("agent/system-operations"), BaseInstructionsVersion: "2.2.0", RequiredModelCapabilities: []string{"chat", "tools"}, AllowedToolSources: []string{"action"}, AllowedToolCapabilities: []string{"system", "operations", "ai"}, ConfigSchema: []byte(`{"type":"object"}`), SingletonScope: aiagent.SingletonTenant, ManagedFields: []string{"code", "source", "contract_key", "contract_version", "base_instructions", "visibility"}, UpgradePolicy: "managed-fields"}
	application.AgentContracts = aiagent.NewRegistry()
	if err := application.AgentContracts.Register(contract); err != nil {
		t.Fatal(err)
	}
	application.Jobs = &job.Runtime{Registry: job.NewRegistry()}
	application.PlatformResources = platformresource.Services{Attachments: fakeAttachmentResources{}, AttachmentLinks: fakeAttachmentLinkCleaner{}, Principals: fakePrincipalResources{}, AccountIdentities: fakeAccountIdentityResources{}, AccountIdentityAdministration: fakeAccountIdentityAdministrationResources{}}
	if err := (orders.Module{}).Register(application); err != nil {
		t.Fatal(err)
	}
	assertDownstreamPageContext(t, application)
	if _, exposed := application.Actions.Get("orders.account_identity_bind"); exposed {
		t.Fatal("downstream example must not expose unverified provider/subject as a direct bind Action")
	}
	contributions := (orders.Module{}).AgentContractContributions()
	contributions[0].Owner = orders.ModuleID
	if err := application.AgentContracts.ApplyContributions(contributions); err != nil {
		t.Fatal(err)
	}
	contract, ok := application.AgentContracts.Get("system.operations", "1.0.0")
	if !ok || !slices.Contains(contract.AllowedToolCapabilities, orders.CapabilityID) || !strings.Contains(contract.BaseInstructions, "downstream module instructions: "+orders.ModuleID) {
		t.Fatalf("default Agent Contract does not include the orders contribution: %#v", contract)
	}
	if _, exists := application.AgentContracts.Get(orders.ModuleID, "1.0.0"); exists {
		t.Fatal("downstream contribution must not create a ghost Agent Contract")
	}
	registered, ok := application.Actions.Get("orders.batch_create")
	if !ok || registered.Meta.AI == nil {
		t.Fatal("downstream batch create action was not registered")
	}
	customerCtx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, Realm: auth.RealmTenant, TenantID: "example-tenant", PrincipalID: "customer-1", Principal: auth.PrincipalRef{Kind: "example.customer", ID: "customer-1"}, ClientSurface: "example.customer-client", Permissions: []string{"orders:read"}})
	if _, err := application.Actions.Invoke(customerCtx, "orders.customer_list", nil); err != nil {
		t.Fatalf("customer surface action: %v", err)
	}
	accountCtx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, Realm: auth.RealmTenant, TenantID: "example-tenant", PrincipalID: "account-1", Principal: auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: "account-1"}, ClientSurface: auth.TenantConsoleSurface, Permissions: []string{"orders:read"}})
	if _, err := application.Actions.Invoke(accountCtx, "orders.customer_list", nil); err == nil {
		t.Fatal("account must not invoke customer-only action")
	}
	if registered.Meta.AI.Operation != action.AIOperationCreate || registered.Meta.AI.Batch == nil || registered.Meta.AI.Batch.Mode != action.AIBatchAtomic || registered.Meta.IdempotencyMode() != "required" {
		t.Fatalf("downstream batch contract is incomplete: %#v", registered.Meta)
	}
	definition, err := (&aitool.ActionProvider{Actions: application.Actions}).Get(context.Background(), "action:orders.batch_create")
	if err != nil {
		t.Fatal(err)
	}
	if definition.Operation != action.AIOperationCreate || definition.Batch == nil || definition.Batch.ItemsPath != "items" {
		t.Fatalf("AI create contract was not projected: %#v", definition)
	}
	if err := application.AgentContracts.ValidateActionToolCapabilityReachability(application.Actions, map[string]struct{}{"system.operations@1.0.0": {}}, nil); err != nil {
		t.Fatalf("downstream Action capabilities must be reachable from an Agent Contract: %v", err)
	}
}

func assertDownstreamPageContext(t *testing.T, application *app.App) {
	t.Helper()
	if err := application.PageHelp.ValidateMenus(application.Menus); err != nil {
		t.Fatal(err)
	}
	ac := &auth.Context{Authenticated: true, TenantID: "example-tenant", PrincipalID: "account-1", Realm: auth.RealmTenant, Permissions: []string{"orders:read", "orders:create"}}
	envelope := pagecontext.Envelope{SchemaVersion: "1.0", PageType: "example.orders", RouteName: "example_orders", Mode: "list"}
	snapshot, err := application.PageContexts.Resolve(auth.WithContext(context.Background(), ac), envelope)
	if err != nil || snapshot.HelpRef == nil || snapshot.HelpRef.MenuID != "example.orders" || snapshot.HelpRef.Version != "1.0.0" || !slices.Contains(snapshot.ToolHints.Capabilities, orders.CapabilityID) || !slices.Contains(snapshot.ToolHints.Queries, "orders.batch_create") || len(snapshot.TrustedRefs) != 0 {
		t.Fatalf("downstream page did not inherit generic context: %#v %v", snapshot, err)
	}
	ac.Permissions = []string{"orders:read"}
	readOnly, err := application.PageContexts.Resolve(auth.WithContext(context.Background(), ac), envelope)
	if err != nil || readOnly.HelpRef == nil || len(readOnly.ToolHints.Queries) != 0 {
		t.Fatalf("write-only downstream tools leaked to reader: %#v %v", readOnly, err)
	}
	ac.Permissions = nil
	denied, err := application.PageContexts.Resolve(auth.WithContext(context.Background(), ac), envelope)
	if err != nil || denied.HelpRef != nil || len(denied.ToolHints.Queries) != 0 {
		t.Fatalf("downstream metadata leaked after revocation: %#v %v", denied, err)
	}
}

type fakeAttachmentResources struct{}

type fakeAttachmentLinkCleaner struct{}

func (fakeAttachmentLinkCleaner) ValidateOwnedImage(context.Context, *gorm.DB, string) error {
	return nil
}
func (fakeAttachmentLinkCleaner) BindResource(_ context.Context, _ *gorm.DB, r attachment.ResourceLinkRequest) (attachment.ResourceLink, error) {
	return attachment.ResourceLink{AttachmentID: r.AttachmentID, ResourceType: r.ResourceType, ResourceID: r.ResourceID, Field: r.Field}, nil
}
func (fakeAttachmentLinkCleaner) UnbindResource(context.Context, *gorm.DB, attachment.ResourceLinkRequest) error {
	return nil
}

func (fakeAttachmentLinkCleaner) UnbindByResourceScopes(context.Context, *gorm.DB, []attachment.ResourceLinkCleanupScope) (attachment.ResourceLinkCleanupResult, error) {
	return attachment.ResourceLinkCleanupResult{}, nil
}

func (fakeAttachmentResources) Open(context.Context, platformresource.AttachmentOpenRequest) (*platformresource.AttachmentContent, error) {
	return &platformresource.AttachmentContent{Metadata: platformresource.AttachmentMetadata{ID: "attachment-1", Size: 0}, Reader: http.NoBody}, nil
}
func (fakeAttachmentResources) OpenOwnedUpload(context.Context, platformresource.OwnedUploadOpenRequest) (*platformresource.AttachmentContent, error) {
	return &platformresource.AttachmentContent{Metadata: platformresource.AttachmentMetadata{ID: "attachment-1", Size: 0}, Reader: http.NoBody}, nil
}
func (fakeAttachmentResources) BindingExists(context.Context, platformresource.AttachmentOpenRequest) (bool, error) {
	return true, nil
}
func (fakeAttachmentResources) ListBindings(context.Context, platformresource.AttachmentBindingQuery) ([]platformresource.AttachmentBinding, error) {
	return nil, nil
}

type fakePrincipalResources struct{}

func (fakePrincipalResources) Get(_ context.Context, ref auth.PrincipalRef) (*platformresource.PrincipalProjection, error) {
	return &platformresource.PrincipalProjection{Principal: ref, DisplayName: "Example", Active: true, Revision: 1}, nil
}
func (fakePrincipalResources) Invalidate(_ context.Context, req platformresource.PrincipalInvalidation) (*platformresource.PrincipalProjection, error) {
	return &platformresource.PrincipalProjection{Principal: req.Principal, DisplayName: "Example", Active: true, Revision: req.ExpectedRevision + 1}, nil
}

type fakeAccountIdentityResources struct{}

func (fakeAccountIdentityResources) List(context.Context) ([]platformresource.AccountIdentity, error) {
	return nil, nil
}
func (fakeAccountIdentityResources) Bind(_ context.Context, req platformresource.AccountIdentityBindRequest) (*platformresource.AccountIdentity, error) {
	return &platformresource.AccountIdentity{ID: "identity-1", Provider: req.Provider, Subject: req.Subject, NormalizedIdentifier: req.NormalizedIdentifier}, nil
}
func (fakeAccountIdentityResources) Unbind(context.Context, platformresource.AccountIdentityUnbindRequest) error {
	return nil
}

type fakeAccountIdentityAdministrationResources struct{}

func (fakeAccountIdentityAdministrationResources) ListForAccount(context.Context, platformresource.AccountIdentityAdminListRequest) ([]platformresource.ManagedAccountIdentity, error) {
	return nil, nil
}
func (fakeAccountIdentityAdministrationResources) BindForAccount(_ context.Context, req platformresource.AccountIdentityAdminBindRequest) (*platformresource.ManagedAccountIdentity, error) {
	return &platformresource.ManagedAccountIdentity{ID: "identity-1", Provider: req.Provider, MaskedSubject: "u***", MaskedNormalizedIdentifier: "u***@example.com"}, nil
}
func (fakeAccountIdentityAdministrationResources) UnbindForAccount(context.Context, platformresource.AccountIdentityAdminUnbindRequest) error {
	return nil
}
