package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/audit"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	wf "github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	module "github.com/yzxingtu2026/ainp/platform/modules/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

func TestWorkflowDeploymentContracts(t *testing.T) {
	a := app.New(nil, nil, nil, nil)
	if err := module.Register(a); err != nil {
		t.Fatal(err)
	}
	provider := aitool.ActionProvider{Actions: a.Actions}
	for _, verb := range []string{"publish", "set_enabled"} {
		d, err := provider.Get(context.Background(), "action:workflow."+verb)
		if err != nil {
			t.Fatal(err)
		}
		valid := `{"code":"a","revision":1}`
		if verb == "set_enabled" {
			if aitool.ValidateArguments(d.InputSchema, json.RawMessage(valid)) == nil {
				t.Fatal("missing enabled accepted")
			}
			valid = `{"code":"a","revision":1,"enabled":false}`
		}
		if err := aitool.ValidateArguments(d.InputSchema, json.RawMessage(valid)); err != nil {
			t.Fatal(err)
		}
		for _, extra := range []string{`"confirmed":true`, `"owner":"other"`, `"graph_json":{}`, `"trigger_id":"x"`} {
			if aitool.ValidateArguments(d.InputSchema, json.RawMessage(strings.TrimSuffix(valid, "}")+","+extra+"}")) == nil {
				t.Fatalf("accepted %s", extra)
			}
		}
		for _, mode := range []aitool.PermissionMode{aitool.PermissionAsk, aitool.PermissionAuto, aitool.PermissionFull} {
			if ask, auto := mode.Confirmation(*d); !ask || auto {
				t.Fatal(verb, mode)
			}
		}
		if d.VisibleToActor(auth.MustFromContext(workflowActor("t", "workflow.get"))) {
			t.Fatal("missing write permission", verb)
		}
	}
	for _, verb := range []string{"catalog_search", "catalog_describe", "inspect", "validate", "apply", "create", "publish", "set_enabled", "update", "delete", "trigger_create", "credential_create"} {
		id := "workflow." + verb
		act, _ := a.Actions.Get(id)
		if wf.NodeAllowed(act.Meta, wf.ExecutionPolicy{AllowWrite: true, AllowDestructive: true}) == nil {
			t.Fatal("action node accepted", id)
		}
		d, err := provider.Get(context.Background(), "action:"+id)
		if err != nil {
			continue
		}
		actor := auth.MustFromContext(workflowActor("t", "*"))
		actor.WorkflowRunID = "run"
		actor.WorkflowNodeRunID = "node"
		if d.VisibleToActor(actor) {
			t.Fatal("embedded agent can discover", id)
		}
		actor.WorkflowRunID = ""
		actor.WorkflowNodeRunID = ""
		actor.Principal = auth.PrincipalRef{Kind: auth.PrincipalKindRun, ID: "run"}
		actor.ClientSurface = auth.RunSurface
		if d.VisibleToActor(actor) {
			t.Fatal("Run principal can discover", id)
		}
	}
	const tool = "action:workflow.publish"
	bound := aitool.WithApprovedImpact(context.Background(), tool, "digest", time.Now().Add(time.Minute))
	if !aitool.MatchesApprovedImpact(bound, tool, "digest") || aitool.MatchesApprovedImpact(bound, tool, "other") || aitool.MatchesApprovedImpact(bound, "action:workflow.set_enabled", "digest") || aitool.MatchesApprovedImpact(aitool.WithApprovedImpact(bound, tool, "digest", time.Now().Add(-time.Minute)), tool, "digest") {
		t.Fatal("impact binding or expiry")
	}
}

