package studio

import (
	"context"
	"embed"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/capability"
	"github.com/yzxingtu2026/ainp/platform/framework/codeset"
	"github.com/yzxingtu2026/ainp/platform/framework/menu"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

//go:embed ai.workflows.zh-CN.md
var help embed.FS

type RevisionResult struct {
	Revision int64 `json:"revision" title:"修订号"`
}

func management[Output, Input any](verb, name, effect string, h action.TypedHandler[Input]) action.Action {
	id := "workflow." + verb
	mutation := effect != "read"
	ai := action.ExcludeFromAI(action.AIExcludePendingSafetyReview)
	ai.InputSchema = action.InputSchemaFor[Input]()
	ai.OutputSchema = action.SchemaFor[Output]()
	ai.SideEffect = effect
	ai.Risk = "low"
	ai.RequiresConfirmation = mutation
	if mutation {
		ai.Risk = "medium"
	}
	if effect == "destructive" {
		ai.Risk = "high"
	}
	meta := action.Metadata{Capability: "workflow", Name: name, NameKey: "action." + id + ".name", Description: name, DescriptionKey: "action." + id + ".description", HTTP: &action.HTTPMeta{Method: "POST", Path: "/api/v1/workflows/" + verb}, AI: ai, Audit: &mutation, PermissionGroup: "workflow.management", PermissionGroupName: "工作流管理", PermissionGroupNameKey: "permission_group.workflow.management"}
	switch verb {
	case "update", "delete", "trigger_create", "trigger_update", "trigger_set_enabled", "trigger_delete", "credential_create", "credential_delete", "connector_delete":
		ai.Risk = "high" // Management mutations cannot run through a delegated canvas Action.
	}
	if verb == "get" || verb == "list" {
		ai.ExposeTool = true
		ai.ExclusionReason = ""
		ai.ToolTitle = name
		ai.Summary = name + "，读取已发布版本的 input_schema 以准备 workflow.run 的参数"
		ai.HumanDescription = "按当前账号权限查看工作流及其已发布的输入字段"
		ai.ResultSummary = "返回工作流信息和已发布版本的 input_schema，未定义输入字段时为 null"
	}
	if verb == "list" {
		meta.PrincipalKinds = []auth.PrincipalKind{auth.PrincipalKindAccount, auth.PrincipalKindRun}
		meta.ClientSurfaces = []string{auth.TenantConsoleSurface, auth.RunSurface}
	}
	if mutation {
		meta.CompletionFields = completionFields(verb)
		meta.Idempotency = &action.IdempotencyMeta{Mode: "optional"}
	}
	return action.Action{ID: id, Handler: action.JSON(h), Meta: meta}
}

// completionFields lists only the scalar fields each mutation actually receives
// and returns, so a trigger cannot be bound to a path that never appears.
func completionFields(verb string) action.CompletionFields {
	switch verb {
	case "trigger_create":
		return action.CompletionFields{Resource: true, Input: []string{"code", "revision", "kind", "enabled"}, Output: []string{"revision", "trigger_id"}}
	case "trigger_update":
		return action.CompletionFields{Resource: true, Input: []string{"code", "revision", "trigger_id"}, Output: []string{"revision", "trigger_id"}}
	case "trigger_set_enabled":
		return action.CompletionFields{Resource: true, Input: []string{"code", "revision", "trigger_id", "enabled"}, Output: []string{"revision", "trigger_id"}}
	case "trigger_delete":
		return action.CompletionFields{Resource: true, Input: []string{"code", "revision", "trigger_id"}, Output: []string{"revision", "trigger_id"}}
	case "create":
		return action.CompletionFields{Resource: true, Input: []string{"code"}, Output: []string{"id", "revision"}}
	case "update", "delete", "publish":
		return action.CompletionFields{Resource: true, Input: []string{"code", "revision"}, Output: []string{"revision"}}
	case "run":
		return action.CompletionFields{Resource: true, Input: []string{"code"}, Output: []string{"id", "status", "trigger_source", "version_id", "workflow_id"}}
	case "credential_create", "credential_delete":
		return action.CompletionFields{Input: []string{"name"}, Output: []string{"name"}}
	case "run_cancel":
		return action.CompletionFields{Resource: true, Input: []string{"run_id"}, Output: []string{"id", "status"}}
	}
	return action.CompletionFields{}
}

func Register(a *app.App) error {
	if err := a.RegisterCapability(capability.Capability{ID: "workflow", Name: "工作流", NameKey: "capability.workflow.name", Module: "workflow", Icon: "mdi:workflow-outline", Description: "工作流管理", DescriptionKey: "capability.workflow.description"}); err != nil {
		return err
	}
	if err := a.RegisterCodeSet(codeset.CodeSet{Key: "workflow.version_status", NameKey: "codeset.workflow.version_status", Items: []codeset.CodeItem{
		{Value: Draft, LabelKey: "codeset.workflow.version_status.draft", Semantic: codeset.SemanticMuted, Order: 1},
		{Value: Published, LabelKey: "codeset.workflow.version_status.published", Semantic: codeset.SemanticSuccess, Order: 2},
	}}); err != nil {
		return err
	}
	if err := workflow.RegisterBuiltins(a.WorkflowNodes); err != nil {
		return err
	}
	s := Service{app: a, db: tenant.GuardedDB(a.DB), nodes: a.WorkflowNodes}
	if err := a.PageContexts.Register(editorPageType, editorResolver{&s}); err != nil {
		return err
	}
	if err := a.AttachmentPolicies.Register(versionMediaPolicy{}); err != nil {
		return err
	}
	a.WorkflowSandboxEvents = &s
	a.Actions.SetWorkflowNodePolicy(s.allowNodeAction)
	script := management[bool]("script_execute", "执行工作流脚本", "write", func(context.Context, struct{}) (any, error) { return true, nil })
	script.Meta.HTTP = nil // Registers the assignable permission. Dispatch is worker-only.
	draft := management[WorkflowRun]("draft_run", "试运行草稿", "write", s.DraftRun)
	draft.Meta.Permission = "workflow.update"
	draft.Meta.AI = action.ExcludeFromAI(action.AIExcludeInternalRuntime)
	draft.Meta.AI.InputSchema = action.InputSchemaFor[DraftRunRequest]()
	draft.Meta.AI.OutputSchema = action.SchemaFor[WorkflowRun]()
	defs := []action.Action{script, draft,
		nodeDebugAction(&s),
		mediaResolveAction(&s),
		management[*NodeRunLatest]("node_run_latest", "最近节点运行", "read", s.NodeRunLatest),
		management[TriggerResult]("trigger_create", "创建触发器", "write", s.TriggerCreate),
		management[TriggerResult]("trigger_update", "更新触发器", "write", s.TriggerUpdate),
		management[TriggerResult]("trigger_set_enabled", "启停触发器", "write", s.TriggerEnable),
		management[TriggerResult]("trigger_delete", "删除触发器", "destructive", s.TriggerDelete),
		management[WorkflowTrigger]("trigger_get", "查看触发器", "read", s.TriggerGet),
		management[pagination.Result[WorkflowTrigger]]("trigger_list", "触发器列表", "read", s.TriggerList),
		runAction(&s),
		s.runGetAction(), s.cancelAction(), s.testRunAction(), s.debugAction(),
		s.traceAction(),
		s.createDraftAction(), s.applyAction(),
		management[RevisionResult]("update", "更新工作流", "write", s.Update),
		management[Detail]("get", "查看工作流", "read", s.Get),
		management[pagination.Result[Workflow]]("list", "工作流列表", "read", s.List),
		management[RevisionResult]("delete", "删除工作流", "destructive", s.Delete),
		s.publishAction(), s.setEnabledAction(),
		management[Catalog]("node_catalog", "节点目录", "read", catalog(a)),
		management[pagination.Result[WorkflowVersion]]("version_list", "版本历史", "read", s.Versions),
		management[pagination.Result[WorkflowRun]]("run_list", "运行历史", "read", s.Runs),
		management[pagination.Result[WorkflowNodeRun]]("node_run_list", "节点运行历史", "read", s.NodeRuns),
	}
	defs = append(defs, s.copilotActions()...)
	defs = append(defs, s.httpActions()...)
	defs = append(defs, s.connectorActions()...)
	for _, act := range defs {
		if err := a.RegisterAction(act); err != nil {
			return err
		}
	}
	for _, m := range []menu.Menu{
		{ID: "ai.workflows", ParentID: "ai.root", Title: "工作流", TitleKey: "menu.ai.workflows.title", Icon: "mdi:workflow-outline", Type: menu.TypeMenu, Path: "/ai/workflows", Component: "ai/workflows", Permission: "workflow.list", BindAction: "workflow.list", Module: "workflow", Order: 7},
		{ID: "ai.workflow_editor", ParentID: "ai.root", Title: "工作流编辑器", TitleKey: "menu.ai.workflow_editor.title", Icon: "mdi:application-edit-outline", Type: menu.TypeMenu, Path: "/ai/workflows/:code/edit", Component: "ai/workflow-editor", Permission: "workflow.get", BindAction: "workflow.get", Module: "workflow", HideInMenu: true, Immersive: true},
	} {
		if err := a.RegisterMenu(m); err != nil {
			return err
		}
	}
	for _, act := range defs {
		if err := a.RegisterMenu(menu.Menu{ID: act.ID + "_btn", ParentID: "ai.workflows", Title: act.Meta.Name, TitleKey: act.Meta.NameKey, Type: menu.TypeButton, BindAction: act.ID, Permission: act.Meta.PermissionCode(act.ID), Module: "workflow", HideInMenu: true}); err != nil {
			return err
		}
	}
	for _, id := range []string{"action:workflow.create", "action:workflow.apply"} {
		if err := a.ToolRegistry.RegisterConfirmationPresenter(id, aitool.ConfirmationPresenterFunc(draftConfirmation)); err != nil {
			return err
		}
	}
	for _, id := range []string{"action:workflow.test_run", "action:workflow.debug_node", "action:workflow.run"} {
		if err := a.ToolRegistry.RegisterConfirmationPresenter(id, aitool.BoundConfirmationPresenterFunc(s.runConfirmation)); err != nil {
			return err
		}
	}
	a.WorkflowTaskObserver = s.observeRun
	for _, id := range []string{"action:workflow.publish", "action:workflow.set_enabled"} {
		if err := a.ToolRegistry.RegisterConfirmationPresenter(id, aitool.BoundConfirmationPresenterFunc(s.deploymentConfirmation)); err != nil {
			return err
		}
	}
	if err := s.registerRuntime(); err != nil {
		return err
	}
	return a.PageHelp.Load(help, "*.md")
}
