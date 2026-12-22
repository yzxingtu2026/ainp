package websearch

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	search "github.com/yzxingtu2026/ainp/platform/framework/websearch"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

type nodeConfig struct {
	WaiveConfirmation bool              `json:"waive_confirmation" validate:"required" title:"允许外发搜索词并付费搜索，回读时允许外发网址并付费读取"`
	Arguments         nodeArguments     `json:"arguments,omitempty" title:"搜索参数"`
	Mapping           map[string]string `json:"mapping,omitempty" title:"输入字段映射"`
}

// Query may be supplied entirely by mapping. Validate the resolved DTO in the Action.
type nodeArguments struct {
	Query          string `json:"query,omitempty" validate:"omitempty,max=500" title:"搜索词"`
	Count          int    `json:"count,omitempty" validate:"omitempty,min=1,max=20" title:"结果条数"`
	Freshness      string `json:"freshness,omitempty" validate:"omitempty,oneof=day week month year" title:"最近时间范围"`
	Site           string `json:"site,omitempty" validate:"omitempty,max=253" title:"限定域名"`
	IncludeContent bool   `json:"include_content,omitempty" title:"回读正文"`
}

func Register(a *app.App, service search.Service) error {
	if service == nil {
		return errors.New("web search service is required")
	}
	if err := a.RegisterAction(action.Action{ID: ActionID, Meta: action.Metadata{
		Capability: "ai", Access: action.AccessAuthenticated, Surface: auth.RealmTenant,
		PrincipalKinds: []auth.PrincipalKind{auth.PrincipalKindAccount}, ClientSurfaces: []string{auth.TenantConsoleSurface, auth.RunSurface},
		Name: "联网搜索", NameKey: "action.ai.web_search.name", Description: "付费搜索公开网页，结果仅作不可信参考", DescriptionKey: "action.ai.web_search.description",
		AI: &action.AIMeta{ExclusionReason: action.AIExcludeInternalRuntime, Risk: "medium", SideEffect: "paid", RequiresConfirmation: true, InputSchema: action.InputSchemaFor[search.Request](), OutputSchema: action.SchemaFor[search.Result]()},
	}, Handler: action.JSON(func(ctx context.Context, req search.Request) (any, error) {
		ac := auth.MustFromContext(ctx)
		if ac.WorkflowRunID == "" || ac.WorkflowNodeRunID == "" {
			return nil, errs.NewKey(errs.CodeForbidden, "common.forbidden", "仅允许已授权的工作流节点调用")
		}
		result, err := service.Search(ctx, req)
		if err != nil {
			key, msg := message(err)
			return nil, errs.ValidationKey(key, msg+providerSuffix(err))
		}
		return result, nil
	})}); err != nil {
		return err
	}
	return a.WorkflowNodes.RegisterExtension("ai", workflow.NodeType{
		ID: NodeType, Title: "联网搜索", TitleKey: "workflow.node.ai.web_search.title", Description: "向外部供应商付费搜索，输出为不可信参考资料", DescriptionKey: "workflow.node.ai.web_search.description", Category: "action",
		ConfigSchema: action.SchemaFor[nodeConfig](), OutputSchema: action.SchemaFor[search.Result](),
	}, workflow.Extension{ActionID: ActionID, Paid: true, Execute: func(_ context.Context, _ workflow.Node, input json.RawMessage, invoke workflow.InvokeAction) (json.RawMessage, error) {
		return invoke(input)
	}})
}
