package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/config"
	"github.com/yzxingtu2026/ainp/platform/framework/idempotency"
	"github.com/yzxingtu2026/ainp/platform/framework/menu"
	"github.com/yzxingtu2026/ainp/platform/framework/pagecontext"
	"github.com/yzxingtu2026/ainp/platform/framework/prompt"
	"github.com/yzxingtu2026/ainp/platform/modules/operations"
	"github.com/yzxingtu2026/ainp/platform/modules/system"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
	"github.com/yzxingtu2026/ainp/platform/prompts"
)

func pageMenuFixture(t *testing.T) (*pagecontext.Registry, *menu.Registry, *menu.HelpRegistry, *action.Registry, *auth.Context) {
	t.Helper()
	menus, help, actions := menu.NewRegistry(), menu.NewHelpRegistry(), action.NewRegistry(nil, nil)
	for _, spec := range []struct{ id, permission, group, tag string }{
		{"demo.read", "orders:read", "demo.orders", "read"},
		{"demo.edit", "orders:edit", "demo.orders", "edit"},
		{"demo.secret", "orders:secret", "demo.orders", "secret"},
		{"demo.other", "orders:read", "demo.other", "other"},
	} {
		if err := actions.Register(action.Action{ID: spec.id, Handler: func(context.Context, json.RawMessage) (any, error) { return nil, nil }, Meta: action.Metadata{
			Capability: "demo", Permission: spec.permission, PermissionGroup: spec.group,
			AI: &action.AIMeta{ExposeTool: true, ToolTitle: spec.id, Summary: spec.id, HumanDescription: spec.id, ResultSummary: spec.id, Risk: "low", SideEffect: "read", Tags: []string{spec.tag}, InputSchema: action.InputSchemaFor[struct{}](), OutputSchema: action.SchemaFor[struct{}]()},
		}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := menus.Register(menu.Menu{ID: "demo.orders", Type: menu.TypeMenu, Title: "Orders", Module: "demo", Path: "/demo/orders", Component: "view.demo_orders", Permission: "orders:read", BindAction: "demo.read"}); err != nil {
		t.Fatal(err)
	}
	if err := help.Register(menu.HelpDocument{HelpFrontmatter: menu.HelpFrontmatter{MenuID: "demo.orders", Version: "1.2.3", Locale: "zh-CN", UseCases: []string{"创建订单"}}, Content: "# Order recipe PRIVATE_BODY"}); err != nil {
		t.Fatal(err)
	}
	ac := &auth.Context{Authenticated: true, TenantID: "tenant", PrincipalID: "actor", Realm: auth.RealmTenant, Language: "en-US", Permissions: []string{"orders:read"}}
	return pagecontext.NewMenuRegistry(menus, help, actions), menus, help, actions, ac
}

func TestPageContextMenuFallbackUsesAuthorizedRegistryMetadata(t *testing.T) {
	registry, _, _, _, ac := pageMenuFixture(t)
	envelope := pagecontext.Envelope{SchemaVersion: "1.0", PageType: "demo.orders", RouteName: "demo_orders", Mode: "list", Title: "forged title", Summary: "forged summary", ToolHints: pagecontext.ToolHints{Queries: []string{"secret"}}}
	ctx := auth.WithContext(context.Background(), ac)
	snapshot, err := registry.Resolve(ctx, envelope)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.HelpRef == nil || snapshot.HelpRef.MenuID != "demo.orders" || snapshot.HelpRef.Version != "1.2.3" || snapshot.HelpRef.Locale != "zh-CN" || !slices.Equal(snapshot.HelpRef.UseCases, []string{"创建订单"}) {
		t.Fatalf("incorrect help metadata: %#v", snapshot)
	}
	if len(snapshot.TrustedRefs) != 0 || !slices.Equal(snapshot.ToolHints.Queries, []string{"demo.read"}) || !slices.Equal(snapshot.ToolHints.Tags, []string{"read"}) || !slices.Equal(snapshot.ToolHints.Capabilities, []string{"demo"}) {
		t.Fatalf("hints must contain only authorized related exposed Actions: %#v", snapshot)
	}
	body, _ := json.Marshal(snapshot)
	for _, forbidden := range []string{"PRIVATE_BODY", "forged", "secret", "demo.edit", "demo.other"} {
		if strings.Contains(string(body), forbidden) {
			t.Fatalf("untrusted or unauthorized metadata %q leaked: %s", forbidden, body)
		}
	}
	snapshot.HelpRef.UseCases[0] = "mutated"
	again, err := registry.Resolve(ctx, envelope)
	if err != nil || again.HelpRef.UseCases[0] != "创建订单" {
		t.Fatalf("snapshot must own its metadata: %#v %v", again, err)
	}
	ac.Permissions = append(ac.Permissions, "orders:edit")
	again, err = registry.Resolve(ctx, envelope)
	if err != nil || !slices.Equal(again.ToolHints.Queries, []string{"demo.edit", "demo.read"}) {
		t.Fatalf("permissions must be reevaluated: %#v %v", again, err)
	}
	ac.Permissions = nil
	denied, err := registry.Resolve(ctx, envelope)
	if err != nil || denied.HelpRef != nil || len(denied.ToolHints.Queries) != 0 || len(denied.ToolHints.Capabilities) != 0 || denied.SafeSummary != "" {
		t.Fatalf("revoked menu must degrade without metadata: %#v %v", denied, err)
	}
}

func TestPageContextMenuFallbackRejectsTrustedStateAndUnknownTypes(t *testing.T) {
	registry, _, _, _, ac := pageMenuFixture(t)
	ctx := auth.WithContext(context.Background(), ac)
	base := pagecontext.Envelope{SchemaVersion: "1.0", PageType: "demo.orders", RouteName: "demo_orders", Mode: "list"}
	for _, mutate := range []func(*pagecontext.Envelope){
		func(e *pagecontext.Envelope) {
			e.ResourceRefs = []pagecontext.ResourceRef{{ResourceType: "demo.order", ResourceID: "forged"}}
		},
		func(e *pagecontext.Envelope) { e.UIState = map[string]any{"revision": "forged"} },
		func(e *pagecontext.Envelope) { e.PageType = "unregistered.type" },
		func(e *pagecontext.Envelope) { e.SchemaVersion = "2.0" },
	} {
		envelope := base
		mutate(&envelope)
		if _, err := registry.Resolve(ctx, envelope); err == nil {
			t.Fatalf("unsafe fallback accepted: %#v", envelope)
		}
	}
}

func TestPageContextMenuFallbackWithoutHelpAndUnknownRoute(t *testing.T) {
	registry, menus, _, _, ac := pageMenuFixture(t)
	if err := menus.Register(menu.Menu{ID: "demo.nohelp", Type: menu.TypeMenu, Component: "demo/nohelp", Path: "/demo/nohelp", Permission: "orders:read", BindAction: "demo.read"}); err != nil {
		t.Fatal(err)
	}
	ctx := auth.WithContext(context.Background(), ac)
	snapshot, err := registry.Resolve(ctx, pagecontext.Envelope{SchemaVersion: "1.0", PageType: "demo.nohelp", RouteName: "demo_nohelp", Mode: "list"})
	if err != nil || snapshot.HelpRef != nil || !slices.Equal(snapshot.ToolHints.Queries, []string{"demo.read"}) {
		t.Fatalf("authorized page without help lost its tool hints: %#v %v", snapshot, err)
	}
	snapshot, err = registry.Resolve(ctx, pagecontext.Envelope{SchemaVersion: "1.0", PageType: "unknown.route", RouteName: "unknown_route", Mode: "list"})
	if err != nil || snapshot.HelpRef != nil || len(snapshot.ToolHints.Queries) != 0 || !slices.Equal(snapshot.Warnings, []string{"page_unavailable"}) {
		t.Fatalf("unknown route failed safe degradation: %#v %v", snapshot, err)
	}
}

func TestPageContextMenuFallbackHonorsSearchabilityRealmParentsAndAmbiguity(t *testing.T) {
	for _, scenario := range []string{"anonymous", "realm", "hidden", "disabled-search", "parent", "duplicate", "surface"} {
		t.Run(scenario, func(t *testing.T) {
			registry, menus, help, _, ac := pageMenuFixture(t)
			item := menu.Menu{ID: "demo.restricted", Type: menu.TypeMenu, Path: "/demo/restricted", Component: "demo/restricted", Permission: "orders:read", BindAction: "demo.read"}
			switch scenario {
			case "anonymous":
				ac.Authenticated = false
			case "realm":
				item.Surface = auth.RealmPlatform
			case "hidden":
				item.HideInMenu = true
			case "disabled-search":
				no := false
				item.Navigation = &menu.NavigationMetadata{Searchable: &no}
			case "parent":
				if err := menus.Register(menu.Menu{ID: "demo.root", Type: menu.TypeDirectory, Permission: "hidden:parent"}); err != nil {
					t.Fatal(err)
				}
				item.ParentID = "demo.root"
			case "duplicate":
				item.Component = "demo/orders"
			case "surface":
				ac.ClientSurface = "unrelated.client"
			}
			if err := menus.Register(item); err != nil {
				t.Fatal(err)
			}
			if err := help.Register(menu.HelpDocument{HelpFrontmatter: menu.HelpFrontmatter{MenuID: item.ID, Version: "1.0.0", Locale: "zh-CN", UseCases: []string{"restricted"}}, Content: "# Restricted"}); err != nil {
				t.Fatal(err)
			}
			route := menus.RouteName(item)
			snapshot, err := registry.Resolve(auth.WithContext(context.Background(), ac), pagecontext.Envelope{SchemaVersion: "1.0", PageType: strings.ReplaceAll(route, "_", "."), RouteName: route, Mode: "list"})
			if err != nil || snapshot.HelpRef != nil || len(snapshot.ToolHints.Queries) != 0 || snapshot.SafeSummary != "" {
				t.Fatalf("restricted metadata leaked: %#v %v", snapshot, err)
			}
		})
	}
}

func TestPageContextDedicatedResolverKeepsOwnershipAndInheritsEditorHelp(t *testing.T) {
	registry, menus, _, _, ac := pageMenuFixture(t)
	if err := menus.Register(menu.Menu{ID: "demo.editor", Type: menu.TypeMenu, Module: "demo", Component: "demo/editor", Path: "/demo/orders/:id/edit", HideInMenu: true, Permission: "orders:read"}); err != nil {
		t.Fatal(err)
	}
	trusted := pagecontext.Snapshot{SafeSummary: "validated editor", TrustedRefs: []pagecontext.ResourceRef{{ResourceType: "demo.order", ResourceID: "42", Revision: "2"}}, ToolHints: pagecontext.ToolHints{Queries: []string{"editor curated"}}}
	if err := registry.Register("demo.editor", fixedPageResolver{snapshot: trusted}); err != nil {
		t.Fatal(err)
	}
	resolved, err := registry.Resolve(auth.WithContext(context.Background(), ac), pagecontext.Envelope{SchemaVersion: "1.0", PageType: "demo.editor", RouteName: "demo_editor", Mode: "edit"})
	if err != nil || resolved.HelpRef == nil || resolved.HelpRef.MenuID != "demo.orders" || !reflect.DeepEqual(resolved.TrustedRefs, trusted.TrustedRefs) || !reflect.DeepEqual(resolved.ToolHints, trusted.ToolHints) {
		t.Fatalf("specialized resolver projection changed: %#v %v", resolved, err)
	}
	// An explicitly registered resolver always owns validation, including failures.
	if err := registry.Register("demo.orders", rejectingPageResolver{}); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Resolve(auth.WithContext(context.Background(), ac), pagecontext.Envelope{SchemaVersion: "1.0", PageType: "demo.orders", RouteName: "demo_orders", Mode: "list"}); err == nil {
		t.Fatal("dedicated validation failure fell through to the generic resolver")
	}
}

type rejectingPageResolver struct{}

func (rejectingPageResolver) Resolve(context.Context, pagecontext.Envelope) (pagecontext.Snapshot, error) {
	return pagecontext.Snapshot{}, fmt.Errorf("resource validation failed")
}

func TestPageContextHelpReferenceValidationAndByteBudget(t *testing.T) {
	valid := pagecontext.HelpRef{MenuID: "demo.orders", Version: "1.0.0", Locale: "zh-CN", UseCases: []string{"创建"}}
	for name, mutate := range map[string]func(*pagecontext.HelpRef){
		"menu":      func(h *pagecontext.HelpRef) { h.MenuID = "../../private" },
		"version":   func(h *pagecontext.HelpRef) { h.Version = "unversioned" },
		"locale":    func(h *pagecontext.HelpRef) { h.Locale = strings.Repeat("x", 17) },
		"empty":     func(h *pagecontext.HelpRef) { h.UseCases = nil },
		"cases":     func(h *pagecontext.HelpRef) { h.UseCases = []string{"", "same"} },
		"duplicate": func(h *pagecontext.HelpRef) { h.UseCases = []string{"same", "same"} },
		"bytes": func(h *pagecontext.HelpRef) {
			h.UseCases = nil
			for i := 0; i < 20; i++ {
				h.UseCases = append(h.UseCases, fmt.Sprint(i)+strings.Repeat("汉", 158))
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			ref := valid
			mutate(&ref)
			registry := pagecontext.NewRegistry()
			if err := registry.Register("demo.orders", fixedPageResolver{snapshot: pagecontext.Snapshot{HelpRef: &ref}}); err != nil {
				t.Fatal(err)
			}
			if _, err := registry.Resolve(context.Background(), pagecontext.Envelope{SchemaVersion: "1.0", PageType: "demo.orders", RouteName: "demo_orders", Mode: "list"}); err == nil {
				t.Fatal("invalid help reference passed snapshot validation")
			}
		})
	}
}

func TestPageContextBuiltinPagesAutomaticallyReceiveHelpAndFilteredHints(t *testing.T) {
	application := app.New(&config.Config{}, nil, nil, nil)
	attachStorage(t, application)
	if err := system.Register(application); err != nil {
		t.Fatal(err)
	}
	if err := operations.Register(application, nil); err != nil {
		t.Fatal(err)
	}
	for _, spec := range []struct{ page, route, permission string }{
		{"system.accounts", "system_accounts", "system.account_list"},
		{"system.roles", "system_roles", "system.role_list"},
		{"operations.audit-logs", "operations_audit-logs", "system.audit_log_list"},
		{"system.settings", "system_settings", system.ActionSettingList},
		{"system.attachments", "system_attachments", "system.attachment_list"},
	} {
		t.Run(spec.page, func(t *testing.T) {
			ctx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, TenantID: "tenant", PrincipalID: "user", Realm: auth.RealmTenant, Permissions: []string{spec.permission}})
			snapshot, err := application.PageContexts.Resolve(ctx, pagecontext.Envelope{SchemaVersion: "1.0", PageType: spec.page, RouteName: spec.route, Mode: "list"})
			if err != nil || snapshot.HelpRef == nil || snapshot.SafeSummary == "" {
				t.Fatalf("built-in page metadata missing: %#v %v", snapshot, err)
			}
			for _, query := range snapshot.ToolHints.Queries {
				definition, err := (&aitool.ActionProvider{Actions: application.Actions}).Get(ctx, "action:"+query)
				if err != nil || !definition.VisibleToActor(auth.MustFromContext(ctx)) {
					t.Fatalf("unauthorized hint %q: %v", query, err)
				}
			}
		})
	}
}

func TestPageContextPromptDirectsHelpBeforeComplexEdits(t *testing.T) {
	if err := prompt.LoadSources(prompt.Source{Owner: "ainp", FS: prompts.FS()}); err != nil {
		t.Fatal(err)
	}
	text := prompt.MustGet("ai/page-context")
	for _, required := range []string{"help_ref", "navigation.help", "before complex create/edit", "hints do not grant permissions"} {
		if !strings.Contains(text, required) {
			t.Fatalf("page context prompt missing %q", required)
		}
	}
}

func TestPageContextMenuRouteContractMatchesFrontendFixtures(t *testing.T) {
	body, err := os.ReadFile("../../frontend/tests/fixtures/page-context-routes.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Menus  []menu.Menu
		MenuID string `json:"menu_id"`
		Route  string
	}
	if err := json.Unmarshal(body, &cases); err != nil {
		t.Fatal(err)
	}
	for _, test := range cases {
		registry := menu.NewRegistry()
		for _, item := range test.Menus {
			if err := registry.Register(item); err != nil {
				t.Fatal(err)
			}
		}
		for _, item := range test.Menus {
			if item.ID == test.MenuID && registry.RouteName(item) != test.Route {
				t.Fatalf("%s route=%q, want %q", item.ID, registry.RouteName(item), test.Route)
			}
		}
	}
}

func TestPageContextMenuHelpUseCasesRespectSharedByteBudget(t *testing.T) {
	registry, menus, help, _, ac := pageMenuFixture(t)
	if err := menus.Register(menu.Menu{ID: "demo.large", Type: menu.TypeMenu, Component: "demo/large", Path: "/demo/large", Permission: "orders:read", BindAction: "demo.read"}); err != nil {
		t.Fatal(err)
	}
	cases := make([]string, 20)
	for i := range cases {
		cases[i] = fmt.Sprint(i) + strings.Repeat("汉", 158)
	}
	if err := help.Register(menu.HelpDocument{HelpFrontmatter: menu.HelpFrontmatter{MenuID: "demo.large", Version: "1.0.0", Locale: "zh-CN", UseCases: cases}, Content: "# Large"}); err != nil {
		t.Fatal(err)
	}
	snapshot, err := registry.Resolve(auth.WithContext(context.Background(), ac), pagecontext.Envelope{SchemaVersion: "1.0", PageType: "demo.large", RouteName: "demo_large", Mode: "list"})
	if err != nil || snapshot.HelpRef == nil || len(snapshot.HelpRef.UseCases) == 0 || len(snapshot.HelpRef.UseCases) >= len(cases) {
		t.Fatalf("unbounded help metadata: %#v %v", snapshot, err)
	}
	body, _ := json.Marshal(snapshot)
	if len(body) > pagecontext.MaxBytes || !slices.Equal(snapshot.HelpRef.UseCases, cases[:len(snapshot.HelpRef.UseCases)]) {
		t.Fatalf("budget or deterministic use-case prefix violated: %d bytes", len(body))
	}
}

func TestPageContextWorkflowEditorAutomaticallyReceivesListHelpPostgres(t *testing.T) {
	db := openConversationDocumentTestDB(t)
	if err := db.AutoMigrate(&studio.Workflow{}, &studio.WorkflowVersion{}, &studio.WorkflowTrigger{}); err != nil {
		t.Fatal(err)
	}
	if err := idempotency.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	application := app.New(nil, db, nil, nil)
	if err := application.RegisterMenu(menu.Menu{ID: "ai.root", Type: menu.TypeDirectory}); err != nil {
		t.Fatal(err)
	}
	if err := workflow.Register(application); err != nil {
		t.Fatal(err)
	}
	ctx := workflowActor("t1", "*")
	auth.MustFromContext(ctx).IdempotencyKey = "page-context-workflow"
	body := `{"code":"page-context","name":"Context","enabled":true,"graph_json":{"schema_version":1,"nodes":[{"id":"start","type":"trigger.manual","config":{},"position":{"x":0,"y":0}}],"edges":[]}}`
	if _, err := application.Actions.Invoke(ctx, "workflow.create", json.RawMessage(body)); err != nil {
		t.Fatal(err)
	}
	value, err := application.Actions.Invoke(ctx, "workflow.get", json.RawMessage(`{"code":"page-context"}`))
	if err != nil {
		t.Fatal(err)
	}
	detail := value.(studio.Detail)
	envelope := pagecontext.Envelope{SchemaVersion: "1.0", PageType: "workflow.editor", RouteName: "ai_workflow-editor", Mode: "edit", ResourceRefs: []pagecontext.ResourceRef{{ResourceType: "workflow", ResourceID: detail.Code, Revision: "1"}}, UIState: map[string]any{"workflow_id": detail.ID, "selection": "none", "save_state": "saved"}}
	snapshot, err := application.PageContexts.Resolve(ctx, envelope)
	if err != nil || snapshot.HelpRef == nil || snapshot.HelpRef.MenuID != "ai.workflows" || len(snapshot.TrustedRefs) != 1 || !slices.Contains(snapshot.ToolHints.Capabilities, "workflow") {
		t.Fatalf("editor metadata changed: %#v %v", snapshot, err)
	}
	limited, err := application.PageContexts.Resolve(workflowActor("t1", "workflow.get"), envelope)
	if err != nil || limited.HelpRef != nil || len(limited.TrustedRefs) != 1 {
		t.Fatalf("list help leaked without list permission: %#v %v", limited, err)
	}
}
