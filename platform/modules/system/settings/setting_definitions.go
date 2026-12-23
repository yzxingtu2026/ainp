package settings

import (
	"context"
	"fmt"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/aiagentruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aiconversation"
	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/attachment"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/menu"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
	"github.com/yzxingtu2026/ainp/platform/framework/webreader"
	"github.com/yzxingtu2026/ainp/platform/framework/websearch"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

func RegisterExampleSettings(a *app.App) error {
	if err := a.RegisterSettingCategory(setting.Category{
		Key: "general", Title: "通用", TitleKey: "setting.category.general.title",
		Description: "通用业务偏好", DescriptionKey: "setting.category.general.description",
		Icon: "mdi:cog-outline", Order: 10, Surface: auth.RealmTenant,
	}); err != nil {
		return err
	}
	if err := registerPreferencesSetting(a); err != nil {
		return err
	}
	if err := registerBrandSetting(a); err != nil {
		return err
	}
	if err := registerVisibilityDemoSetting(a); err != nil {
		return err
	}
	if err := registerRichtextDemoSetting(a); err != nil {
		return err
	}
	if err := registerAttachmentUploadPolicySetting(a); err != nil {
		return err
	}
	if err := registerMemoryPolicySetting(a); err != nil {
		return err
	}
	if err := registerWebSearchSetting(a); err != nil {
		return err
	}
	if err := registerToolSearchSetting(a); err != nil {
		return err
	}
	if err := registerDefaultImageModelSetting(a); err != nil {
		return err
	}
	if err := registerImageRequestTimeoutSetting(a); err != nil {
		return err
	}
	if err := registerDefaultVideoModelSetting(a); err != nil {
		return err
	}
	if err := registerVideoTaskTimeoutSetting(a); err != nil {
		return err
	}
	if err := registerAudioSettings(a); err != nil {
		return err
	}
	if err := registerToolResultSetting(a); err != nil {
		return err
	}
	if err := registerToolRepetitionSetting(a); err != nil {
		return err
	}
	if err := registerNavigationSearchSetting(a); err != nil {
		return err
	}
	if err := registerWorkflowExecutionPolicy(a); err != nil {
		return err
	}
	if err := registerAutoTitleSetting(a); err != nil {
		return err
	}
	return registerAssistantPersonalizationSetting(a)
}

func registerWorkflowExecutionPolicy(a *app.App) error {
	if err := a.RegisterSettingCategory(setting.Category{
		Key: "workflow", Title: "工作流", TitleKey: "setting.category.workflow.title",
		Icon: "mdi:sitemap", Order: 40, Surface: auth.RealmTenant,
	}); err != nil {
		return err
	}
	return a.RegisterSettingDefinition(setting.Definition{
		Key: workflow.SettingExecutionPolicy, CategoryKey: "workflow",
		Title: "节点执行策略", TitleKey: "setting.definition.workflow.execution_policy.title",
		Scope: setting.ScopeTenant, Surface: auth.RealmTenant, Permission: ActionSettingList, SchemaVersion: 1,
		Fields: []setting.Field{
			{Key: workflow.FieldAllowWrite, Type: setting.FieldBoolean, Default: true, Required: true,
				Label: "允许工作流执行写入/更新动作", LabelKey: "setting.field.workflow.execution_policy.allow_write.label"},
			{Key: workflow.FieldAllowDestructive, Type: setting.FieldBoolean, Default: false,
				Label: "允许工作流执行删除类动作", LabelKey: "setting.field.workflow.execution_policy.allow_destructive.label",
				VisibleWhen: &setting.VisibleWhen{Field: workflow.FieldAllowWrite, Eq: true}},
		},
	})
}

func registerRichtextDemoSetting(a *app.App) error {
	return a.RegisterSettingDefinition(setting.Definition{
		Key: "general.richtext_demo", CategoryKey: "general",
		Title: "富文本示例", TitleKey: "setting.definition.general.richtext_demo.title",
		Description: "Markdown 存储的富文本编辑示例", DescriptionKey: "setting.definition.general.richtext_demo.description",
		Scope: setting.ScopeTenant, Surface: auth.RealmTenant,
		Permission: ActionSettingList, Order: 30, SchemaVersion: 1,
		Fields: []setting.Field{{
			Key: "content", Type: setting.FieldRichtext,
			Label: "示例内容", LabelKey: "setting.field.general.richtext_demo.content.label",
			Description: "保存值为纯 Markdown；本期不支持图片上传", DescriptionKey: "setting.field.general.richtext_demo.content.description",
			Required: true, Default: "# 欢迎使用富文本编辑器\n\n这里的内容将以 **Markdown** 格式保存。", MaxLength: intPtr(5000),
		}},
	})
}

const (
	SettingKeyBrand         = setting.KeyBrand
	SettingFieldBrandName   = setting.FieldBrandName
	SettingFieldBrandLogoID = "logo_attachment_id"
)

func registerBrandSetting(a *app.App) error {
	maxName, maxAttachmentID := 64, 64
	if err := a.RegisterSettingDefinition(setting.Definition{
		Key: SettingKeyBrand, CategoryKey: "general",
		Title: "产品品牌", Description: "覆盖当前租户管理后台的产品名称与 Logo；留空 Logo 时使用构建内默认品牌",
		Scope: setting.ScopeTenant, Surface: auth.RealmTenant, Permission: ActionSettingList, Order: 5, SchemaVersion: 1,
		Fields: []setting.Field{
			{Key: SettingFieldBrandName, Type: setting.FieldText, Label: "品牌名称", Default: "", MaxLength: &maxName},
			{Key: SettingFieldBrandLogoID, Type: setting.FieldText, Label: "Logo 附件 ID", Default: "", MaxLength: &maxAttachmentID},
		},
	}); err != nil {
		return err
	}
	return a.SettingValidators.Register(SettingKeyBrand, func(_ context.Context, validation setting.Validation) error {
		name, _ := validation.Values[SettingFieldBrandName].(string)
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("brand name must not be blank")
		}
		return nil
	})
}

