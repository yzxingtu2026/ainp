package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/httpserver"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	"github.com/yzxingtu2026/ainp/platform/framework/menu"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
	"github.com/yzxingtu2026/ainp/platform/framework/permission"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/navigation"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/sandboxexec"
	operationshelp "github.com/yzxingtu2026/ainp/platform/modules/operations/help"
)

func registerRunRead(t *testing.T, registry *action.Registry, id string, configure func(*action.Metadata)) {
	t.Helper()
	meta := action.Metadata{
		Capability: "demo", Name: "Read " + id, Description: "Details of " + id,
		PrincipalKinds: []auth.PrincipalKind{auth.PrincipalKindRun}, ClientSurfaces: []string{auth.RunSurface},
		AI: &action.AIMeta{ExposeTool: true, ToolTitle: "Read", Summary: "Read records", HumanDescription: "Read records", ResultSummary: "Records", Risk: "low", SideEffect: "read", InputSchema: action.InputSchemaFor[pagination.Request]()},
	}
	if configure != nil {
		configure(&meta)
	}
	if err := registry.Register(action.Action{ID: id, Meta: meta, Handler: action.JSON(func(ctx context.Context, _ pagination.Request) (any, error) {
		return auth.MustFromContext(ctx).OnBehalfOf, nil
	})}); err != nil {
		t.Fatal(err)
	}
}

func runProjectionFixture(t *testing.T) (*action.Registry, *auth.Context) {
	t.Helper()
	r := action.NewRegistry(permission.NewChecker(), nil)
	registerRunRead(t, r, "demo.shared", func(m *action.Metadata) {
		m.Permission = "demo.view"
		m.AdditionalPermissions = []string{"demo.extra"}
		m.AI.Risk = "medium"
		m.NameKey = "action.system.role_list.name"
		m.DescriptionKey = "action.system.role_list.description"
	})
	registerRunRead(t, r, "demo.authenticated", func(m *action.Metadata) { m.Access = action.AccessAuthenticated; m.AI.SideEffect = "none" })
	registerRunRead(t, r, "demo.denied", nil)
	registerRunRead(t, r, "demo.console", func(m *action.Metadata) { m.ClientSurfaces = []string{auth.TenantConsoleSurface} })
	registerRunRead(t, r, "demo.account", func(m *action.Metadata) { m.PrincipalKinds = []auth.PrincipalKind{auth.PrincipalKindAccount} })
	registerRunRead(t, r, "demo.interactive", func(m *action.Metadata) { m.InteractiveOnly = true })
	registerRunRead(t, r, "demo.public", func(m *action.Metadata) { m.Access = action.AccessPublic })
	registerRunRead(t, r, "demo.platform", func(m *action.Metadata) { m.Surface = auth.RealmPlatform })
	registerRunRead(t, r, "demo.confirm", func(m *action.Metadata) { m.AI.RequiresConfirmation = true })
	registerRunRead(t, r, "demo.write", func(m *action.Metadata) { m.AI.RequiresConfirmation = true; m.AI.SideEffect = "write" })
	return r, &auth.Context{Authenticated: true, TenantID: "tenant-a", Realm: auth.RealmTenant, PrincipalID: "operator", Principal: auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: "operator"}, ClientSurface: auth.TenantConsoleSurface, Permissions: []string{"demo.view", "demo.extra"}, Language: i18n.LangEn}
}

