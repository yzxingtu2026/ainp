package attachments

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/attachment"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
)

func RegisterActions(a *app.App, svc *AttachmentService) error {
	if err := a.Actions.RegisterReferenceResolver("system.owned_ready_attachments", action.ReferenceResolverFunc(svc.OwnedReadyReferences)); err != nil {
		return err
	}
	auditOn := true
	auditOff := false
	type def struct {
		ID, Path, Name, NameKey, Desc, DescKey string
		Permission                             string
		Audit                                  *bool
		Fn                                     func(context.Context, json.RawMessage) (any, error)
		AI                                     *action.AIMeta
	}
	actions := []def{
		{ActionAttachmentUploadPrepare, "/api/v1/system/attachments/upload/prepare", "附件上传准备", "action.system.attachment_upload_prepare.name", "创建 pending 附件并签发短时上传令牌", "action.system.attachment_upload_prepare.description", "", &auditOn, typedAction[attachmentPrepareRequest](svc.UploadPrepare), writeAIMeta("为当前用户创建待上传附件并签发短时一次性本人令牌；按返回的 method 向 upload_url 上传原始字节（raw 使用 PUT，multipart 使用 POST 和返回的 field_name），随后调用 system.attachment_bind 完成绑定。MCP 客户端可直接使用传输令牌，令牌不得转交他人；内部助手不能传输字节，应提示用户通过界面上传。", "准备附件上传", "准备当前用户的附件并返回短时一次性上传地址和令牌；上传成功后调用 system.attachment_bind 绑定附件", "附件上传已准备", "medium", action.InputSchemaFor[attachmentPrepareRequest](), action.SchemaFor[TransferPrepareView](), "附件", "准备上传", "上传附件")},
		{ActionAttachmentDownloadPrepare, "/api/v1/system/attachments/download/prepare", "附件下载准备", "action.system.attachment_download_prepare.name", "校验权限并签发短时下载令牌", "action.system.attachment_download_prepare.description", "", &auditOn, svc.DownloadPrepare, action.ExcludeFromAI(action.AIExcludeSensitiveCredential)},
		{ActionAttachmentBind, "/api/v1/system/attachments/bind", "绑定附件", "action.system.attachment_bind.name", "将附件绑定到业务资源", "action.system.attachment_bind.description", "", &auditOn, typedAction[attachmentBindRequest](svc.Bind), writeAIMeta(bindingToolSummary(svc.policies), "绑定附件到业务资源", "将当前用户上传的就绪附件绑定到有权访问的业务资源", "附件已绑定", "medium", action.InputSchemaFor[attachmentBindRequest](), action.SchemaFor[attachmentBindResult](), "附件", "绑定", "业务资源", "头像", "个人资料")},
		{ActionAttachmentUnbind, "/api/v1/system/attachments/unbind", "解绑附件", "action.system.attachment_unbind.name", "解除附件与业务资源关联", "action.system.attachment_unbind.description", "", &auditOn, typedAction[attachmentBindRequest](svc.Unbind), writeAIMeta("解除附件与有权访问的业务资源之间的绑定", "解绑业务资源附件", "解除附件与有权访问的业务资源之间的绑定", "附件已解绑", "medium", action.InputSchemaFor[attachmentBindRequest](), action.SchemaFor[attachmentUnbindResult](), "附件", "解绑", "业务资源")},
		{ActionAttachmentListByResource, "/api/v1/system/attachments/list_by_resource", "按资源列附件", "action.system.attachment_list_by_resource.name", "按业务资源列出已绑定附件", "action.system.attachment_list_by_resource.description", "", &auditOn, svc.ListByResource, readAIMeta("列出当前用户有权访问的指定业务资源附件", "查询业务资源附件", "列出当前用户有权访问的指定业务资源附件", "已返回业务资源附件", action.InputSchemaFor[attachmentListRequest](), action.SchemaFor[attachmentResourceListResult](), "附件", "业务资源", "列表")},
		{ActionAttachmentDelete, "/api/v1/system/attachments/delete", "删除附件", "action.system.attachment_delete.name", "标记删除并清理对象", "action.system.attachment_delete.description", "", &auditOn, svc.Delete, destructiveAIMeta("删除未绑定业务资源的附件并清理存储对象", "删除附件", "删除未绑定业务资源的附件并清理存储对象", "附件删除已受理", action.InputSchemaFor[attachmentIDRequest](), action.SchemaFor[attachmentDeleteResult](), "附件", "删除")},
		{ActionAttachmentList, "/api/v1/system/attachments/list", "附件列表", "action.system.attachment_list.name", "分页查询租户附件（中心/我的）", "action.system.attachment_list.description", "", &auditOff, action.JSON(svc.list), readAIMeta("分页查询当前用户上传或有权管理的租户附件", "查询附件列表", "分页查询当前用户上传或有权管理的租户附件", "已返回附件列表", action.InputSchemaFor[attachmentAdminListRequest](), action.SchemaFor[pagination.Result[AttachmentView]](), "附件", "列表", "查询")},
		{ActionAttachmentMineList, "/api/v1/system/attachments/mine/list", "我的附件列表", "action.system.attachment_mine_list.name", "分页查询当前用户上传的附件", "action.system.attachment_mine_list.description", "", &auditOff, action.JSON(func(ctx context.Context, req attachmentAdminListRequest) (any, error) {
			req.Scope = "mine"
			req.Uploader = ""
			return svc.list(ctx, req)
		}), action.ExcludeFromAI(action.AIExcludeInternalRuntime)},
		{ActionAttachmentGet, "/api/v1/system/attachments/get", "附件详情", "action.system.attachment_get.name", "查询附件详情与业务绑定", "action.system.attachment_get.description", "", &auditOff, svc.Get, readAIMeta("查询指定附件详情及其业务资源绑定", "查询附件详情", "查询指定附件详情及其业务资源绑定", "已返回附件详情", action.InputSchemaFor[attachmentIDRequest](), action.SchemaFor[AttachmentDetailToolView](), "附件", "详情", "绑定")},
		{ActionAttachmentContentInspect, "/api/v1/system/attachments/content/inspect", "查看附件内容", "action.system.attachment_content_inspect.name", "按需查看有权访问的图片或文档内容", "action.system.attachment_content_inspect.description", "", &auditOff, action.JSON(svc.ContentInspect), readAIMeta("重新校验附件权限和 revision，并按需返回有界的不可信内容观察", "查看附件内容", "安全查看指定图片或文档的内容", "已返回附件内容观察", action.InputSchemaFor[AttachmentContentInspectRequest](), action.SchemaFor[AttachmentContentInspectResult](), "附件", "内容", "图片", "文档")},
		{ActionAttachmentPolicyGet, "/api/v1/system/attachments/policy", "附件上传策略", "action.system.attachment_policy_get.name", "返回当前租户有效上传策略", "action.system.attachment_policy_get.description", ActionAttachmentUploadPrepare, &auditOff, svc.PolicyGet, readAIMeta("查询当前租户生效的附件类型、大小和传输限制", "查询附件上传策略", "查询当前租户生效的附件类型、大小和传输限制", "已返回附件上传策略", action.InputSchemaFor[struct{}](), action.SchemaFor[UploadPolicyView](), "附件", "上传策略", "查询")},
	}
	completion := map[string]action.CompletionFields{
		ActionAttachmentUploadPrepare: {Input: []string{"size", "content_type"}, Output: []string{"method"}, Resource: true},
		ActionAttachmentBind:          {Input: []string{"resource_type", "field"}, Resource: true},
		ActionAttachmentUnbind:        {Input: []string{"resource_type", "field"}, Output: []string{"unbound"}, Resource: true},
		ActionAttachmentDelete:        {Output: []string{"deleted", "object_pending"}, Resource: true},
	}
	for _, item := range actions {
		item := item
		access := action.AccessMode("")
		permission := item.Permission
		switch item.ID {
		case ActionAttachmentUploadPrepare, ActionAttachmentDownloadPrepare, ActionAttachmentMineList, ActionAttachmentContentInspect, ActionAttachmentPolicyGet:
			access = action.AccessAuthenticated
			permission = ""
		}
		if err := a.RegisterAction(action.Action{
			ID:      item.ID,
			Handler: item.Fn,
			Meta: action.Metadata{
				Capability: "system", Access: access, Name: item.Name, NameKey: item.NameKey,
				Description: item.Desc, DescriptionKey: item.DescKey,
				PermissionGroup: "system.attachment_management", PermissionGroupName: "附件管理",
				PermissionGroupNameKey: "permission_group.system.attachment_management",
				Permission:             permission,
				CompletionFields:       completion[item.ID],
				AI:                     item.AI,
				Audit:                  item.Audit,
				HTTP:                   &action.HTTPMeta{Method: "POST", Path: item.Path},
			},
		}); err != nil {
			return err
		}
	}
	return nil
}

func bindingToolSummary(policies *attachment.PolicyRegistry) string {
	base := "将当前用户上传的就绪附件显式绑定到有权访问的业务资源；头像请调用 system.profile_update 自动绑定。可用 resource_type/field："
	if policies == nil {
		return base + "无已注册字段"
	}
	fields := policies.BindingFields()
	if len(fields) == 0 {
		return base + "无已注册字段"
	}
	parts := make([]string, 0, len(fields))
	for _, field := range fields {
		parts = append(parts, fmt.Sprintf("%s/%s（%s）", field.ResourceType, field.Field, field.Meaning))
	}
	return base + strings.Join(parts, "；")
}
