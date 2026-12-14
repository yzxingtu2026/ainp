package tests

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/system/settings"
)

func TestWorkflowNodeAllowed(t *testing.T) {
	for _, write := range []bool{false, true} {
		for _, destructive := range []bool{false, true} {
			policy := workflow.ExecutionPolicy{AllowWrite: write, AllowDestructive: destructive}
			for effect, want := range map[string]bool{"none": true, "read": true, "write": write, "destructive": write && destructive, "paid": false, "external": false, "": false} {
				for _, risk := range []string{"low", "medium", "high", "critical", ""} {
					meta := action.Metadata{AI: &action.AIMeta{Risk: risk, SideEffect: effect, RequiresConfirmation: true}}
					err := workflow.NodeAllowed(meta, policy)
					if (err == nil) != (want && (risk == "low" || risk == "medium")) {
						t.Fatalf("%+v risk=%s effect=%s: %v", policy, risk, effect, err)
					}
					if action.RunSafe(meta) {
						t.Fatal("confirmation-required action passed sandbox policy")
					}
				}
			}
		}
	}
}

func TestWorkflowNodeDenialMessages(t *testing.T) {
	if err := i18n.LoadDir("../i18n"); err != nil {
		t.Fatal(err)
	}
	open := workflow.ExecutionPolicy{AllowWrite: true, AllowDestructive: true}
	for _, tc := range []struct {
		meta action.Metadata
		key  string
	}{
		{action.Metadata{}, "workflow.node_risk_denied"},
		{action.Metadata{AI: &action.AIMeta{Risk: "high", SideEffect: "write"}}, "workflow.node_risk_denied"},
		{action.Metadata{Access: action.AccessPublic}, "workflow.node_public_denied"},
		{action.Metadata{AI: &action.AIMeta{Risk: "medium", SideEffect: "external"}}, "workflow.node_side_effect_denied"},
	} {
		err := workflow.NodeAllowed(tc.meta, open)
		e, ok := errs.AsAppError(err)
		if !ok || e.Code != errs.CodeValidation || e.Key() != tc.key {
			t.Fatalf("expected %s, got %v", tc.key, err)
		}
		zh, en := i18n.T("zh-CN", tc.key), i18n.T("en", tc.key)
		if zh != e.Message || en == tc.key || en == zh || en == "" {
			t.Fatalf("invalid translations for %s: %q / %q", tc.key, zh, en)
		}
	}
}

type workflowPolicyStore struct {
	emptySettingStore
	tenants map[string]*setting.StoredValue
}

func (s workflowPolicyStore) Get(_ context.Context, tenant, key string) (*setting.StoredValue, error) {
	if key != workflow.SettingExecutionPolicy || tenant == "unavailable" {
		return nil, errors.New("setting unavailable")
	}
	return s.tenants[tenant], nil
}