func registerToolSearchSetting(a *app.App) error {
	return a.RegisterSettingDefinition(setting.Definition{Key: aitool.SettingKeySearch, CategoryKey: "ai", GroupKey: "tools", Title: "工具语义检索", TitleKey: "setting.definition.ai.tool_search.title", Description: "配置工具目录和查询使用的 Embedding Model Alias；留空时降级为词法检索", DescriptionKey: "setting.definition.ai.tool_search.description", Scope: setting.ScopeTenant, Surface: auth.RealmTenant, Permission: ActionSettingList, Order: 20, SchemaVersion: 1, Fields: []setting.Field{{Key: aitool.SettingFieldModelAlias, Type: setting.FieldRemoteSelect, Label: "Embedding 模型 Alias", LabelKey: "setting.field.ai.tool_search.embedding_model_alias.label", Default: "", RemoteSource: aliasRemoteSource("embedding")}}})
}

func registerDefaultImageModelSetting(a *app.App) error {
	return a.RegisterSettingDefinition(setting.Definition{Key: "ai.default_image_model", CategoryKey: "ai", GroupKey: "aigc", Title: "默认图像模型", Description: "助手生成图片时使用的图像模型别名", Scope: setting.ScopeTenant, Surface: auth.RealmTenant, Permission: ActionSettingList, Order: 22, SchemaVersion: 1, Fields: []setting.Field{{Key: "model_alias", Type: setting.FieldRemoteSelect, Label: "图像模型 Alias", Default: "", RemoteSource: aliasRemoteSource("image")}}})
}

func registerImageRequestTimeoutSetting(a *app.App) error {
	minSeconds, maxSeconds, step := float64(30), float64(290), float64(10)
	return a.RegisterSettingDefinition(setting.Definition{Key: "ai.image_request_timeout_seconds", CategoryKey: "ai", GroupKey: "aigc", Title: "图像请求超时", Description: "单次图像生成请求的供应商调用超时（秒）；图生图渲染较慢可适当调大，须小于 300 秒任务上限", Scope: setting.ScopeTenant, Surface: auth.RealmTenant, Permission: ActionSettingList, Order: 23, SchemaVersion: 1, Fields: []setting.Field{{Key: "timeout_seconds", Type: setting.FieldNumber, Label: "图像请求超时（秒）", Default: float64(240), Min: &minSeconds, Max: &maxSeconds, Step: &step}}})
}

func registerDefaultVideoModelSetting(a *app.App) error {
	return a.RegisterSettingDefinition(setting.Definition{Key: "ai.default_video_model", CategoryKey: "ai", GroupKey: "aigc", Title: "默认视频模型", Description: "助手后台生成视频时使用的视频模型别名", Scope: setting.ScopeTenant, Surface: auth.RealmTenant, Permission: ActionSettingList, Order: 24, SchemaVersion: 1, Fields: []setting.Field{{Key: "model_alias", Type: setting.FieldRemoteSelect, Label: "视频模型 Alias", Default: "", RemoteSource: aliasRemoteSource("video")}}})
}

