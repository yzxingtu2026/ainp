package workflow

import (
	"context"
	"encoding/json"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"gorm.io/gorm"
)

// AgentRuntime is the worker entry point for a published agent version.
// The actor context identifies the admitted workflow and node run.
type AgentRuntime interface {
	ValidateWorkflowAgent(context.Context, string, int) error
	InterruptWorkflowAgent(context.Context) (string, error)
	RunWorkflowAgent(context.Context, string, int, string, func(*gorm.DB, AgentOutput) error) (AgentOutput, error)
}
type AgentOutput struct {
	Text       string           `json:"text" title:"末轮文本"`
	Structured json.RawMessage  `json:"structured,omitempty" title:"结构化结果"`
	AgentRunID string           `json:"agent_run_id" title:"智能体运行标识"`
	Usage      map[string]int64 `json:"usage,omitempty" title:"用量"`
}
type agentArguments struct {
	Message string `json:"message,omitempty" title:"输入消息"`
}
type MediaRuntime interface {
	Catalog(context.Context) ([]aimodelruntime.GenerationModel, error)
	Validate(context.Context, Node) error
	Generate(context.Context, string, json.RawMessage) (MediaOutput, error)
}

// The portable graph carries intent only. The tenant/model-specific constraints
// are provided separately by MediaRuntime.Catalog and rechecked on execution.
type MediaArguments struct {
	ModelAlias    string           `json:"model_alias,omitempty" title:"生成模型"`
	Prompt        string           `json:"prompt,omitempty" validate:"omitempty,max=16000" title:"生成提示词" x-ainp-multiline:"true"`
	Size          string           `json:"size,omitempty" title:"尺寸"`
	AspectRatio   string           `json:"aspect_ratio,omitempty" title:"宽高比"`
	N             *int             `json:"n,omitempty" title:"图片数量"`
	OutputFormat  string           `json:"output_format,omitempty" title:"输出格式"`
	Background    string           `json:"background,omitempty" title:"背景"`
	Watermark     *bool            `json:"watermark,omitempty" title:"水印"`
	Resolution    string           `json:"resolution,omitempty" title:"分辨率"`
	Duration      *int             `json:"duration,omitempty" title:"时长（秒）"`
	Ratio         string           `json:"ratio,omitempty" title:"宽高比"`
	GenerateAudio *bool            `json:"generate_audio,omitempty" title:"生成音频"`
	References    []MediaReference `json:"references,omitempty" title:"参考图片"`
}
type MediaReference struct {
	AttachmentID string                            `json:"attachment_id" title:"图片附件" validate:"required"`
	Revision     string                            `json:"revision" title:"附件版本" validate:"required"`
	Role         aimodelruntime.VideoReferenceRole `json:"role,omitempty" title:"图片角色"`
}
type agentConfig struct {
	MessageTemplate string            `json:"message_template,omitempty" title:"输入模板（用 {{message}} 引用消息）"`
	AgentCode       string            `json:"agent_code" validate:"required" title:"智能体编码"`
	AgentVersion    int               `json:"agent_version" validate:"required,min=1" title:"发布版本号"`
	Arguments       *agentArguments   `json:"arguments,omitempty" title:"消息参数"`
	Mapping         map[string]string `json:"mapping,omitempty" title:"字段映射"`
	TimeoutSeconds  int               `json:"timeout_seconds,omitempty" validate:"omitempty,min=1,max=600" title:"超时秒数"`
}
type mediaConfig struct {
	WaiveConfirmation bool              `json:"waive_confirmation" validate:"required" title:"允许工作流付费生成"`
	Arguments         *MediaArguments   `json:"arguments,omitempty" title:"生成参数"`
	Mapping           map[string]string `json:"mapping,omitempty" title:"字段映射"`
}
type GeneratedAttachment struct {
	AttachmentID string `json:"attachment_id" title:"生成附件标识"`
}
type MediaOutput struct {
	AttachmentID string                `json:"attachment_id" title:"生成附件标识"`
	Images       []GeneratedAttachment `json:"images,omitempty" title:"生成图片（按返回顺序）"`
	Count        int                   `json:"count,omitempty" title:"图片数量"`
}
