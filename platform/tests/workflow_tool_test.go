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
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/prompt"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	module "github.com/yzxingtu2026/ainp/platform/modules/workflow"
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
		registry := aitool.NewRegistry()
		check(registry.RegisterProvider(provider, &aitool.ActionExecutor{Actions: a.Actions}))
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
	})
}