func registerVideoTaskTimeoutSetting(a *app.App) error {
	minSeconds, maxSeconds, step := float64(60), float64(3600), float64(1)
	return a.RegisterSettingDefinition(setting.Definition{Key: "ai.video_task_timeout_seconds", CategoryKey: "ai", GroupKey: "aigc", Title: "视频任务超时", Description: "文生视频和图生视频后台任务的最长运行时间（秒）", Scope: setting.ScopeTenant, Surface: auth.RealmTenant, Permission: ActionSettingList, Order: 24, SchemaVersion: 1, Fields: []setting.Field{{Key: "timeout_seconds", Type: setting.FieldNumber, Label: "视频任务超时（秒）", Default: float64(900), Min: &minSeconds, Max: &maxSeconds, Step: &step}}})
}

func registerAudioSettings(a *app.App) error {
	for _, model := range []struct{ key, kind, title, label string }{
		{aimodelruntime.DefaultSpeechModelSettingKey, "speech", "默认语音合成模型", "语音合成模型别名"},
		{aimodelruntime.DefaultAudioModelSettingKey, "audio", "默认音频生成模型", "音频生成模型别名"},
	} {
		if err := a.RegisterSettingDefinition(setting.Definition{
			Key: model.key, CategoryKey: "ai", GroupKey: "aigc", Title: model.title, TitleKey: "setting.definition.ai." + model.kind + ".title",
			Scope: setting.ScopeTenant, Surface: auth.RealmTenant, Permission: ActionSettingList, Order: 25, SchemaVersion: 1,
			Fields: []setting.Field{{Key: "model_alias", Type: setting.FieldRemoteSelect, Label: model.label, LabelKey: "setting.field.ai." + model.kind + ".alias", Default: "", RemoteSource: aliasRemoteSource(model.kind)}},
		}); err != nil {
			return err
		}
	}
	low, high, step := float64(aimodelruntime.MinAudioTimeoutSeconds), float64(aimodelruntime.MaxAudioTimeoutSeconds), 1.0
	return a.RegisterSettingDefinition(setting.Definition{
		Key: aimodelruntime.AudioTimeoutSettingKey, CategoryKey: "ai", GroupKey: "aigc", Title: "语音合成与音频生成请求超时", TitleKey: "setting.definition.ai.audio_timeout.title",
		Scope: setting.ScopeTenant, Surface: auth.RealmTenant, Permission: ActionSettingList, Order: 26, SchemaVersion: 1,
		Fields: []setting.Field{{Key: "timeout_seconds", Type: setting.FieldNumber, Label: "请求超时（秒）", LabelKey: "setting.field.ai.audio_timeout.seconds", Default: float64(aimodelruntime.DefaultAudioTimeoutMS / 1000), Min: &low, Max: &high, Step: &step}},
	})
}

func registerToolResultSetting(a *app.App) error {
	minBudget, maxBudget, step := float64(aitool.MinResultBudgetBytes), float64(aitool.MaxResultBudgetBytes), 1.0
	return a.RegisterSettingDefinition(setting.Definition{Key: aitool.SettingKeyResult, CategoryKey: "ai", GroupKey: "tools", Title: "工具结果预算", TitleKey: "setting.definition.ai.tool_result.title", Description: "限制模型可见工具结果大小", DescriptionKey: "setting.definition.ai.tool_result.description", Scope: setting.ScopeTenant, Surface: auth.RealmTenant, Permission: ActionSettingList, Order: 25, SchemaVersion: 1, Fields: []setting.Field{{Key: aitool.SettingFieldResultBudget, Type: setting.FieldNumber, Label: "模型结果预算（字节）", LabelKey: "setting.field.ai.tool_result.model_result_budget_bytes.label", Default: float64(aitool.DefaultResultBudgetBytes), Min: &minBudget, Max: &maxBudget, Step: &step}}})
}

func registerToolRepetitionSetting(a *app.App) error {
	minCount, maxCount, step := float64(aiagentruntime.MinRepetitionThreshold), float64(aiagentruntime.MaxRepetitionThreshold), 1.0
	return a.RegisterSettingDefinition(setting.Definition{Key: aiagentruntime.SettingKeyRepetitionThreshold, CategoryKey: "ai", GroupKey: "tools", Title: "重复工具调用提醒阈值", Description: "同一工具以相同参数连续调用达到该次数后，下一轮注入系统提醒引导模型自然收尾回复，不再硬停止运行", Scope: setting.ScopeTenant, Surface: auth.RealmTenant, Permission: ActionSettingList, Order: 26, SchemaVersion: 1, Fields: []setting.Field{{Key: aiagentruntime.SettingFieldRepetitionThreshold, Type: setting.FieldNumber, Label: "连续相同调用次数", Default: float64(aiagentruntime.DefaultRepetitionThreshold), Min: &minCount, Max: &maxCount, Step: &step}}})
}

