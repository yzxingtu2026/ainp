package notifications

import (
	"encoding/json"
	"time"
)

// JSON shapes returned by the in-app notification and template handlers.
type inAppNotificationView struct {
	ID         string          `json:"id" title:"通知标识"`
	Title      string          `json:"title" title:"标题"`
	Summary    string          `json:"summary" title:"摘要"`
	Body       string          `json:"body" title:"正文"`
	Icon       string          `json:"icon" title:"图标"`
	LocalIcon  string          `json:"local_icon" title:"本地图标"`
	ActionJSON json.RawMessage `json:"action_json" title:"跳转动作"`
	ReadAt     *time.Time      `json:"read_at" title:"已读时间" nullable:"true"`
	ArchivedAt *time.Time      `json:"archived_at" title:"归档时间" nullable:"true"`
	CreatedAt  time.Time       `json:"created_at" title:"创建时间"`
}

type unreadCountResult struct {
	UnreadCount int64 `json:"unread_count" title:"未读数量"`
}

type markReadResult struct {
	ID     string    `json:"id" title:"通知标识"`
	ReadAt time.Time `json:"read_at" title:"已读时间"`
}

type markAllReadResult struct {
	Affected int64 `json:"affected" title:"更新数量"`
}

type archiveResult struct {
	ID       string `json:"id" title:"通知标识"`
	Archived bool   `json:"archived" title:"已归档"`
}

type templateListResult struct {
	Items []templateView `json:"items" title:"通知模板列表"`
}

type templateView struct {
	DefinitionKey   string                 `json:"definition_key" title:"通知定义键"`
	Name            string                 `json:"name" title:"名称"`
	Description     string                 `json:"description" title:"说明"`
	Category        string                 `json:"category" title:"分类"`
	NameKey         string                 `json:"name_key" title:"名称翻译键"`
	DescriptionKey  string                 `json:"description_key" title:"说明翻译键"`
	Priority        string                 `json:"priority" title:"优先级"`
	AllowedChannels []string               `json:"allowed_channels" title:"可用渠道"`
	DefaultChannels []string               `json:"default_channels" title:"默认渠道"`
	Variables       []templateVariableView `json:"variables" title:"变量"`
	Templates       []templateVariantView  `json:"templates" title:"渠道模板"`
}

type templateVariableView struct {
	Name      string `json:"name" title:"名称"`
	Type      string `json:"type" title:"类型"`
	Required  bool   `json:"required" title:"必填"`
	Sensitive bool   `json:"sensitive" title:"敏感变量"`
}

type templateVariantView struct {
	Channel        string                `json:"channel" title:"渠道"`
	Locale         string                `json:"locale" title:"语言"`
	DefaultSubject string                `json:"default_subject" title:"默认主题"`
	DefaultBody    string                `json:"default_body" title:"默认正文"`
	HasOverride    bool                  `json:"has_override" title:"存在自定义模板"`
	Override       *templateOverrideView `json:"override" title:"自定义模板" nullable:"true"`
}

type templateOverrideView struct {
	Subject   string    `json:"subject" title:"主题"`
	Body      string    `json:"body" title:"正文"`
	Enabled   bool      `json:"enabled" title:"已启用"`
	UpdatedAt time.Time `json:"updated_at" title:"更新时间"`
}

type templateUpdateResult struct {
	Updated bool `json:"updated" title:"已更新"`
}

type templateResetResult struct {
	Reset bool `json:"reset" title:"已重置"`
}

type templatePreviewResult struct {
	Source   string `json:"source" title:"来源"`
	Version  int    `json:"version" title:"版本"`
	Channel  string `json:"channel" title:"渠道"`
	Locale   string `json:"locale" title:"语言"`
	Subject  string `json:"subject" title:"主题"`
	Body     string `json:"body" title:"正文"`
	Title    string `json:"title" title:"标题"`
	Summary  string `json:"summary" title:"摘要"`
	TextBody string `json:"text_body" title:"纯文本正文"`
	HTMLBody string `json:"html_body" title:"网页正文"`
	SMSText  string `json:"sms_text" title:"短信内容"`
	IMText   string `json:"im_text" title:"即时消息内容"`
}