// Continue the global assistant's real search/load/execute/approve fixture with
// its saved, disabled revision-2 draft. Each approval reloads its stored card.
func testWorkflowDeploymentLifecycle(t *testing.T, a *app.App, svc *ai.ToolService, ctx context.Context, scope string) {
	t.Helper()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(a.DB.AutoMigrate(&studio.WorkflowTrigger{}, &studio.WorkflowRun{}))
	check(a.Principals.Register(workflowAuthorization{}))
	check(i18n.LoadDir("../i18n"))
	ctx = i18n.WithLang(ctx, i18n.LangZhCN)
	actor := auth.MustFromContext(ctx)
	actor.Permissions = []string{"*"}
	query := tenant.GuardedDB(a.DB).WithContext(ctx)
	actionCall := func(verb, raw string) any {
		t.Helper()
		v, err := a.Actions.Invoke(ctx, "workflow."+verb, json.RawMessage(raw))
		check(err)
		return v
	}
	detail := func() studio.Detail { return actionCall("get", `{"code":"story"}`).(studio.Detail) }
	pending := func(verb string, rev int, extra string) (ai.ToolConfirmation, error) {
		loaded, err := svc.Load(ctx, ai.ToolLoadRequest{ScopeID: scope, ToolIDs: []string{"action:workflow." + verb}})
		if err != nil {
			return ai.ToolConfirmation{}, err
		}
		tools := loaded.(ai.ToolLoadResponse).Tools
		if len(tools) != 1 {
			return ai.ToolConfirmation{}, fmt.Errorf("tool unavailable: %s", verb)
		}
		v, err := svc.Execute(ctx, ai.ToolExecuteRequest{Handle: tools[0].Handle, ToolCallID: uuid.NewString(), Arguments: json.RawMessage(fmt.Sprintf(`{"code":"story","revision":%d%s}`, rev, extra))})
		if err != nil {
			return ai.ToolConfirmation{}, err
		}
		c := v.(*aitool.Result).Data.(ai.ToolConfirmation)
		if c.Presentation == nil || c.Presentation.ImpactHash == "" {
			t.Fatal("unbound confirmation", verb)
		}
		return c, nil
	}
	preview := func(verb string, rev int, extra string) ai.ToolConfirmation {
		t.Helper()
		c, err := pending(verb, rev, extra)
		check(err)
		return c
	}
	approve := func(c ai.ToolConfirmation, want bool) *aitool.Result {
		t.Helper()
		v, err := svc.Approve(ctx, ai.ToolConfirmationRequest{ID: c.ID})
		if err != nil {
			if want {
				t.Fatal(err)
			}
			return nil
		}
		r := v.(*aitool.Result)
		if (r.Status == "completed") != want {
			t.Fatalf("approval status %s: %s", r.Status, r.ErrorCategory)
		}
		return r
	}
	result := func(c ai.ToolConfirmation) studio.DeploymentResult {
		t.Helper()
		r := approve(c, true)
		var out studio.DeploymentResult
		raw, err := json.Marshal(r.Data)
		check(err)
		check(json.Unmarshal(raw, &out))
		return out
	}
	if _, err := pending("set_enabled", 2, `,"enabled":true`); err == nil {
		t.Fatal("activated unpublished draft")
	}
	c := preview("publish", 2, "")
	_, err := svc.Reject(ctx, ai.ToolConfirmationRequest{ID: c.ID})
	check(err)
	if d := detail(); d.Revision != 2 || d.PublishedVersionID != nil {
		t.Fatal("rejection wrote draft")
	}
	c = preview("publish", 2, "")
	actor.Permissions = []string{"workflow.get"}
	approve(c, false)
	actor.Permissions = []string{"*"}
	approveCross := *actor
	approveCross.TenantID = "other"
	if _, err := svc.Approve(auth.WithContext(ctx, &approveCross), ai.ToolConfirmationRequest{ID: c.ID}); err == nil {
		t.Fatal("cross-tenant approval")
	}
	// Edit after preview, then check the old confirmation cannot mutate revision 3.
	actionCall("update", `{"code":"story","revision":2,"name":"Updated"}`)
	approve(c, false)
	c = preview("publish", 3, "")
	// A completed trial can change the displayed impact without editing the
	// workflow. Only a new confirmation may authorize that updated evidence.
	if !strings.Contains(fmt.Sprint(c.Presentation.Details), "未测试") {
		t.Fatal("missing untested state")
	}
	d0 := detail()
	trial := studio.WorkflowRun{ID: uuid.NewString(), WorkflowID: d0.ID, VersionID: d0.Version.ID, DraftRevision: &d0.Revision, TriggerSource: studio.DraftDebug, RunSnapshot: studio.RunSnapshot{Status: studio.Failed, StartedAt: time.Now().UTC()}}
	check(query.Create(&trial).Error)
	approve(c, false)
	if detail().Revision != 3 {
		t.Fatal("changed impact committed")
	}
	c = preview("publish", 3, "")
	if !strings.Contains(fmt.Sprint(c.Presentation.Details), "测试失败") {
		t.Fatal("missing failed trial")
	}
	check(query.Model(&studio.WorkflowRun{}).Where("id = ?", trial.ID).Update("status", studio.Succeeded).Error)
	c = preview("publish", 3, "")
	if !strings.Contains(fmt.Sprint(c.Presentation.Details), "同修订测试成功") {
		t.Fatal("missing revision-bound success")
	}
	out := result(c)
	if out.Enabled || out.PublishedVersion != 1 || out.Revision != 4 || out.EditPath == "" {
		t.Fatal(out)
	}
	approve(c, false)
	d := detail()
	if d.Enabled || d.Revision != 4 || d.PublishedVersionID == nil {
		t.Fatal(d.Workflow)
	}
	var record audit.Record
	check(a.DB.Where("tenant_id = ? AND action_id = ? AND tool_invocation_id = ? AND result = ?", actor.TenantID, "workflow.publish", c.InvocationID, "success").First(&record).Error)
	if record.ResourceID != d.ID || !strings.Contains(record.Summary, "published_version=1") || strings.Contains(record.Summary, "graph") {
		t.Fatal(record.Summary)
	}
	t.Logf("publish: revision 3 -> 4, version 0 -> 1, enabled=false; audit %s", record.Summary)
	out = result(preview("set_enabled", 4, `,"enabled":true`))
	if !out.Enabled || out.PublishedVersion != 1 || out.Revision != 5 {
		t.Fatal(out)
	}
	const eventGraph = `{"schema_version":1,"nodes":[{"id":"start","type":"trigger.action_event","position":{"x":0,"y":0},"config":{"action_id":"workflow.run","filters":{"$input/action_id":"private-filter"}}}],"edges":[]}`
	actionCall("update", `{"code":"story","revision":5,"graph_json":`+eventGraph+`}`)
	if d2 := detail(); *d2.PublishedVersionID != *d.PublishedVersionID || d2.Version.Number != 2 {
		t.Fatal("draft changed production")
	}
	c = preview("publish", 6, "")
	card, _ := json.Marshal(c.Presentation)
	if !strings.Contains(string(card), "workflow.run") || strings.Contains(string(card), "private-filter") {
		t.Fatal("event preview omitted source or leaked filter")
	}
	// Database-level binding failure after preflight must roll back the parent
	// CAS, draft publication and attachment transaction.
	check(a.DB.Exec("ALTER TABLE workflow_triggers ADD CONSTRAINT reject_fixture_binding CHECK (action_id <> 'workflow.run')").Error)
	approve(c, false)
	check(a.DB.Exec("ALTER TABLE workflow_triggers DROP CONSTRAINT reject_fixture_binding").Error)
	if failed := detail(); failed.Revision != 6 || failed.Version.Status != studio.Draft || *failed.PublishedVersionID != *d.PublishedVersionID {
		t.Fatal("partial publication")
	}
	out = result(preview("publish", 6, ""))
	if !out.Enabled || out.PublishedVersion != 2 || len(out.Bindings) != 1 || !out.Bindings[0].Active {
		t.Fatal(out)
	}
	var binding studio.WorkflowTrigger
	check(query.First(&binding, "workflow_id = ?", d.ID).Error)
	actionCall("trigger_set_enabled", fmt.Sprintf(`{"code":"story","revision":7,"trigger_id":%q,"enabled":false}`, binding.ID))
	actionCall("update", `{"code":"story","revision":8,"graph_json":`+eventGraph+`}`)
	c = preview("publish", 9, "")
	card, _ = json.Marshal(c.Presentation)
	if !strings.Contains(string(card), "重新启用") {
		t.Fatal("missing binding reactivation")
	}
	out = result(c)
	if len(out.Bindings) != 1 || !out.Bindings[0].Active {
		t.Fatal(out)
	}
	out = result(preview("set_enabled", 10, `,"enabled":false`))
	if out.Enabled || out.PublishedVersion != 3 || len(out.Bindings) != 1 || !out.Bindings[0].Enabled || out.Bindings[0].Active {
		t.Fatal(out)
	}
	actionCall("update", `{"code":"story","revision":11,"graph_json":{"schema_version":1,"nodes":[{"id":"start","type":"trigger.manual","position":{"x":0,"y":0},"config":{}}],"edges":[]}}`)
	out = result(preview("publish", 12, ""))
	if out.Enabled || len(out.Bindings) != 0 || out.PublishedVersion != 4 || out.Revision != 13 {
		t.Fatal(out)
	}
	t.Log("event publication: v2 bound -> v3 reactivated -> stopped with retained binding -> v4 manual, zero bindings")
}