func TestRunProjectionEligibility(t *testing.T) {
	r, ac := runProjectionFixture(t)
	p := action.ProjectRunActions(r, ac)
	if !slices.Equal(p.IDs(), []string{"demo.authenticated", "demo.public", "demo.shared"}) || !slices.Equal(p.Permissions(), []string{"demo.extra", "demo.view"}) || p[0].PermissionCode != "" || p[1].PermissionCode != "" || p[2].PermissionCode != "demo.view" {
		t.Fatalf("wrong projection: %v %v", p.IDs(), p.Permissions())
	}
	if ac.ClientSurface != auth.TenantConsoleSurface || ac.Principal.Kind != auth.PrincipalKindAccount {
		t.Fatal("mutated account")
	}
	ac.Permissions = []string{"demo.view"}
	if ids := action.ProjectRunActions(r, ac).IDs(); !slices.Equal(ids, []string{"demo.authenticated", "demo.public"}) {
		t.Fatalf("missing additional permission: %v", ids)
	}
	// Write and confirmation-required actions are projected once the trigger
	// holds their permission; per-action declarations no longer gate (#371).
	ac.Permissions = []string{"demo.view", "demo.extra", "demo.write", "demo.confirm"}
	if ids := action.ProjectRunActions(r, ac).IDs(); !slices.Equal(ids, []string{"demo.authenticated", "demo.confirm", "demo.public", "demo.shared", "demo.write"}) {
		t.Fatalf("write/confirmation actions missing: %v", ids)
	}
	ac.Permissions = []string{"*"}
	p = action.ProjectRunActions(r, ac)
	if !slices.Equal(p.IDs(), []string{"demo.account", "demo.authenticated", "demo.confirm", "demo.console", "demo.denied", "demo.public", "demo.shared", "demo.write"}) || slices.Contains(p.Permissions(), "*") {
		t.Fatalf("unsafe wildcard projection: %v", p.IDs())
	}
	ac.Principal.Kind = auth.PrincipalKindRun
	ac.ClientSurface = auth.RunSurface
	if len(action.ProjectRunActions(r, ac)) != 0 {
		t.Fatal("empty resolved scope must deny all")
	}
	ac.ActionScope = []string{"demo.shared"}
	if ids := action.ProjectRunActions(r, ac).IDs(); !slices.Equal(ids, ac.ActionScope) {
		t.Fatalf("resolved scope ignored: %v", ids)
	}
	ac.Authenticated = false
	if len(action.ProjectRunActions(r, ac)) != 0 {
		t.Fatal("anonymous directory")
	}
}

func TestRunProjectionNilAIMeta(t *testing.T) {
	r := action.NewRegistry(permission.NewChecker(), nil)
	registerRunRead(t, r, "demo.plain", func(m *action.Metadata) { m.AI = nil; m.Access = action.AccessAuthenticated })
	ac := &auth.Context{Authenticated: true, TenantID: "tenant-a", Realm: auth.RealmTenant, PrincipalID: "operator", Principal: auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: "operator"}}
	p := action.ProjectRunActions(r, ac)
	if !slices.Equal(p.IDs(), []string{"demo.plain"}) || p[0].Risk != "" || p[0].SideEffect != "" || len(p[0].InputSchema) != 0 {
		t.Fatalf("nil AI meta projection: %+v", p)
	}
}

type runDirectoryAuth struct {
	actor   *auth.Context
	actions *action.Registry
}

func (p runDirectoryAuth) LoadAuthorization(_ context.Context, req auth.AuthorizationRequest) (*auth.AuthorizationSnapshot, error) {
	if req.Run == nil || req.Run.Owner != p.actor.Principal || req.TenantID != p.actor.TenantID || req.Run.JobID != "job" {
		return nil, auth.ErrAuthorizationInvalid
	}
	if req.AuthVersion != p.actor.AuthVersion {
		return nil, auth.ErrAuthorizationStale
	}
	projection := action.ProjectRunActions(p.actions, p.actor)
	return &auth.AuthorizationSnapshot{Principal: req.Principal, PrincipalID: req.PrincipalID, TenantID: req.TenantID, AuthVersion: req.AuthVersion, ActionScope: projection.IDs(), Permissions: projection.Permissions()}, nil
}