func TestWorkflowExecutionPolicySettings(t *testing.T) {
	a := app.New(nil, nil, nil, nil)
	if err := settings.RegisterExampleSettings(a); err != nil {
		t.Fatal(err)
	}
	store := workflowPolicyStore{tenants: make(map[string]*setting.StoredValue)}
	provider := setting.NewProvider(a.Settings, store)
	def, ok := a.Settings.GetDefinition(workflow.SettingExecutionPolicy)
	if !ok || def.CategoryKey != "workflow" || def.Scope != setting.ScopeTenant || def.Permission != settings.ActionSettingList {
		t.Fatal(def)
	}
	ctx := workflowActor("tenant-a", "*")
	read := func(ctx context.Context) workflow.ExecutionPolicy {
		t.Helper()
		p, err := workflow.ReadExecutionPolicy(ctx, provider)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if p := read(ctx); !p.AllowWrite || p.AllowDestructive {
		t.Fatal(p)
	}
	// Prime the ordinary provider cache before changing the backing store from another process.
	if _, err := provider.Get(ctx, "tenant-a", def.Key); err != nil {
		t.Fatal(err)
	}
	values := map[string]any{"allow_write": false, "allow_destructive": true}
	store.tenants["tenant-a"] = &setting.StoredValue{SchemaVersion: 1, Values: values}
	meta := action.Metadata{AI: &action.AIMeta{Risk: "medium", SideEffect: "destructive"}}
	if err := workflow.NodeAllowed(meta, read(ctx)); err == nil || !strings.Contains(err.Error(), "允许工作流执行写入/更新动作") {
		t.Fatalf("stale write authorization: %v", err)
	}
	if setting.IsFieldVisible(def, values, "allow_destructive") {
		t.Fatal("delete switch visible with writes disabled")
	}
	if p := read(workflowActor("tenant-b", "*")); !p.AllowWrite || p.AllowDestructive {
		t.Fatal(p)
	}
	values["allow_write"] = true
	if !setting.IsFieldVisible(def, values, "allow_destructive") || workflow.NodeAllowed(meta, read(ctx)) != nil {
		t.Fatal("delete switch did not enable")
	}
	delete(values, "allow_destructive")
	if err := workflow.NodeAllowed(meta, read(ctx)); err == nil || !strings.Contains(err.Error(), "允许工作流执行删除类动作") {
		t.Fatal(err)
	}
	values["allow_write"] = "true"
	for _, tenant := range []string{"tenant-a", "unavailable", ""} {
		if _, err := workflow.ReadExecutionPolicy(workflowActor(tenant), provider); err == nil {
			t.Fatalf("invalid policy allowed: %s", tenant)
		}
	}
}

func TestWorkflowNativeActionGrant(t *testing.T) {
	a := app.New(nil, nil, nil, nil)
	calls := 0
	meta := action.Metadata{Capability: "demo", Name: "写入测试", AI: &action.AIMeta{Risk: "medium", SideEffect: "write", RequiresConfirmation: true, ExclusionReason: action.AIExcludePendingSafetyReview}}
	for _, id := range []string{"demo.write", "demo.other"} {
		if err := a.Actions.Register(action.Action{ID: id, Meta: meta, Handler: func(context.Context, json.RawMessage) (any, error) { calls++; return nil, nil }}); err != nil {
			t.Fatal(err)
		}
	}
	ctx := workflowActor("tenant-a", "*")
	ac := auth.MustFromContext(ctx)
	ac.WorkflowRunID, ac.WorkflowNodeRunID = "run", "node"
	ac.ActionScope = []string{"demo.write"}
	policy := workflow.ExecutionPolicy{AllowWrite: true}
	if _, err := a.Actions.InvokeWorkflowNode(ctx, "demo.write", nil); err == nil {
		t.Fatal("missing execution policy allowed write")
	}
	a.Actions.SetWorkflowNodePolicy(func(_ context.Context, m action.Metadata) error { return workflow.NodeAllowed(m, policy) })
	if _, err := a.Actions.InvokeWorkflowNode(ctx, "demo.write", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Actions.Invoke(ctx, "demo.write", nil); err == nil {
		t.Fatal("ordinary scoped invocation allowed write")
	}
	if _, err := a.Actions.InvokeWorkflowNode(ctx, "demo.other", nil); err == nil {
		t.Fatal("scope expanded")
	}
	ac.Permissions = nil
	if _, err := a.Actions.InvokeWorkflowNode(ctx, "demo.write", nil); err == nil {
		t.Fatal("revoked permission allowed")
	}
	ac.Permissions = []string{"*"}
	policy.AllowWrite = false
	if _, err := a.Actions.InvokeWorkflowNode(ctx, "demo.write", nil); err == nil {
		t.Fatal("policy not rechecked")
	}
	ac.Principal = auth.PrincipalRef{Kind: auth.PrincipalKindRun, ID: "run"}
	policy.AllowWrite = true
	if _, err := a.Actions.InvokeWorkflowNode(ctx, "demo.write", nil); err == nil || calls != 1 {
		t.Fatalf("sandbox write or unintended invocation: calls=%d err=%v", calls, err)
	}
}