func registerNavigationSearchSetting(a *app.App) error {
	return a.RegisterSettingDefinition(setting.Definition{Key: menu.SettingKeySemanticSearch, CategoryKey: "ai", GroupKey: "tools", Title: "导航语义检索", Description: "配置功能导航索引和查询使用的 Embedding Model Alias；留空时无损降级为词法检索", Scope: setting.ScopeTenant, Surface: auth.RealmTenant, Permission: ActionSettingList, Order: 30, SchemaVersion: 1, Fields: []setting.Field{{Key: menu.SettingFieldModelAlias, Type: setting.FieldRemoteSelect, Label: "Embedding 模型 Alias", Default: "", RemoteSource: aliasRemoteSource("embedding")}}})
}

func registerAutoTitleSetting(a *app.App) error {
	return a.RegisterSettingDefinition(setting.Definition{
		Key: aiconversation.AutoTitleSetting, CategoryKey: "ai", GroupKey: "assistant", Order: 20,
		Title: "自动会话标题", TitleKey: "setting.definition.ai.auto_title.title",
		Description: "根据首轮问答生成简短标题", DescriptionKey: "setting.definition.ai.auto_title.description",
		Scope: setting.ScopeTenant, Surface: auth.RealmTenant, Permission: ActionSettingList, SchemaVersion: 1,
		Fields: []setting.Field{
			{Key: "enabled", Type: setting.FieldBoolean, Label: "启用自动标题", LabelKey: "setting.field.ai.auto_title.enabled", Default: false},
			{Key: "model_alias", Type: setting.FieldRemoteSelect, Label: "标题模型 Alias", LabelKey: "setting.field.ai.auto_title.model_alias", Default: "", Required: true,
				RemoteSource: aliasRemoteSource("chat"), VisibleWhen: &setting.VisibleWhen{Field: "enabled", Eq: true}},
		},
	})
}

func registerAssistantPersonalizationSetting(a *app.App) error {
	return a.RegisterSettingDefinition(setting.Definition{Key: "ai.assistant_personalization", CategoryKey: "ai", GroupKey: "assistant", Title: "个性化欢迎语", Description: "为首页、AI 工作台和全局助手异步生成统一欢迎语与推荐问题", Scope: setting.ScopeTenant, Surface: auth.RealmTenant, Permission: ActionSettingList, Order: 40, SchemaVersion: 1, Fields: []setting.Field{
		{Key: "enabled", Type: setting.FieldBoolean, Label: "启用个性化欢迎语", Default: false},
		{Key: "model_alias", Type: setting.FieldRemoteSelect, Label: "助手个性化模型 Alias", Default: "", Required: true, RemoteSource: aliasRemoteSource("chat"), VisibleWhen: &setting.VisibleWhen{Field: "enabled", Eq: true}},
	}})
}

func aliasRemoteSource(modelType string) *setting.RemoteOptionSource {
	return &setting.RemoteOptionSource{Endpoint: "/api/v1/ai/aliases/list", Params: map[string]any{"model_type": modelType}, LabelField: "code", ValueField: "code"}
}

