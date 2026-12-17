package tests

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/audit"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/idempotency"
	"github.com/yzxingtu2026/ainp/platform/framework/prompt"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	wf "github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	module "github.com/yzxingtu2026/ainp/platform/modules/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

func TestWorkflowRunToolConfirmation(t *testing.T) {
	a := app.New(nil, nil, nil, nil)
	if err := module.Register(a); err != nil {
		t.Fatal(err)
	}
	provider := &aitool.ActionProvider{Actions: a.Actions}
	if _, err := provider.Get(context.Background(), "action:workflow.delete"); err == nil {
		t.Fatal("workflow deletion must not be exposed as an assistant tool")
	}
	const id = "action:workflow.run"
	def, err := provider.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(def.DescriptionForLLM, "workflow.get") || !strings.Contains(def.DescriptionForLLM, "input_schema") {
		t.Fatal("run tool does not describe input discovery")
	}
	for _, verb := range []string{"get", "list"} {
		discovery, err := provider.Get(context.Background(), "action:workflow."+verb)
		if err != nil || discovery.SideEffect != aitool.SideEffectRead || !slices.Contains(discovery.PermissionRefs, "workflow."+verb) || !strings.Contains(string(discovery.OutputSchema), `"input_schema"`) {
			t.Fatalf("invalid discovery tool %s: %+v %v", verb, discovery, err)
		}
	}
	var schema struct{ Properties map[string]json.RawMessage }
	if err := json.Unmarshal(def.OutputSchema, &schema); err != nil {
		t.Fatal(err)
	}
	var result struct {
		Type        []string
		Description string
	}
	if err := json.Unmarshal(schema.Properties["output_json"], &result); err != nil || !slices.Equal(result.Type, []string{"object", "null"}) || !strings.Contains(result.Description, "结束节点") {
		t.Fatalf("invalid workflow result contract: %s", def.OutputSchema)
	}
	for mode, want := range map[aitool.PermissionMode]bool{aitool.PermissionAsk: true, aitool.PermissionAuto: false, aitool.PermissionFull: false} {
		got, _ := mode.Confirmation(*def)
		if got != want || !def.RequiresConfirmation || def.SideEffect != aitool.SideEffectWrite {
			t.Fatalf("%s confirmation=%v definition=%+v", mode, got, def)
		}
	}
	t.Run("contract_scope_and_pending_confirmation", func(t *testing.T) {
		db := openConversationDocumentTestDB(t)
		check := func(e error) {
			t.Helper()
			if e != nil {
				t.Fatal(e)
			}
		}
		check(ai.AutoMigrate(db))
		check(prompt.LoadDir("../prompts"))
		contracts, err := ai.NewBuiltinAgentContractRegistry()
		check(err)
		contract, ok := contracts.Get("system.operations", "1.0.0")
		if !ok {
			t.Fatal("missing contract")
		}
		recorder := audit.NewGormRecorder(db)
		check(recorder.AutoMigrate())
		runtimeApp := app.New(nil, db, recorder, nil)
		registry := runtimeApp.ToolRegistry
		check(module.Register(runtimeApp))
		check(registry.RegisterProvider(&aitool.ActionProvider{Actions: runtimeApp.Actions}, &aitool.ActionExecutor{Actions: runtimeApp.Actions}))
		actor := &auth.Context{Authenticated: true, TenantID: "tool-tenant", Realm: auth.RealmTenant, PrincipalID: "tool-user", ClientSurface: auth.TenantConsoleSurface, Audience: auth.TenantAudience, SessionID: "tool-session", AuthVersion: 1, Permissions: []string{"workflow.run"}}
		ctx := auth.WithContext(context.Background(), actor)
		check(registry.Refresh(ctx))
		signer, err := aitool.NewHandleSigner(strings.Repeat("s", 32))
		check(err)
		svc := ai.NewToolService(db, registry, signer, nil)
		sources, _ := json.Marshal(contract.AllowedToolSources)
		caps, _ := json.Marshal(contract.AllowedToolCapabilities)
		scope := ai.ToolScope{ID: uuid.NewString(), TenantID: actor.TenantID, PrincipalID: actor.PrincipalID, PrincipalKind: string(auth.PrincipalKindAccount), ClientSurface: actor.ClientSurface, Audience: actor.Audience, Realm: string(actor.Realm), SessionID: actor.SessionID, AuthVersion: actor.AuthVersion, AllowedSourcesJSON: sources, AllowedCapabilitiesJSON: caps, AllowedToolsJSON: json.RawMessage("[]"), LoadedToolsJSON: json.RawMessage("[]"), ExpiresAt: time.Now().Add(time.Hour)}
		check(tenant.GuardedDB(db).WithContext(ctx).Create(&scope).Error)
		search := func() bool {
			v, e := svc.Search(ctx, ai.ToolSearchRequest{ScopeID: scope.ID, Query: id, Capability: "workflow"})
			check(e)
			return slices.ContainsFunc(v.(ai.ToolSearchResponse).Items, func(c aitool.Candidate) bool { return c.ID == id })
		}
		if !search() {
			t.Fatal("assistant could not discover workflow.run")
		}
		actor.Permissions = nil
		if search() {
			t.Fatal("unauthorized tool visible")
		}
		actor.Permissions = []string{"workflow.run"}
		v, e := svc.Load(ctx, ai.ToolLoadRequest{ScopeID: scope.ID, ToolIDs: []string{id}})
		check(e)
		result, e := svc.Execute(ctx, ai.ToolExecuteRequest{Handle: v.(ai.ToolLoadResponse).Tools[0].Handle, ToolCallID: "start", Arguments: json.RawMessage(`{"code":"orders","input":{"order":"A"}}`)})
		check(e)
		if result.(*aitool.Result).Status != "confirmation_required" {
			t.Fatalf("expected pending confirmation, got %+v", result)
		}
		// Exercise Copilot via the same contract, scoped search, handles and executor as workflow.run.
		check(db.AutoMigrate(&studio.Workflow{}, &studio.WorkflowVersion{}))
		guarded := tenant.GuardedDB(db).WithContext(ctx)
		publishedID := uuid.NewString()
		w := studio.Workflow{ID: uuid.NewString(), Code: "sections", OwnerID: actor.PrincipalID, Enabled: true, Revision: 2, PublishedVersionID: &publishedID}
		check(guarded.Create(&w).Error)
		published := studio.WorkflowVersion{ID: publishedID, WorkflowID: w.ID, Number: 1, Status: studio.Published}
		check(json.Unmarshal([]byte(`{"schema_version":1,"nodes":[{"id":"start","type":"trigger.manual","config":{"input_schema":{"type":"object","properties":{"original":{"type":"string","title":"原字段"}}}}}],"edges":[]}`), &published.GraphJSON))
		check(guarded.Create(&published).Error)
		var graph wf.Graph
		check(json.Unmarshal([]byte(`{"schema_version":1,"nodes":[{"id":"start","type":"trigger.manual","config":{"input_schema":{"type":"object","properties":{"items":{"type":"array","title":"分项","items":{"type":"string","title":"名称"}}}}}},{"id":"loop","type":"iteration","config":{"input":"$input/items","output":{},"graph":{"nodes":[{"id":"earlier","type":"branch","config":{}},{"id":"direct","type":"branch","config":{}},{"id":"local","type":"http","config":{"method":"GET","url":"https://example.org/?signed=private-url","headers":{"X-Trace":"private-header"}}}],"edges":[{"source":"earlier","target":"direct"},{"source":"direct","target":"local"}]}}}],"edges":[{"source":"start","target":"loop"}]}`), &graph))
		check(guarded.Create(&studio.WorkflowVersion{ID: uuid.NewString(), WorkflowID: w.ID, Number: 2, Status: studio.Draft, GraphJSON: graph}).Error)
		actor.Permissions = []string{"workflow.get", "workflow.node_catalog"}
		for _, tc := range []struct {
			verb, arguments string
			want, absent    []string
		}{
			{"catalog_search", `{"kinds":["node"],"query":"video.generate"}`, []string{"video.generate"}, []string{"input_schema"}},
			{"catalog_describe", `{"kind":"node","ids":["end"]}`, []string{"validated", "minimal_config"}, nil},
			{"validate", `{"code":"sections","revision":2,"mode":"draft"}`, []string{"ready_for", "errors", "node_id"}, []string{"private-header", "private-url"}},
			{"inspect", `{"code":"sections","view":"node","node_ids":[{"scope":["loop"],"node_id":"local"}],"include":["inputs","neighbors","outputs","config"]}`, []string{"original", "draft_input_schema", "published_input_schema", "$nodes/direct", "$item", "$index"}, []string{"$nodes/earlier", "private-header", "private-url"}},
		} {
			toolID := "action:workflow." + tc.verb
			candidates, e := svc.Search(ctx, ai.ToolSearchRequest{ScopeID: scope.ID, Query: toolID, Capability: "workflow"})
			check(e)
			if !slices.ContainsFunc(candidates.(ai.ToolSearchResponse).Items, func(c aitool.Candidate) bool { return c.ID == toolID }) {
				t.Fatalf("global assistant did not discover %s", toolID)
			}
			loaded, e := svc.Load(ctx, ai.ToolLoadRequest{ScopeID: scope.ID, ToolIDs: []string{toolID}})
			check(e)
			res, e := svc.Execute(ctx, ai.ToolExecuteRequest{Handle: loaded.(ai.ToolLoadResponse).Tools[0].Handle, ToolCallID: "copilot-" + tc.verb, Arguments: json.RawMessage(tc.arguments)})
			check(e)
			answer := res.(*aitool.Result)
			if answer.Status != "completed" {
				t.Fatalf("%s: status %s", toolID, answer.Status)
			}
			raw, e := json.Marshal(answer.Data)
			check(e)
			for _, want := range tc.want {
				if !strings.Contains(string(raw), want) {
					t.Fatalf("%s missing %s: %s", toolID, want, raw)
				}
			}
			for _, bad := range tc.absent {
				if strings.Contains(string(raw), bad) {
					t.Fatalf("%s returned forbidden fragment %q", toolID, bad)
				}
			}
		}

		check(idempotency.AutoMigrate(db))
		actor.Permissions = []string{"workflow.create", "workflow.get", "workflow.update"}
		for _, tc := range []struct{ verb, arguments string }{
			{"create", `{"code":"story","name":"Storyboard"}`},
			{"apply", `{"code":"story","revision":1,"operations":[{"op":"add_node","alias":"start","type":"trigger.manual"},{"op":"add_node","alias":"finish","type":"end"},{"op":"connect","from":"start","to":"finish"}]}`},
		} {
			toolID := "action:workflow." + tc.verb
			candidates, e := svc.Search(ctx, ai.ToolSearchRequest{ScopeID: scope.ID, Query: toolID, Capability: "workflow"})
			check(e)
			if !slices.ContainsFunc(candidates.(ai.ToolSearchResponse).Items, func(c aitool.Candidate) bool { return c.ID == toolID }) {
				t.Fatal("missing from scoped search", toolID)
			}
			loaded, e := svc.Load(ctx, ai.ToolLoadRequest{ScopeID: scope.ID, ToolIDs: []string{toolID}})
			check(e)
			res, e := svc.Execute(ctx, ai.ToolExecuteRequest{Handle: loaded.(ai.ToolLoadResponse).Tools[0].Handle, ToolCallID: "write-" + tc.verb, Arguments: json.RawMessage(tc.arguments)})
			check(e)
			pending := res.(*aitool.Result)
			if pending.Status != "confirmation_required" {
				t.Fatal(pending)
			}
			c := pending.Data.(ai.ToolConfirmation)
			if c.Presentation == nil || !strings.Contains(c.Presentation.Summary, "story") {
				t.Fatalf("missing draft confirmation: %+v", c.Presentation)
			}
			res, e = svc.Approve(ctx, ai.ToolConfirmationRequest{ID: c.ID})
			check(e)
			answer := res.(*aitool.Result)
			if answer.Status != "completed" {
				t.Fatalf("%s: %+v", tc.verb, answer)
			}
		}
		saved, e := runtimeApp.Actions.Invoke(ctx, "workflow.get", json.RawMessage(`{"code":"story"}`))
		check(e)
		d := saved.(studio.Detail)
		if d.Enabled || d.Revision != 2 || len(d.Version.GraphJSON.Nodes) != 2 || d.PublishedVersionID != nil {
			t.Fatal("approved batch did not create the expected draft")
		}
		t.Run("deployment_lifecycle", func(t *testing.T) { testWorkflowDeploymentLifecycle(t, runtimeApp, svc, ctx, scope.ID) })
	})
}