func TestRunActionDirectoryHTTP(t *testing.T) {
	if err := i18n.LoadDir("../i18n"); err != nil {
		t.Fatal(err)
	}
	r, ac := runProjectionFixture(t)
	ac.AuthVersion = 1
	ac.Permissions = []string{"demo.view", "demo.extra", "demo.write", "demo.confirm"}
	tokens, err := auth.NewTokenService("run-directory-test-key", "test", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	binding := auth.RunBinding{Type: auth.AgentRun, Owner: ac.Principal, JobID: "job", StepID: "step"}
	token, err := tokens.IssueRun(ac.TenantID, "run", binding, 1, time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	surfaces := auth.NewClientSurfaceRegistry()
	if err = surfaces.Register(auth.ClientSurface{ID: auth.RunSurface, Audience: auth.RunAudience, PathPrefix: auth.RunPrefix, PrincipalKinds: []auth.PrincipalKind{auth.PrincipalKindRun}}); err != nil {
		t.Fatal(err)
	}
	installed := true
	router := httpserver.New(httpserver.Options{Installed: &installed, Actions: r, ClientSurfaces: surfaces, Authorization: runDirectoryAuth{ac, r}, Tokens: tokens, DevTokenEnabled: true})
	check := func(method, path, credential string, status, code int) json.RawMessage {
		t.Helper()
		req := httptest.NewRequest(method, auth.RunPrefix+"actions"+path, strings.NewReader("{}"))
		if credential != "" {
			req.Header.Set("Authorization", "Bearer "+credential)
		}
		req.Header.Set("Accept-Language", "en")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		var reply runnerReply
		if rec.Code != status || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Code != code || reply.Key == "" || strings.Contains(rec.Body.String(), token) {
			t.Fatalf("%s %s: status=%d code=%d key=%s", method, path, rec.Code, reply.Code, reply.Key)
		}
		if status == 200 && rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("cacheable run response")
		}
		return reply.Data
	}
	for _, credential := range []string{"", "invalid", "dev:tenant-a:operator:*"} {
		check(http.MethodGet, "", credential, 401, errs.CodeUnauthorized)
		check(http.MethodPost, "/demo.shared", credential, 401, errs.CodeUnauthorized)
	}
	page := func(query string, total int64, ids ...string) []action.RunAction {
		t.Helper()
		raw := check(http.MethodGet, query, token, 200, 0)
		var result pagination.Result[action.RunAction]
		if json.Unmarshal(raw, &result) != nil || result.Items == nil || result.Total != total || !slices.Equal(action.RunProjection(result.Items).IDs(), ids) || strings.Contains(string(raw), "demo.denied") {
			t.Fatalf("directory mismatch for %q, total=%d ids=%v", query, result.Total, action.RunProjection(result.Items).IDs())
		}
		return result.Items
	}
	items := page("", 5, "demo.authenticated", "demo.confirm", "demo.public", "demo.shared", "demo.write")
	item := items[3]
	if item.Title != "Role list" || item.Description != "List roles in the current tenant" || item.Risk != "medium" || item.SideEffect != "read" || item.PermissionCode != "demo.view" || !strings.Contains(string(item.InputSchema), "page_size") {
		t.Fatal("missing or incorrect metadata")
	}
	if items[4].SideEffect != "write" || items[1].SideEffect != "read" {
		t.Fatal("write action missing from directory")
	}
	page("?page_size=1&page=4", 5, "demo.shared")
	page("?page=9223372036854775807", 5)
	for _, query := range []string{"?page=x", "?page_size=101", "?page=-1"} {
		check(http.MethodGet, query, token, 200, errs.CodeValidation)
	}
	for _, item := range items {
		if string(check(http.MethodPost, "/"+item.ID, token, 200, 0)) != `"operator"` {
			t.Fatal("wrong delegated actor")
		}
	}
	for _, id := range []string{"demo.denied", "demo.account", "demo.console", "demo.interactive", "demo.unknown"} {
		check(http.MethodPost, "/"+id, token, 403, errs.CodeForbidden)
	}
	ac.Permissions = nil
	page("", 2, "demo.authenticated", "demo.public")
	check(http.MethodPost, "/demo.shared", token, 403, errs.CodeForbidden)
	check(http.MethodPost, "/demo.write", token, 403, errs.CodeForbidden)
	ac.AuthVersion++
	check(http.MethodGet, "", token, 403, errs.CodeForbidden)
	check(http.MethodPost, "/demo.authenticated", token, 403, errs.CodeForbidden)
}

func TestRunBusinessIdentityDelegation(t *testing.T) {
	r := action.NewRegistry(permission.NewChecker(), nil)
	registerRunRead(t, r, "demo.write", func(m *action.Metadata) {
		m.Access = action.AccessAuthenticated
		m.AI.RequiresConfirmation = true
		m.AI.SideEffect = "write"
	})
	identityMeta := action.Metadata{
		Capability: "demo", Name: "Identity", Access: action.AccessAuthenticated,
		AI: &action.AIMeta{ExposeTool: true, ToolTitle: "Identity", Summary: "Identity", HumanDescription: "Identity", ResultSummary: "Identity", Risk: "low", SideEffect: "read", InputSchema: action.InputSchemaFor[pagination.Request]()},
	}
	if err := r.Register(action.Action{ID: "demo.identity", Meta: identityMeta, Handler: action.JSON(func(ctx context.Context, _ pagination.Request) (any, error) {
		ac := auth.MustFromContext(ctx)
		return map[string]string{"principal_id": ac.PrincipalID, "kind": string(ac.Principal.Kind), "on_behalf_of": ac.OnBehalfOf}, nil
	})}); err != nil {
		t.Fatal(err)
	}
	if err := r.Register(action.Action{ID: "demo.outer", Meta: identityMeta, Handler: action.JSON(func(ctx context.Context, _ pagination.Request) (any, error) {
		return r.Invoke(ctx, "demo.write", json.RawMessage(`{}`))
	})}); err != nil {
		t.Fatal(err)
	}
	ac := &auth.Context{Authenticated: true, TenantID: "tenant-a", Realm: auth.RealmTenant, PrincipalID: "operator", Principal: auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: "operator"}, ClientSurface: auth.TenantConsoleSurface, AuthVersion: 1}
	tokens, err := auth.NewTokenService("run-identity-test-key", "test", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	binding := auth.RunBinding{Type: auth.AgentRun, Owner: ac.Principal, JobID: "job", StepID: "step"}
	token, err := tokens.IssueRun(ac.TenantID, "run", binding, 1, time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	surfaces := auth.NewClientSurfaceRegistry()
	if err = surfaces.Register(auth.ClientSurface{ID: auth.RunSurface, Audience: auth.RunAudience, PathPrefix: auth.RunPrefix, PrincipalKinds: []auth.PrincipalKind{auth.PrincipalKindRun}}); err != nil {
		t.Fatal(err)
	}
	installed := true
	router := httpserver.New(httpserver.Options{Installed: &installed, Actions: r, ClientSurfaces: surfaces, Authorization: runDirectoryAuth{ac, r}, Tokens: tokens, DevTokenEnabled: true})
	post := func(id string) json.RawMessage {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, auth.RunPrefix+"actions/"+id, strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		var reply runnerReply
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Code != 0 {
			t.Fatalf("%s: status=%d body=%s", id, rec.Code, rec.Body.String())
		}
		return reply.Data
	}
	var identity map[string]string
	if err := json.Unmarshal(post("demo.identity"), &identity); err != nil {
		t.Fatal(err)
	}
	if identity["principal_id"] != "operator" || identity["kind"] != string(auth.PrincipalKindAccount) || identity["on_behalf_of"] != "operator" {
		t.Fatalf("business identity not delegated to trigger: %v", identity)
	}
	if string(post("demo.outer")) != `"operator"` {
		t.Fatal("nested write invoke under delegated identity failed")
	}
}

func TestSandboxRunGuide(t *testing.T) {
	if err := i18n.LoadDir("../i18n"); err != nil {
		t.Fatal(err)
	}
	r, ac := runProjectionFixture(t)
	ac.Permissions = append(ac.Permissions, "demo.write")
	const canary = "private-job-value"
	t.Setenv("AINP_TOKEN", canary)
	slot := sandboxexec.New(execDispatchStub{}, nil, 0, 0).WithActions(r)
	def := slot.Definition()
	project := func() string {
		t.Helper()
		d, ok, err := slot.Project(auth.WithContext(context.Background(), ac), aitool.RuntimeScope{TenantID: ac.TenantID, PrincipalID: ac.PrincipalID, AgentRunID: "run"}, def)
		if err != nil || !ok || d.InputSchema == nil || !d.RequiresConfirmation || d.LoadingMode != aitool.LoadingDirect {
			t.Fatal("missing sandbox projection")
		}
		return d.DescriptionForLLM
	}
	for _, locale := range []string{"en", "zh-CN"} {
		ac.Language = locale
		text := project()
		for _, want := range []string{"AINP_TOKEN", "AINP_API_BASE_URL", "GET {base}actions", "POST {base}actions/<id>", "Bearer", "code/message_key/data", "ai.runners", "demo.shared", "demo.authenticated", "demo.write", i18n.T(locale, "action.system.role_list.name"), "4"} {
			if !strings.Contains(text, want) {
				t.Errorf("missing %q in %s guide", want, locale)
			}
		}
		for _, hidden := range []string{canary, "demo.denied", "page_size", "demo.extra", "demo.confirm"} {
			if strings.Contains(text, hidden) {
				t.Fatal("unauthorized, sensitive or verbose guide data")
			}
		}
	}
	ac.Permissions = nil
	if strings.Contains(project(), "demo.shared") || strings.Contains(slot.Definition().DescriptionForLLM, "AINP_TOKEN") {
		t.Fatal("retained another projection")
	}
	before := len(project())
	for i := 0; i < 100; i++ {
		registerRunRead(t, r, fmt.Sprintf("demo.z%03d", i), func(m *action.Metadata) { m.Name = strings.Repeat("读", 32); m.Access = action.AccessAuthenticated })
	}
	guidance := project()
	if !strings.Contains(guidance, "102") || !strings.Contains(guidance, "demo.z000") || strings.Contains(guidance, "demo.z099") || len(guidance) > before+1030 {
		t.Fatal("preview must be bounded and retain the total")
	}
}

func TestSandboxRunHelp(t *testing.T) {
	menus, help := menu.NewRegistry(), menu.NewHelpRegistry()
	if err := operationshelp.Register(help, false); err != nil {
		t.Fatal(err)
	}
	if err := menus.Register(menu.Menu{ID: "ai.runners", Type: menu.TypeMenu, Title: "Runners", Surface: auth.RealmTenant, Path: "/ai/runners", Permission: "operations.runner_list"}); err != nil {
		t.Fatal(err)
	}
	slot := navigation.NewHelp(menus, help)
	ac := &auth.Context{TenantID: "tenant-a", Realm: auth.RealmTenant, PrincipalID: "operator", Authenticated: true, Permissions: []string{"operations.runner_list"}}
	ctx := auth.WithContext(context.Background(), ac)
	const args = `{"menu_id":"ai.runners"}`
	for _, lang := range []string{"zh-CN", "en"} {
		ac.Language = lang
		res, err := slot.Execute(ctx, aitool.LoadedTool{}, json.RawMessage(args))
		if err != nil || res.Status != "completed" {
			t.Fatalf("help unavailable: %v", err)
		}
		data := res.Data.(map[string]any)
		if data["locale"] != lang {
			t.Fatalf("missing locale %s", lang)
		}
		aitool.SanitizeResult(res, aitool.DefaultResultBudgetBytes)
		rendered, err := aitool.RenderResult(res)
		if err != nil || res.Truncated {
			t.Fatalf("unusable %s help: %v", lang, err)
		}
		for _, want := range []string{"curl", "AINP_TOKEN", "AINP_API_BASE_URL", "input_schema", "page_size", "message_key", "401", "403", "deadline"} {
			if !strings.Contains(rendered, want) {
				t.Errorf("%s missing %s", lang, want)
			}
		}
	}
	ac.Permissions = nil
	if res, err := slot.Execute(ctx, aitool.LoadedTool{}, json.RawMessage(args)); err != nil || res.ErrorCategory != "authorization_changed" || res.Data != nil {
		t.Fatal("help ignored menu permission")
	}
}