func registerMemoryPolicySetting(a *app.App) error {
	if err := a.RegisterSettingCategory(setting.Category{Key: "ai", Title: "AI", Description: "AI 运行策略", Icon: "mdi:brain", Order: 30, Surface: auth.RealmTenant, Groups: []setting.Group{
		{Key: "aigc", Title: "AIGC 生成", TitleKey: "setting.group.ai.aigc.title", Order: 10},
		{Key: "tools", Title: "工具与检索", TitleKey: "setting.group.ai.tools.title", Order: 20},
		{Key: "assistant", Title: "助手行为", TitleKey: "setting.group.ai.assistant.title", Order: 30},
		{Key: "web_search", Title: "联网搜索", TitleKey: "setting.group.ai.web_search.title", Order: 40},
	}}); err != nil {
		return err
	}
	minOne, maxCandidates, maxBatch, maxRecall, minTokens, maxTokens, maxExperienceTTL := 1.0, 100.0, 1000.0, 100.0, 128.0, 100000.0, 90.0
	d := aimemory.SystemDefaultPolicy()
	whenEnabled := func() *setting.VisibleWhen { return &setting.VisibleWhen{Field: "enabled", Eq: true} }
	return a.RegisterSettingDefinition(setting.Definition{Key: aimemory.SettingKeyPolicyDefaults, CategoryKey: "ai", GroupKey: "assistant", Title: "长期记忆默认策略", Description: "Agent Version 未覆盖时使用的租户默认值", Scope: setting.ScopeTenant, Surface: auth.RealmTenant, Permission: ActionSettingList, Order: 10, SchemaVersion: 1, Fields: []setting.Field{
		{Key: "enabled", Type: setting.FieldBoolean, Label: "启用长期记忆", LabelKey: "setting.field.ai.memory_policy.enabled.label", Default: d.Enabled},
		{Key: "extraction_model_alias", Type: setting.FieldRemoteSelect, Label: "记忆处理模型 Alias", LabelKey: "setting.field.ai.memory_policy.extraction_model_alias.label", Default: d.ExtractionModelAlias, Required: true, RemoteSource: aliasRemoteSource("chat"), VisibleWhen: whenEnabled()},
		{Key: "consolidation_model_alias", Type: setting.FieldRemoteSelect, Label: "整理模型 Alias", LabelKey: "setting.field.ai.memory_policy.consolidation_model_alias.label", Default: "", RemoteSource: aliasRemoteSource("chat"), VisibleWhen: whenEnabled()},
		{Key: "disable_auto_learning", Type: setting.FieldBoolean, Label: "仅接受明确写入请求", LabelKey: "setting.field.ai.memory_policy.disable_auto_learning.label", Default: false, VisibleWhen: whenEnabled()},
		{Key: "disable_history_reference", Type: setting.FieldBoolean, Label: "禁用历史会话参考", LabelKey: "setting.field.ai.memory_policy.disable_history_reference.label", Default: false, VisibleWhen: whenEnabled()},
		{Key: "disable_experience", Type: setting.FieldBoolean, Label: "禁用个人经验整理与参考", LabelKey: "setting.field.ai.memory_policy.disable_experience.label", Default: false, VisibleWhen: whenEnabled()},
		{Key: "agent_specific_scope", Type: setting.FieldBoolean, Label: "Agent 专属作用域", LabelKey: "setting.field.ai.memory_policy.agent_specific_scope.label", Default: false, VisibleWhen: whenEnabled()},
		{Key: "max_candidates_per_turn", Type: setting.FieldNumber, Label: "每轮候选上限", Default: float64(d.MaxCandidatesPerTurn), Min: &minOne, Max: &maxCandidates, VisibleWhen: whenEnabled()},
		{Key: "max_consolidation_items", Type: setting.FieldNumber, Label: "批量整理上限", Default: float64(d.MaxConsolidationItems), Min: &minOne, Max: &maxBatch, VisibleWhen: whenEnabled()},
		{Key: "max_recall_items", Type: setting.FieldNumber, Label: "召回条数上限", Default: float64(d.MaxRecallItems), Min: &minOne, Max: &maxRecall, VisibleWhen: whenEnabled()},
		{Key: "max_recall_tokens", Type: setting.FieldNumber, Label: "召回 Token 上限", Default: float64(d.MaxRecallTokens), Min: &minTokens, Max: &maxTokens, VisibleWhen: whenEnabled()},
		{Key: "experience_ttl_days", Type: setting.FieldNumber, Label: "未证实经验有效期（天）", LabelKey: "setting.field.ai.memory_policy.experience_ttl_days.label", Default: float64(d.ExperienceTTLDays), Min: &minOne, Max: &maxExperienceTTL, VisibleWhen: whenEnabled()},
		{Key: "policy_version", Type: setting.FieldText, Label: "策略版本", Default: d.PolicyVersion, Required: true, VisibleWhen: whenEnabled()},
		{Key: "prompt_version", Type: setting.FieldText, Label: "Prompt 版本", Default: d.PromptVersion, Required: true, VisibleWhen: whenEnabled()},
		{Key: "schema_version", Type: setting.FieldText, Label: "Schema 版本", Default: d.SchemaVersion, Required: true, VisibleWhen: whenEnabled()},
	}})
}

