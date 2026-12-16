package tests

import (
	"context"
	_ "embed"
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/yzxingtu2026/ainp/platform/examples/workflowdemo"
	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/capability"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	graph "github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/demo"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

//go:embed testdata/workflow/v1.json
var workflowV1 string

func TestWorkflowPortableGraphV1(t *testing.T) {
	r := &graph.Registry{}
	if err := graph.RegisterBuiltins(r); err != nil {
		t.Fatal(err)
	}
	g, err := graph.LoadGraph([]byte(workflowV1), r)
	if err != nil {
		t.Fatal(err)
	}
	g.Nodes[1].Name = strings.Repeat("名", 80)
	g.Nodes[1].Description = strings.Repeat("述", 500)
	if err := g.Validate(r); err != nil {
		t.Fatal(err)
	}
	roundtrip, err := json.Marshal(g)
	if err != nil || !strings.Contains(string(roundtrip), "9007199254740993") {
		t.Fatalf("v1 lost argument precision: %s %v", roundtrip, err)
	}
	for _, tc := range []struct{ from, to string }{
		{`"id":"hello"`, `"id":"hello","name":"` + strings.Repeat("名", 81) + `"`},
		{`"id":"hello"`, `"id":"hello","description":"` + strings.Repeat("述", 501) + `"`},
		{`"id":"hello"`, `"id":"hello","unknown":true`},
		{`"schema_version":1,`, ""}, {`"schema_version":1`, `"schema_version":2`},
		{`"amount":9007199254740993`, `"tenant_id":12`}, {`"amount":9007199254740993`, `"nested":[{"apiKey":"test"}]`},
		{`"amount":9007199254740993`, `"endpoint":"https://staging.example"`},
		{`"action_id":"demo.hello"`, `"action_id":42`}, {`"action_id":"demo.hello"`, `"action_id":"dd81ca63-e48a-4127-b0d1-802286214e36"`},
		{`"target":"hello"`, `"target":"missing"`}, {`"id":"hello"`, `"id":"start"`},
		{`"type":"action"`, `"type":"unknown"`}, {`"x":0,"y":0`, `"x":0`},
	} {
		_, err := graph.LoadGraph([]byte(strings.Replace(workflowV1, tc.from, tc.to, 1)), r)
		if err == nil || strings.IndexFunc(err.Error(), func(r rune) bool { return unicode.Is(unicode.Han, r) }) < 0 {
			t.Fatalf("want Chinese validation error for %s: %v", tc.to, err)
		}
	}
}

func TestWorkflowPortableGraphReferencesAndActionArguments(t *testing.T) {
	r := &graph.Registry{}
	if err := graph.RegisterBuiltins(r); err != nil {
		t.Fatal(err)
	}
	if err := r.Register(graph.NodeType{ID: "custom.agent", Title: "智能体", Category: "custom.agent", ExecutorRef: "custom.agent", ConfigSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: json.RawMessage(`{"type":"object"}`)}); err != nil {
		t.Fatal(err)
	}
	valid := []string{
		`{"schema_version":1,"nodes":[{"id":"n","type":"action","config":{"action_id":"demo.hello","arguments":{"max_tokens":100,"token_count":5}},"position":{"x":0,"y":0}}],"edges":[]}`,
		`{"schema_version":1,"nodes":[{"id":"n","type":"custom.agent","config":{"agentCode":"greeter","agentVersion":2},"position":{"x":0,"y":0}}],"edges":[]}`,
		`{"schema_version":1,"nodes":[{"id":"n","type":"custom.agent","config":{"agent-code":"greeter","agent-version":"v2"},"position":{"x":0,"y":0}}],"edges":[]}`,
		`{"schema_version":1,"nodes":[{"id":"n","type":"action","config":{"action_id":"demo.hello","mapping":{"id":"$nodes/list/data_items/0/id","token":"$input/token"}},"position":{"x":0,"y":0}}],"edges":[]}`,
	}
	for _, raw := range valid {
		if _, err := graph.LoadGraph([]byte(raw), r); err != nil {
			t.Fatalf("valid graph rejected: %s: %v", raw, err)
		}
	}
	for _, version := range []any{2, int64(2), float64(2)} {
		if err := r.ValidateConfig("custom.agent", map[string]any{"agent_code": "greeter", "agent_version": version}); err != nil {
			t.Fatalf("Go numeric version %T rejected: %v", version, err)
		}
	}
	for _, raw := range []string{
		`{"schema_version":1,"nodes":[{"id":"n","type":"custom.agent","config":{"agent_code":"greeter"},"position":{"x":0,"y":0}}],"edges":[]}`,
		`{"schema_version":1,"nodes":[{"id":"n","type":"custom.agent","config":{"agent_code":"greeter","agent_version":0},"position":{"x":0,"y":0}}],"edges":[]}`,
		`{"schema_version":1,"nodes":[{"id":"n","type":"action","config":{"action_id":"demo.hello","arguments":{"access_token":"secret"}},"position":{"x":0,"y":0}}],"edges":[]}`,
		`{"schema_version":1,"nodes":[{"id":"n","type":"action","config":{"action_id":"demo.hello","arguments":{"tenant_id":12}},"position":{"x":0,"y":0}}],"edges":[]}`,
		`{"schema_version":1,"nodes":[{"id":"n","type":"action","config":{"action_id":"demo.hello","arguments":{"conversation_id":"dd81ca63-e48a-4127-b0d1-802286214e36"}},"position":{"x":0,"y":0}}],"edges":[]}`,
		`{"schema_version":1,"nodes":[{"id":"n","type":"action","config":{"action_id":"demo.hello","arguments":{"id":"$nodes/list/data_items/0/id"}},"position":{"x":0,"y":0}}],"edges":[]}`,
		`{"schema_version":1,"nodes":[{"id":"n","type":"action","config":{"action_id":"demo.hello","mapping":{"id":"literal-id"}},"position":{"x":0,"y":0}}],"edges":[]}`,
	} {
		if _, err := graph.LoadGraph([]byte(raw), r); err == nil || strings.IndexFunc(err.Error(), func(r rune) bool { return unicode.Is(unicode.Han, r) }) < 0 {
			t.Fatalf("invalid graph accepted without Chinese error: %s: %v", raw, err)
		}
	}
}

func TestWorkflowNodeRegistration(t *testing.T) {
	r := &graph.Registry{}
	node := graph.NodeType{ID: "orders.route", Title: "订单路由", TitleKey: "orders.route.title", Category: "orders", ExecutorRef: "orders.route", ConfigSchema: json.RawMessage(`{"type":"object","properties":{"amount":{"title":"金额","type":"integer","minimum":1}},"required":["amount"]}`), OutputSchema: json.RawMessage(`{"type":"object"}`)}
	if err := r.Register(node); err != nil {
		t.Fatal(err)
	}
	if err := r.Register(node); err == nil {
		t.Fatal("duplicate node type accepted")
	}
	if err := r.ValidateConfig(node.ID, map[string]any{"amount": 2}); err != nil {
		t.Fatal(err)
	}
	if err := r.ValidateConfig(node.ID, map[string]any{"amount": 0}); err == nil {
		t.Fatal("minimum ignored")
	}
	for _, bad := range []string{`{`, `{"type":"object","required":true}`, `{"type":"object","properties":{"key":{"type":"string"}}}`, `{"type":"object","properties":{"rows":{"title":"行","type":"array","items":{"type":"object","properties":{"field":{"title":"English"}}}}}}`} {
		node.ID = "invalid"
		node.ConfigSchema = json.RawMessage(bad)
		if err := r.Register(node); err == nil {
			t.Fatalf("invalid config schema registered: %s", bad)
		}
	}
	badJSON := node
	badJSON.ID = "invalid.json"
	badJSON.ConfigSchema = json.RawMessage(`{`)
	if err := r.Register(badJSON); err == nil || !strings.Contains(err.Error(), "JSON 无效") {
		t.Fatalf("malformed schema lost its parse cause: %v", err)
	}
	entries := r.List()
	entries[0].ConfigSchema[0] = '!'
	if !json.Valid(r.List()[0].ConfigSchema) {
		t.Fatal("caller mutated registered definition")
	}
}

func workflowActor(tenant string, permissions ...string) context.Context {
	return auth.WithContext(context.Background(), &auth.Context{Authenticated: true, Realm: auth.RealmTenant, TenantID: tenant, PrincipalID: "tester", Permissions: permissions, RequestID: "workflow-test"})
}
func TestWorkflowTitleProjection(t *testing.T) {
	type dto struct {
		Name   string `json:"name" validate:"required" title:"名称" description:"Name for display"`
		Legacy string `json:"legacy" validate:"omitempty"`
	}
	for _, raw := range []json.RawMessage{action.SchemaFor[dto](), action.InputSchemaFor[dto]()} {
		var s struct{ Properties map[string]map[string]any }
		if err := json.Unmarshal(raw, &s); err != nil {
			t.Fatal(err)
		}
		if s.Properties["name"]["title"] != "名称" || s.Properties["name"]["description"] != "Name for display" {
			t.Fatalf("field metadata lost: %s", raw)
		}
		if _, ok := s.Properties["legacy"]["title"]; ok {
			t.Fatalf("empty title emitted: %s", raw)
		}
	}
}

func TestWorkflowCatalogOutputWireTypes(t *testing.T) {
	type output struct {
		StartedAt time.Time       `json:"started_at" title:"开始时间"`
		Input     json.RawMessage `json:"input_json" title:"输入快照"`
	}
	var projected struct{ Properties map[string]map[string]any }
	if err := json.Unmarshal(action.SchemaFor[output](), &projected); err != nil {
		t.Fatal(err)
	}
	if projected.Properties["started_at"]["format"] != "date-time" || projected.Properties["started_at"]["type"] != "string" {
		t.Fatal("timestamp must use its JSON wire format")
	}
	if _, typed := projected.Properties["input_json"]["type"]; typed {
		t.Fatal("JSON snapshot must accept an arbitrary JSON value")
	}
}

func TestWorkflowCatalogAndMenus(t *testing.T) {
	a := app.New(nil, nil, nil, nil)
	if err := workflow.Register(a); err != nil {
		t.Fatal(err)
	}
	ctx := workflowActor("a", "workflow.node_catalog", "workflow.update", "workflow.delete", "demo.hello")
	catalog := func() map[string]studio.ActionNode {
		t.Helper()
		result, err := a.Actions.Invoke(ctx, "workflow.node_catalog", nil)
		if err != nil {
			t.Fatal(err)
		}
		c := result.(studio.Catalog)
		if len(c.NodeTypes) != 16 {
			t.Fatalf("missing builtins: %+v", c.NodeTypes)
		}
		items := map[string]studio.ActionNode{}
		for _, item := range c.Actions {
			items[item.ActionID] = item
		}
		return items
	}
	if _, ok := catalog()["demo.hello"]; ok {
		t.Fatal("unassembled demo leaked")
	}
	if err := demo.Register(a); err != nil {
		t.Fatal(err)
	}
	items := catalog()
	d, ok := items["demo.hello"]
	if !ok || d.Description == "" || d.Capability != "demo" || d.Risk != "low" || d.SideEffect != "read" || d.EventTriggerCandidate || !strings.Contains(string(d.InputSchema), `"title":"称呼"`) || !strings.Contains(string(d.OutputSchema), `"title":"问候语"`) {
		t.Fatalf("invalid demo projection: %+v", d)
	}
	if items["workflow.delete"].WorkflowCandidate || items["workflow.delete"].Risk != "high" || items["workflow.delete"].SideEffect != "destructive" {
		t.Fatal("workflow deletion must remain a high-risk management action outside the canvas palette")
	}
	for _, id := range []string{"workflow.update", "workflow.delete"} {
		if !items[id].EventTriggerCandidate || !items[id].RequiresConfirmation {
			t.Fatalf("missing event or confirmation metadata: %s", id)
		}
	}
	if _, ok := items["workflow.create"]; ok {
		t.Fatal("unauthorized action leaked")
	}
	ac := auth.MustFromContext(ctx)
	ac.Realm = auth.RealmPlatform
	cat, _ := a.Actions.Get("workflow.node_catalog")
	value, err := cat.Handler(ctx, nil)
	if err != nil || len(value.(studio.Catalog).Actions) != 0 {
		t.Fatal("tenant actions leaked to platform realm")
	}
	if err := i18n.LoadDir("../i18n"); err != nil {
		t.Fatal(err)
	}
	for _, lang := range []string{"en", "zh-CN"} {
		value, err := a.Actions.Invoke(i18n.WithLang(workflowActor("a", "workflow.node_catalog", "workflow.update"), lang), "workflow.node_catalog", nil)
		if err != nil {
			t.Fatal(err)
		}
		projected := value.(studio.Catalog)
		for _, n := range projected.NodeTypes {
			if n.Description == "" || n.Description != i18n.T(lang, n.DescriptionKey) {
				t.Fatalf("%s node description: %+v", lang, n)
			}
		}
		for _, item := range projected.Actions {
			key := "action." + item.ActionID + ".description"
			if item.Description != i18n.T(lang, key) {
				t.Fatalf("%s action description: %+v", lang, item)
			}
		}
	}
	seen := 0
	for _, m := range a.Menus.List() {
		if m.ID != "ai.workflows" && m.ID != "ai.workflow_editor" {
			continue
		}
		seen++
		if m.ParentID != "ai.root" || m.Type != "menu" || m.TitleKey != "menu."+m.ID+".title" || m.Permission != m.BindAction {
			t.Fatalf("bad menu: %+v", m)
		}
		if m.ID == "ai.workflows" && (m.Order != 7 || m.Path != "/ai/workflows" || m.Permission != "workflow.list" || m.HideInMenu) {
			t.Fatalf("list: %+v", m)
		}
		if m.ID == "ai.workflow_editor" && (!m.HideInMenu || !m.Immersive || m.Path != "/ai/workflows/:code/edit" || m.Permission != "workflow.get") {
			t.Fatalf("editor: %+v", m)
		}
		if zh, en := i18n.T("zh-CN", m.TitleKey), i18n.T("en", m.TitleKey); zh == en || zh == m.TitleKey || en == m.TitleKey {
			t.Fatalf("missing menu translations: %s", m.TitleKey)
		}
	}
	for _, key := range []string{"capability.workflow.description", "action.workflow.create.description", "workflow.no_changes", "workflow.category.control", "workflow.category.trigger", "workflow.category.action"} {
		if zh, en := i18n.T("zh-CN", key), i18n.T("en", key); zh == en || zh == key || en == key {
			t.Fatalf("missing workflow translation: %s", key)
		}
	}
	if seen != 2 {
		t.Fatal("missing workflow menus")
	}
}

func TestWorkflowCatalogGroups(t *testing.T) {
	a := app.New(nil, nil, nil, nil)
	if err := workflow.Register(a); err != nil {
		t.Fatal(err)
	}
	if err := (workflowdemo.Module{}).Register(a); err != nil {
		t.Fatal(err)
	}
	if err := a.RegisterCapability(capability.Capability{ID: "blank"}); err != nil {
		t.Fatal(err)
	}
	if err := a.RegisterAction(action.Action{
		ID:      "blank.noop",
		Handler: func(context.Context, json.RawMessage) (any, error) { return nil, nil },
		Meta:    action.Metadata{Capability: "blank", Name: "No-op", AI: action.ExcludeFromAI(action.AIExcludePendingSafetyReview)},
	}); err != nil {
		t.Fatal(err)
	}
	if err := i18n.LoadDir("../i18n"); err != nil {
		t.Fatal(err)
	}
	invoke := func(lang string) studio.Catalog {
		t.Helper()
		v, err := a.Actions.Invoke(i18n.WithLang(workflowActor("a", "*"), lang), "workflow.node_catalog", nil)
		if err != nil {
			t.Fatal(err)
		}
		return v.(studio.Catalog)
	}
	zh := invoke("zh-CN")
	byKey := map[string]studio.CatalogGroup{}
	for _, g := range zh.Groups {
		byKey[g.Kind+":"+g.ID] = g
	}
	for i, id := range []string{"trigger", "control", "action"} {
		if zh.Groups[i].Kind != "category" || zh.Groups[i].ID != id {
			t.Fatalf("builtin category order broken: %+v", zh.Groups)
		}
	}
	for key, want := range map[string]string{
		"category:trigger":    "触发器",
		"category:control":    "流程控制",
		"category:action":     "执行动作",
		"category:connector":  "连接器",
		"category:demo":       "demo",
		"capability:workflow": "工作流",
		"capability:demo":     "文本演示",
		"capability:blank":    "blank",
	} {
		if g, ok := byKey[key]; !ok || g.Title != want {
			t.Fatalf("group %s: want title %q, got %+v", key, want, byKey[key])
		}
	}
	if byKey["capability:workflow"].Icon != "mdi:workflow-outline" {
		t.Fatalf("registered capability icon lost: %+v", byKey["capability:workflow"])
	}
	if byKey["capability:demo"].Icon != "mdi:puzzle-outline" {
		t.Fatalf("missing capability icon must fall back to puzzle: %+v", byKey["capability:demo"])
	}
	if byKey["capability:blank"].Icon != "mdi:puzzle-outline" || byKey["capability:blank"].Title != "blank" {
		t.Fatalf("blank capability must fall back to id and puzzle icon: %+v", byKey["capability:blank"])
	}
	en := invoke("en")
	enByKey := map[string]studio.CatalogGroup{}
	for _, g := range en.Groups {
		enByKey[g.Kind+":"+g.ID] = g
	}
	for key, want := range map[string]string{
		"category:trigger":    "Triggers",
		"category:control":    "Flow Control",
		"category:action":     "Actions",
		"category:connector":  "Connectors",
		"category:demo":       "demo",
		"capability:workflow": "Workflows",
		"capability:blank":    "blank",
	} {
		if g, ok := enByKey[key]; !ok || g.Title != want {
			t.Fatalf("en group %s: want title %q, got %+v", key, want, enByKey[key])
		}
	}
	for _, g := range zh.Groups {
		if g.ID == "" || g.Title == "" {
			t.Fatalf("empty group identity: %+v", g)
		}
	}
}
