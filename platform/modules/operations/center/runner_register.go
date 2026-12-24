package center

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/codeset"
	"github.com/yzxingtu2026/ainp/platform/framework/config"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/menu"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
	protocol "github.com/yzxingtu2026/ainp/platform/framework/sandboxrunner"
	"github.com/yzxingtu2026/ainp/platform/modules/operations/runners"
)

type tokenName struct {
	Name string `json:"name" validate:"required,max=128"`
}
type runnerID struct {
	ID string `json:"id" validate:"required,uuid"`
}
type issuedSecret struct {
	Token string `json:"token"`
}

func registerRunnerActions(a *app.App) error {
	var apiBase string
	var cfg config.SandboxRunnerConfig
	if a.Config != nil {
		cfg = a.Config.SandboxRunner
		if a.Config.MCP.BaseURL != "" {
			apiBase = strings.TrimRight(a.Config.MCP.BaseURL, "/") + auth.RunPrefix
		}
	}
	svc, err := runners.New(a.DB, a.Auditor, cfg.TTL())
	if err != nil {
		return err
	}
	if err := a.Principals.Register(svc); err != nil {
		return err
	}
	if err := a.ClientSurfaces.Register(auth.ClientSurface{ID: auth.RunSurface, Audience: auth.RunAudience, PathPrefix: auth.RunPrefix, PrincipalKinds: []auth.PrincipalKind{auth.PrincipalKindRun}}); err != nil {
		return err
	}
	svc.ConfigureJobs(runners.JobOptions{
		Config: cfg, Cipher: a.CredentialCipher, Settings: a.SettingValues, Registry: a.Settings,
		APIBase: apiBase, Tokens: a.Tokens, Principals: a.Principals, Actions: a.Actions,
		Events:         func() protocol.RunEvents { return a.SandboxRunEvents },
		WorkflowEvents: func() protocol.RunEvents { return a.WorkflowSandboxEvents },
	})
	a.SandboxJobs = svc
	if err := a.RegisterCodeSet(codeset.CodeSet{Key: "operations.sandbox_job_status", Name: "沙箱作业状态", NameKey: "codeset.operations.sandbox_job_status.name", Surface: auth.RealmTenant, Permission: "operations.runner_job_list", Items: []codeset.CodeItem{
		{Value: protocol.Queued, LabelKey: "codeset.operations.sandbox_job_status.queued", Semantic: codeset.SemanticMuted},
		{Value: protocol.Running, LabelKey: "codeset.operations.sandbox_job_status.running", Semantic: codeset.SemanticInfo},
		{Value: protocol.Completed, LabelKey: "codeset.operations.sandbox_job_status.completed", Semantic: codeset.SemanticSuccess},
		{Value: protocol.Failed, LabelKey: "codeset.operations.sandbox_job_status.failed", Semantic: codeset.SemanticDanger},
		{Value: protocol.Cancelled, LabelKey: "codeset.operations.sandbox_job_status.cancelled", Semantic: codeset.SemanticWarning},
	}}); err != nil {
		return err
	}
	a.RunnerDirectory = svc
	a.SweepRunners = func(ctx context.Context) error {
		if err := svc.Sweep(ctx); err != nil {
			return err
		}
		return svc.SweepJobs(ctx)
	}
	prior := a.OnHTTP
	a.OnHTTP = func(engine *gin.Engine) {
		if prior != nil {
			prior(engine)
		}
		svc.RegisterHTTP(engine)
	}

	create := action.JSON(func(ctx context.Context, req tokenName) (any, error) {
		name := strings.TrimSpace(req.Name)
		if name == "" {
			return operationIDResult{}, errs.New(errs.CodeValidation, "name required")
		}
		row, err := svc.CreateToken(ctx, name)
		markRunnerResource(ctx, "sandbox_runner_token", row.ID)
		return operationIDResult{ID: row.ID}, err
	})
	issue := action.JSON(func(ctx context.Context, req runnerID) (any, error) {
		markRunnerResource(ctx, "sandbox_runner_token", req.ID)
		secret, err := svc.Issue(ctx, req.ID)
		return issuedSecret{secret}, err
	})
	mutate := func(kind string, fn func(context.Context, string) error) action.Handler {
		return action.JSON(func(ctx context.Context, req runnerID) (any, error) {
			markRunnerResource(ctx, kind, req.ID)
			return operationIDResult{req.ID}, fn(ctx, req.ID)
		})
	}

	idSchema := action.InputSchemaFor[runnerID]()
	listSchema := action.InputSchemaFor[pagination.Request]()
	const ops = "runner_operations"
	const credentials = "runner_configuration"
	for _, spec := range []struct {
		id, path, title, description, group string
		handler                             action.Handler
		input, output                       json.RawMessage
		write                               bool
	}{
		{"runner_job_list", "jobs/list", "作业记录", "查询当前租户的作业状态、完整执行命令和原始输出", ops, action.JSON(func(ctx context.Context, page runners.JobPageRequest) (any, error) { return svc.Jobs(ctx, page) }), action.InputSchemaFor[runners.JobPageRequest](), action.SchemaFor[pagination.Result[protocol.JobRecord]](), false},
		{"runner_get", "get", "执行器详情", "查询执行器状态、凭据前缀和历史任务统计", ops, action.JSON(func(ctx context.Context, req runnerID) (any, error) { return svc.Node(ctx, req.ID) }), idSchema, action.SchemaFor[runners.NodeDetail](), false},
		{"runner_list", "list", "运行器列表", "查询节点、协议和当前在线状态", ops, action.JSON(func(ctx context.Context, page pagination.Request) (any, error) { return svc.Nodes(ctx, page) }), listSchema, action.SchemaFor[runners.NodePage](), false},
		{"runner_delete", "delete", "删除执行器", "删除离线且无未完成作业的执行器，同时吊销凭据并保留历史作业；按名称指定此执行器的工作流将不再派发", ops, mutate("sandbox_runner", svc.Delete), idSchema, action.SchemaFor[operationIDResult](), true},
		{"runner_force_offline", "force-offline", "强制下线", "停止指定节点继续发送心跳", ops, mutate("sandbox_runner", svc.ForceOffline), idSchema, action.SchemaFor[operationIDResult](), true},
		{"runner_token_list", "tokens/list", "凭据列表", "查询脱敏凭据和吊销状态", credentials, action.JSON(func(ctx context.Context, page pagination.Request) (any, error) { return svc.Tokens(ctx, page) }), listSchema, action.SchemaFor[pagination.Result[runners.Token]](), false},
		{"runner_token_create", "tokens/create", "生成新密钥", "创建节点凭据，由签发人在后台一次性领取密钥", credentials, create, action.InputSchemaFor[tokenName](), action.SchemaFor[operationIDResult](), true},
		{"runner_token_issue", "tokens/issue", "领取密钥", "一次性领取本人创建的节点凭据", credentials, issue, idSchema, nil, true},
		{"runner_token_revoke", "tokens/revoke", "吊销凭据", "吊销凭据并将关联节点下线", credentials, mutate("sandbox_runner_token", svc.Revoke), idSchema, action.SchemaFor[operationIDResult](), true},
	} {
		id := "operations." + spec.id
		ai := readAIMeta(spec.description, spec.title, spec.description, "已返回当前租户的查询结果", spec.input, spec.output, "节点治理")
		if spec.write {
			ai = mutationAIMeta(spec.description, spec.title, spec.description, "节点治理操作已完成", "high", "write", spec.input, spec.output, "节点治理")
		}
		group := "operations." + spec.group
		groupName := "沙箱节点运维"
		if spec.group == credentials {
			groupName = "沙箱节点配置"
		}
		m := action.Metadata{Capability: "operations", Name: spec.title, NameKey: "action." + id + ".name", Description: spec.description, DescriptionKey: "action." + id + ".description", PermissionGroup: group, PermissionGroupName: groupName, PermissionGroupNameKey: "permission_group." + group, Audit: &spec.write, AI: ai, HTTP: &action.HTTPMeta{Method: "POST", Path: "/api/v1/operations/runners/" + spec.path}}
		switch spec.id {
		case "runner_get":
			m.Permission = "operations.runner_list"
		case "runner_delete":
			ai.SideEffect = "destructive"
			m.Idempotency = &action.IdempotencyMeta{Mode: "optional"}
		case "runner_token_create":
			m.CompletionFields.Input = []string{"name"}
			ai.Operation = action.AIOperationCreate
			ai.Batch = &action.AIBatchMeta{Mode: action.AIBatchSingleOnly, Reason: action.AIBatchReasonDomainSingleItem}
			m.Idempotency = &action.IdempotencyMeta{Mode: "required"}
		case "runner_token_issue":
			m.Permission = "operations.runner_token_create"
			m.AI = action.ExcludeFromAI(action.AIExcludeSensitiveCredential)
		}
		m.CompletionFields.Resource = m.EmitsCompletion()
		if err := a.RegisterAction(action.Action{ID: id, Meta: m, Handler: spec.handler}); err != nil {
			return err
		}
		if spec.id == "runner_list" {
			if err := a.RegisterMenu(menu.Menu{ID: "ai.runners", ParentID: "ai.root", Type: menu.TypeMenu, Title: "AI运行器", TitleKey: "menu.ai.runners.title", Icon: "mdi:console-network-outline", Path: "/ai/runners", Component: "ai/runners", Permission: id, BindAction: id, Module: "operations", Order: 7}); err != nil {
				return err
			}
		} else if spec.id == "runner_get" {
			if err := a.RegisterMenu(menu.Menu{ID: "ai.runner_detail", ParentID: "ai.root", Type: menu.TypeMenu, Title: spec.title, TitleKey: "action." + id + ".name", Icon: "mdi:console-network-outline", Path: "/ai/runners/:id", Component: "ai/runner-detail", Permission: m.Permission, BindAction: id, Module: "operations", HideInMenu: true}); err != nil {
				return err
			}
		} else if spec.id != "runner_token_issue" {
			if err := a.RegisterMenu(menu.Menu{ID: "ai.runners." + spec.id, ParentID: "ai.runners", Type: menu.TypeButton, Title: spec.title, TitleKey: "action." + id + ".name", Permission: id, BindAction: id, Module: "operations"}); err != nil {
				return err
			}
		}
	}
	return nil
}
func markRunnerResource(ctx context.Context, kind, id string) {
	ac := auth.MustFromContext(ctx)
	ac.AuditResourceType = kind
	ac.AuditResourceID = id
}