func registerAttachmentUploadPolicySetting(a *app.App) error {
	if err := a.RegisterSettingCategory(setting.Category{
		Key: "attachment", Title: "附件", TitleKey: "setting.category.attachment.title",
		Description: "附件上传与保留策略", DescriptionKey: "setting.category.attachment.description",
		Icon: "mdi:paperclip", Order: 20, Surface: auth.RealmTenant,
	}); err != nil {
		return err
	}
	minMB := 1.0
	maxMB := 200.0
	stepMB := 1.0
	minHours := 1.0
	maxHours := 168.0
	minTTL := 1.0
	maxTTL := 120.0
	minOnce := 1.0
	maxOnce := 50.0
	def := attachment.DefaultUploadPolicy()
	extOpts := make([]setting.FieldOption, 0, len(def.AllowedExt))
	for _, ext := range def.AllowedExt {
		extOpts = append(extOpts, setting.FieldOption{Value: ext, Label: ext})
	}
	mimeOpts := make([]setting.FieldOption, 0, len(def.AllowedMIME))
	for _, mime := range def.AllowedMIME {
		mimeOpts = append(mimeOpts, setting.FieldOption{Value: mime, Label: mime})
	}
	extDefaults := make([]any, 0, len(def.AllowedExt))
	for _, ext := range def.AllowedExt {
		extDefaults = append(extDefaults, ext)
	}
	mimeDefaults := make([]any, 0, len(def.AllowedMIME))
	for _, mime := range def.AllowedMIME {
		mimeDefaults = append(mimeDefaults, mime)
	}
	return a.RegisterSettingDefinition(setting.Definition{
		Key: SettingKeyAttachmentUploadPolicy, CategoryKey: "attachment",
		Title: "上传策略", TitleKey: "setting.definition.attachment.upload_policy.title",
		Description: "控制上传大小、类型与临时保留；代码默认值可在此覆盖", DescriptionKey: "setting.definition.attachment.upload_policy.description",
		Scope: setting.ScopeTenant, Surface: auth.RealmTenant,
		Permission: ActionSettingList, Order: 10, SchemaVersion: 1,
		Fields: []setting.Field{
			{
				Key: "max_size_mb", Type: setting.FieldNumber,
				Label: "最大文件大小 (MB)", LabelKey: "setting.field.attachment.upload_policy.max_size_mb.label",
				Required: true, Default: float64(def.MaxSizeBytes / (1024 * 1024)), Min: &minMB, Max: &maxMB, Step: &stepMB,
			},
			{
				Key: "max_video_size_mb", Type: setting.FieldNumber, Label: "视频最大文件大小 (MiB)", Default: float64(attachment.DefaultVideoSizeBytes >> 20), Min: &minMB, Max: &maxMB, Step: &stepMB,
			},
			{
				Key: "allowed_ext", Type: setting.FieldMultiSelect,
				Label: "允许扩展名", LabelKey: "setting.field.attachment.upload_policy.allowed_ext.label",
				Required: true, Default: extDefaults, Options: extOpts,
				AllowCustomValues: true, CustomValuePattern: `^\.?[A-Za-z0-9][A-Za-z0-9._+-]{0,31}$`,
			},
			{
				Key: "allowed_mime", Type: setting.FieldMultiSelect,
				Label: "允许 MIME", LabelKey: "setting.field.attachment.upload_policy.allowed_mime.label",
				Required: true, Default: mimeDefaults, Options: mimeOpts,
				AllowCustomValues:  true,
				CustomValuePattern: `^[A-Za-z0-9][A-Za-z0-9!#$&^_.+-]{0,63}/[A-Za-z0-9][A-Za-z0-9!#$&^_.+-]{0,127}$`,
			},
			{
				Key: "temp_retain_hours", Type: setting.FieldNumber,
				Label: "临时保留 (小时)", LabelKey: "setting.field.attachment.upload_policy.temp_retain_hours.label",
				Required: true, Default: def.TempRetain.Hours(), Min: &minHours, Max: &maxHours, Step: &stepMB,
			},
			{
				Key: "transfer_ttl_minutes", Type: setting.FieldNumber,
				Label: "传输令牌有效期 (分钟)", LabelKey: "setting.field.attachment.upload_policy.transfer_ttl_minutes.label",
				Required: true, Default: def.TransferTTL.Minutes(), Min: &minTTL, Max: &maxTTL, Step: &stepMB,
			},
			{
				Key: "max_uploads_once", Type: setting.FieldNumber,
				Label: "单次最多上传数", LabelKey: "setting.field.attachment.upload_policy.max_uploads_once.label",
				Required: true, Default: float64(def.MaxUploadsOnce), Min: &minOnce, Max: &maxOnce, Step: &stepMB,
			},
		},
	})
}

func intPtr(v int) *int { return &v }

