package webreading

import (
	"context"
	"encoding/json"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/webreader"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

type nodeConfig struct {
	WaiveConfirmation bool              `json:"waive_confirmation,omitempty" title:"允许使用阿里云时外发网页地址并付费读取"`
	Arguments         nodeArguments     `json:"arguments,omitempty" title:"阅读参数"`
	Mapping           map[string]string `json:"mapping,omitempty" title:"输入字段映射"`
}

// URL may come entirely from mapping. The bound Action validates the resolved
// Request; requiring a literal URL here would reject valid mapped graphs.
type nodeArguments struct {
	URL  string `json:"url,omitempty" validate:"omitempty,max=4096" title:"网页地址"`
	Mode string `json:"mode,omitempty" validate:"omitempty,oneof=article full" title:"阅读模式"`
}

// Register binds the node to the Action invocation path. Both API and Worker
// consume this registration via the same Host composition and process-wide render limit.
func Register(a *app.App, reader webreader.Service) error {
	if reader == nil {
		reader = webreader.NewRouter(a.SettingValues, nil)
	}
	if err := a.RegisterAction(action.Action{
		ID: ActionID,
		Meta: action.Metadata{
			Capability: "ai", Access: action.AccessAuthenticated, Surface: auth.RealmTenant,
			PrincipalKinds: []auth.PrincipalKind{auth.PrincipalKindAccount}, ClientSurfaces: []string{auth.TenantConsoleSurface, auth.RunSurface},
			Name: "阅读公开网页", NameKey: "action.ai.web_read.name", Description: "读取公开网页并返回不可信 Markdown 参考资料", DescriptionKey: "action.ai.web_read.description",
			AI: &action.AIMeta{ExclusionReason: action.AIExcludeInternalRuntime, Risk: "medium", SideEffect: "paid", RequiresConfirmation: true, InputSchema: action.InputSchemaFor[webreader.Request](), OutputSchema: action.SchemaFor[webreader.Result]()},
		},
		Handler: action.JSON(func(ctx context.Context, request webreader.Request) (any, error) {
			ac := auth.MustFromContext(ctx)
			authorized := ac.WorkflowRunID != "" && ac.WorkflowNodeRunID != "" && workflow.PaidAuthorized(ctx, ActionID)
			result, err := read(ctx, reader, request, authorized)
			if err != nil {
				return nil, errs.ValidationKey("ai.web_read.failed", "网页读取失败，请核对公开 HTTPS 地址、网页类型及大小。"+providerSuffix(err))
			}
			return result, nil
		}),
	}); err != nil {
		return err
	}
	return a.WorkflowNodes.RegisterExtension("ai", workflow.NodeType{
		ID: NodeType, Title: "阅读网页", TitleKey: "workflow.node.ai.web_read.title", Description: "读取公开网页，输出为不可信参考资料", DescriptionKey: "workflow.node.ai.web_read.description", Category: "action",
		ConfigSchema: action.SchemaFor[nodeConfig](), OutputSchema: action.SchemaFor[webreader.Result](),
	}, workflow.Extension{ActionID: ActionID, Paid: true, RequiresPayment: func(ctx context.Context) bool { return requiresPayment(ctx, reader) }, Execute: func(_ context.Context, _ workflow.Node, input json.RawMessage, invoke workflow.InvokeAction) (json.RawMessage, error) {
		return invoke(input)
	}})
}
