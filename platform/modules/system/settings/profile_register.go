package settings

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/modules/system/access"
)

type MCPConnectionInfoView struct {
	Name         string   `json:"name"`
	Transport    string   `json:"transport"`
	URL          string   `json:"url"`
	OAuthEnabled bool     `json:"oauth_enabled"`
	Scopes       []string `json:"scopes"`
}

type selfProfileUpdateRequest struct {
	DisplayName        string  `json:"display_name" validate:"required,max=128"`
	AvatarAttachmentID *string `json:"avatar_attachment_id,omitempty" validate:"omitempty"`
}

type selfPasswordUpdateRequest struct {
	CurrentPassword string `json:"current_password" validate:"required"`
	NewPassword     string `json:"new_password" validate:"required"`
}

func authMeta(access action.AccessMode, name, key string, audit *bool, method, path string) action.Metadata {
	reason := action.AIExcludePendingSafetyReview
	if access == action.AccessPublic {
		reason = action.AIExcludePublicAuthentication
	}
	return action.Metadata{Capability: "system", Access: access, Name: name, NameKey: key + ".name", Description: name, DescriptionKey: key + ".description", Audit: audit, AI: action.ExcludeFromAI(reason), HTTP: &action.HTTPMeta{Method: method, Path: path}}
}

func RegisterProfileActions(a *app.App, accounts *access.AccountService, prefs *UserSettingService) error {
	auditOn, auditOff := true, false
	actions := []action.Action{
		{ID: ActionProfileGet, Handler: accounts.SelfProfile, Meta: withAIMeta(authMeta(action.AccessAuthenticated, "个人资料", "action.system.profile_get", &auditOff, "GET", "/api/v1/system/profile"), readAIMeta("查询当前登录用户的个人资料、角色和有效称呼", "查询个人资料", "查询当前登录用户的个人资料、角色和有效称呼", "已返回当前用户个人资料", action.InputSchemaFor[struct{}](), action.SchemaFor[access.AccountSelfProfileView](), "个人资料", "当前用户", "查询"))},
		{ID: ActionProfileUpdate, Handler: action.JSON(func(ctx context.Context, req selfProfileUpdateRequest) (any, error) {
			raw, _ := json.Marshal(req)
			return accounts.UpdateSelfProfile(ctx, raw)
		}), Meta: withAIMeta(authMeta(action.AccessAuthenticated, "更新个人资料", "action.system.profile_update", &auditOn, "POST", "/api/v1/system/profile/update"), writeAIMeta("更新当前登录用户的显示名称和头像。头像附件须为当前用户上传的就绪图片；服务端在同一事务内自动绑定到个人资料头像字段，无需先调用 system.attachment_bind", "更新个人资料", "更新当前登录用户的显示名称和头像；头像自动绑定，一次调用完成", "个人资料已更新", "medium", action.InputSchemaFor[selfProfileUpdateRequest](), action.SchemaFor[access.AccountSelfProfileView](), "个人资料", "更新", "头像"))},
		{ID: ActionProfilePasswordUpdate, Handler: action.JSON(func(ctx context.Context, req selfPasswordUpdateRequest) (any, error) {
			raw, _ := json.Marshal(req)
			return accounts.UpdateSelfPassword(ctx, raw)
		}), Meta: action.Metadata{Capability: "system", Access: action.AccessAuthenticated, Name: "修改当前用户密码", NameKey: "action.system.profile_password_update.name", Description: "校验当前密码并更新当前登录用户密码，使全部旧会话失效", DescriptionKey: "action.system.profile_password_update.description", Audit: &auditOn, AI: action.ExcludeFromAI(action.AIExcludeSensitiveCredential), HTTP: &action.HTTPMeta{Method: "POST", Path: "/api/v1/system/profile/password/update"}}},
		{ID: ActionUserPreferencesGet, Handler: prefs.Get, Meta: withAIMeta(authMeta(action.AccessAuthenticated, "个人运行偏好", "action.system.user_preferences_get", &auditOff, "GET", "/api/v1/system/profile/preferences"), readAIMeta("查询当前登录用户的时区、语言和 AI 响应偏好", "查询个人运行偏好", "查询当前登录用户的时区、语言和 AI 响应偏好", "已返回当前用户运行偏好", action.InputSchemaFor[struct{}](), action.SchemaFor[SettingDefinitionView](), "个人偏好", "时区", "语言", "查询"))},
		{ID: ActionUserPreferencesUpdate, Handler: prefs.Update, Meta: withAIMeta(authMeta(action.AccessAuthenticated, "更新个人运行偏好", "action.system.user_preferences_update", &auditOn, "POST", "/api/v1/system/profile/preferences/update"), writeAIMeta("按当前 revision 更新当前登录用户的运行偏好", "更新个人运行偏好", "按当前 revision 更新当前登录用户的运行偏好", "个人运行偏好已更新", "medium", action.InputSchemaFor[userSettingUpdateRequest](), action.SchemaFor[SettingDefinitionView](), "个人偏好", "更新", "时区", "语言"))},
		{ID: ActionMCPConnectionInfo, Handler: func(context.Context, json.RawMessage) (any, error) {
			return MCPConnectionInfoView{
				Name: "AINP", Transport: "streamable_http", URL: strings.TrimRight(a.Config.MCP.BaseURL, "/") + "/mcp",
				OAuthEnabled: true, Scopes: []string{"actions:read", "actions:write", "actions:sensitive"},
			}, nil
		}, Meta: action.Metadata{Capability: "system", Access: action.AccessAuthenticated, Name: "MCP 连接信息", Description: "返回当前部署的远程 MCP 连接地址和 OAuth 能力", Audit: &auditOff, AI: action.ExcludeFromAI(action.AIExcludeInternalRuntime), HTTP: &action.HTTPMeta{Method: "GET", Path: "/api/v1/system/profile/mcp-connection"}}},
	}
	for i := range actions {
		switch actions[i].ID {
		case ActionUserPreferencesUpdate:
			actions[i].Meta.CompletionFields = action.CompletionFields{Input: []string{"revision"}, Output: []string{"key", "revision"}, Resource: true}
		case ActionProfileUpdate:
			actions[i].Meta.CompletionFields = action.CompletionFields{Input: []string{"display_name"}, Output: []string{"display_name"}, Resource: true}
			actions[i].Meta.AI.DynamicReferences = []action.DynamicReference{{Field: "avatar_attachment_id", ResolverID: "system.owned_ready_attachments", DiscoveryAction: "system.attachment_get", DiscoveryValueField: "id", AdditionalEvidence: []action.ReferenceEvidenceSource{{Action: "system.attachment_bind", ValueField: "attachment_id"}}, RequireEvidence: true}}
		}
	}
	for _, item := range actions {
		if err := a.RegisterAction(item); err != nil {
			return err
		}
	}
	return nil
}