func registerPreferencesSetting(a *app.App) error {
	minPage := 5.0
	maxPage := 100.0
	step := 5.0
	return a.RegisterSettingDefinition(setting.Definition{
		Key: "general.preferences", CategoryKey: "general",
		Title: "偏好设置", TitleKey: "setting.definition.general.preferences.title",
		Description: "租户界面与列表偏好", DescriptionKey: "setting.definition.general.preferences.description",
		Scope: setting.ScopeTenant, Surface: auth.RealmTenant,
		Permission: ActionSettingList, Order: 10, SchemaVersion: 1,
		Fields: []setting.Field{
			{
				Key: "page_size", Type: setting.FieldNumber,
				Label: "默认分页大小", LabelKey: "setting.field.general.preferences.page_size.label",
				Required: true, Default: 20.0, Min: &minPage, Max: &maxPage, Step: &step,
			},
			{
				Key: "dark_mode", Type: setting.FieldBoolean,
				Label: "深色模式", LabelKey: "setting.field.general.preferences.dark_mode.label",
				Default: false,
			},
			{
				Key: "language", Type: setting.FieldSelect,
				Label: "默认语言", LabelKey: "setting.field.general.preferences.language.label",
				Required: true, Default: "zh-CN",
				Options: []setting.FieldOption{
					{Value: "zh-CN", Label: "中文", LabelKey: "setting.option.language.zh_cn"},
					{Value: "en-US", Label: "English", LabelKey: "setting.option.language.en_us"},
				},
			},
			{
				Key: "tags", Type: setting.FieldMultiSelect,
				Label: "标签", LabelKey: "setting.field.general.preferences.tags.label",
				Default: []any{"ops"},
				Options: []setting.FieldOption{
					{Value: "ops", Label: "运维", LabelKey: "setting.option.tags.ops"},
					{Value: "biz", Label: "业务", LabelKey: "setting.option.tags.biz"},
					{Value: "dev", Label: "研发", LabelKey: "setting.option.tags.dev"},
				},
			},
			{
				Key: "brand_color", Type: setting.FieldColor,
				Label: "品牌色", LabelKey: "setting.field.general.preferences.brand_color.label",
				Default:     "#18A058",
				VisibleWhen: &setting.VisibleWhen{Field: "dark_mode", Eq: true},
			},
			{
				Key: "notes", Type: setting.FieldTextarea,
				Label: "备注", LabelKey: "setting.field.general.preferences.notes.label",
				Default: "", MaxLength: intPtr(200),
			},
		},
	})
}

// registerVisibilityDemoSetting 注册专用于验收 VisibleWhen（eq / in / 传递依赖）的测试设置组。
func registerVisibilityDemoSetting(a *app.App) error {
	return a.RegisterSettingDefinition(setting.Definition{
		Key: "general.visibility_demo", CategoryKey: "general",
		Title: "显隐联调", TitleKey: "setting.definition.general.visibility_demo.title",
		Description: "用于验收 VisibleWhen：布尔 eq、select in、以及传递隐藏", DescriptionKey: "setting.definition.general.visibility_demo.description",
		Scope: setting.ScopeTenant, Surface: auth.RealmTenant,
		Permission: ActionSettingList, Order: 20, SchemaVersion: 1,
		Fields: []setting.Field{
			{
				Key: "feature_enabled", Type: setting.FieldBoolean,
				Label: "启用实验功能", LabelKey: "setting.field.general.visibility_demo.feature_enabled.label",
				Description: "总开关：关闭后其子字段全部隐藏", DescriptionKey: "setting.field.general.visibility_demo.feature_enabled.description",
				Default: false,
			},
			{
				Key: "feature_mode", Type: setting.FieldSelect,
				Label: "功能模式", LabelKey: "setting.field.general.visibility_demo.feature_mode.label",
				Description: "eq：仅当启用实验功能时显示", DescriptionKey: "setting.field.general.visibility_demo.feature_mode.description",
				Required: true, Default: "basic",
				Options: []setting.FieldOption{
					{Value: "basic", Label: "基础", LabelKey: "setting.option.visibility_demo.mode.basic"},
					{Value: "advanced", Label: "高级", LabelKey: "setting.option.visibility_demo.mode.advanced"},
					{Value: "custom", Label: "自定义", LabelKey: "setting.option.visibility_demo.mode.custom"},
				},
				VisibleWhen: &setting.VisibleWhen{Field: "feature_enabled", Eq: true},
			},
			{
				Key: "advanced_tip", Type: setting.FieldTextarea,
				Label: "高级说明", LabelKey: "setting.field.general.visibility_demo.advanced_tip.label",
				Description: "in：模式为 advanced 或 custom 时显示", DescriptionKey: "setting.field.general.visibility_demo.advanced_tip.description",
				Default: "", MaxLength: intPtr(200),
				VisibleWhen: &setting.VisibleWhen{Field: "feature_mode", In: []any{"advanced", "custom"}},
			},
			{
				Key: "custom_webhook", Type: setting.FieldText,
				Label: "自定义 Webhook", LabelKey: "setting.field.general.visibility_demo.custom_webhook.label",
				Description: "eq：模式为 custom 时显示且必填（可验证隐藏时跳过必填）", DescriptionKey: "setting.field.general.visibility_demo.custom_webhook.description",
				Required: true, Default: "https://example.com/hook", MinLength: intPtr(8), MaxLength: intPtr(256),
				VisibleWhen: &setting.VisibleWhen{Field: "feature_mode", Eq: "custom"},
			},
			{
				Key: "custom_secret_hint", Type: setting.FieldText,
				Label: "密钥提示", LabelKey: "setting.field.general.visibility_demo.custom_secret_hint.label",
				Description: "传递依赖：依赖 custom 模式（其父级总开关关闭时一并隐藏）", DescriptionKey: "setting.field.general.visibility_demo.custom_secret_hint.description",
				Default: "", MaxLength: intPtr(64),
				VisibleWhen: &setting.VisibleWhen{Field: "feature_mode", Eq: "custom"},
			},
		},
	})
}

func registerWebSearchSetting(a *app.App) error {
	one, maxResults, maxTimeout := 1.0, float64(websearch.MaxResults), float64(websearch.MaxTimeoutSeconds)
	minResp, maxResp, stepResp := float64(webreader.MinResponseBytes), float64(webreader.ResponseBytesCeiling), float64(1<<20)
	return a.RegisterSettingDefinition(setting.Definition{
		Key: websearch.SettingKey, CategoryKey: "ai", GroupKey: "web_search", Scope: setting.ScopeTenant, Surface: auth.RealmTenant, Permission: ActionSettingList, SchemaVersion: 1,
		Title: "联网搜索", TitleKey: "setting.definition.ai.web_search.title",
		Description: "搜索词会发给搜索供应商。选择阿里云读取时，网页地址也会外发，搜索和读取可能分别计费。切换供应商保留密钥。", DescriptionKey: "setting.definition.ai.web_search.description",
		Fields: []setting.Field{
			{Key: "provider", Type: setting.FieldSelect, Label: "搜索供应商", LabelKey: "setting.field.ai.web_search.provider.label", Required: true, Default: websearch.Bocha, Options: []setting.FieldOption{
				{Value: websearch.Bocha, Label: "博查", LabelKey: "setting.option.ai.web_search.bocha"}, {Value: websearch.Aliyun, Label: "阿里云 CleverSee", LabelKey: "setting.option.ai.web_search.aliyun"},
			}},
			{Key: webreader.ReadProviderKey, Type: setting.FieldSelect, Label: "网页读取供应商", LabelKey: "setting.field.ai.web_search.read_provider.label", Required: true, Default: webreader.ProviderBuiltin, Options: []setting.FieldOption{
				{Value: webreader.ProviderBuiltin, Label: "内置", LabelKey: "setting.option.ai.web_search.builtin"}, {Value: webreader.ProviderAliyun, Label: "阿里云 CleverSee", LabelKey: "setting.option.ai.web_search.aliyun"},
			}},
			{Key: "bocha_api_key", Type: setting.FieldSecret, Label: "博查 API Key", LabelKey: "setting.field.ai.web_search.bocha_api_key.label", MaxLength: intPtr(1024), VisibleWhen: &setting.VisibleWhen{Field: "provider", Eq: websearch.Bocha}},
			{Key: "aliyun_api_key", Type: setting.FieldSecret, Label: "阿里云 CleverSee API Key", LabelKey: "setting.field.ai.web_search.aliyun_api_key.label", MaxLength: intPtr(1024), VisibleWhen: &setting.VisibleWhen{AnyOf: []setting.VisibilityCondition{{Field: "provider", Eq: websearch.Aliyun}, {Field: webreader.ReadProviderKey, Eq: webreader.ProviderAliyun}}}},
			{Key: "max_results", Type: setting.FieldNumber, Label: "最大结果条数", LabelKey: "setting.field.ai.web_search.max_results.label", Required: true, Default: 5, Min: &one, Max: &maxResults, Step: &one},
			{Key: "timeout_seconds", Type: setting.FieldNumber, Label: "总超时（秒）", LabelKey: "setting.field.ai.web_search.timeout_seconds.label", Required: true, Default: 30, Min: &one, Max: &maxTimeout, Step: &one},
			{Key: webreader.ReadMaxResponseBytesKey, Type: setting.FieldNumber, Label: "网页读取响应上限（字节）", LabelKey: "setting.field.ai.web_search.read_max_response_bytes.label", Required: true, Default: float64(webreader.MaxResponseBytes), Min: &minResp, Max: &maxResp, Step: &stepResp},
		},
	})
}
