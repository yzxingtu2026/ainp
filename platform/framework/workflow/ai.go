package workflow

import (
	"context"
	"encoding/json"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"gorm.io/gorm"
)

// AgentRuntime is shared by published graphs, draft runs and isolated debugging.
// The actor context identifies the admitted workflow and node run.
type AgentRuntime interface {
	WorkflowAgentCatalog(context.Context) (AgentCatalog, error)
	ValidateWorkflowAgent(context.Context, AgentConfig) ([]string, error)
	InterruptWorkflowAgent(context.Context) (string, error)
	RunWorkflowAgent(context.Context, AgentRequest, func(*gorm.DB, AgentOutput) error) (AgentOutput, error)
}
type AgentOutput struct {
	Knowledge  *KnowledgeSummary `json:"knowledge,omitempty" title:"知识检索"`
	Text       string            `json:"text" title:"末轮文本"`
	Structured json.RawMessage   `json:"structured,omitempty" title:"结构化结果"`
	AgentRunID string            `json:"agent_run_id" title:"智能体运行标识"`
	Usage      map[string]int64  `json:"usage,omitempty" title:"用量"`
}
type agentSource struct {
	MediaRef
	Path string `json:"path,omitempty" title:"素材变量路径"`
}
type agentArguments struct {
	References []agentSource `json:"references,omitempty" title:"图片与文档"`
	ModelAlias string        `json:"model_alias,omitempty" title:"语言模型"`
	Message    string        `json:"message,omitempty" title:"用户消息" x-ainp-multiline:"true"`
}
type MediaRuntime interface {
	Catalog(context.Context) ([]aimodelruntime.GenerationModel, error)
	Validate(context.Context, Node) error
	Generate(context.Context, MediaRequest) (MediaOutput, error)
}

// MediaRequest is built from the admitted node and its resolved, pinned input.
// Recovery and checkpoint controls are supplied by the runner, never the graph.
type MediaRequest struct {
	Kind              string
	Arguments         MediaArguments
	WaiveConfirmation bool                             `json:"-"`
	Resume            bool                             `json:"-"`
	ReturnedCount     int                              `json:"-"`
	RecordCount       func(int) error                  `json:"-"`
	ObserveVideo      aimodelruntime.VideoTaskObserver `json:"-"`
}

// The portable graph carries intent only. The tenant/model-specific constraints
// are provided separately by MediaRuntime.Catalog and rechecked on execution.
type MediaArguments struct {
	Instruction   string           `json:"instruction,omitempty" validate:"omitempty,max=600" title:"语音指令" description:"自然语言控制情感、语速、风格或方言，平台最多 600 个 Unicode 字符；仅对支持指令的协议开放，旧百炼 Qwen3-TTS 不支持。" x-ainp-multiline:"true"`
	Text          string           `json:"text,omitempty" validate:"omitempty,max=600" title:"朗读文本" x-ainp-multiline:"true"`
	Voice         string           `json:"voice,omitempty" title:"音色" description:"语音合成填预置名或 ID，音频生成可填 speaker://ID。" x-ainp-doc-link:"百炼系统音色=https://help.aliyun.com/zh/model-studio/non-realtime-tts-user-guide#bac280ddf5a1u|方舟豆包 TTS 2.0（speaker:// ID）=https://docs.volcengine.com/docs/DoubaoVoice/Tonelist-1"`
	Language      string           `json:"language,omitempty" title:"语言"`
	SampleRate    *int             `json:"sample_rate,omitempty" validate:"omitempty,min=1" title:"采样率（Hz）"`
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
	MediaRef
	Role aimodelruntime.VideoReferenceRole `json:"role,omitempty" title:"图片角色"`
}
type AgentConfig struct {
	KnowledgeCodes []string       `json:"knowledge_codes,omitempty" title:"知识库编码" validate:"omitempty,max=16"`
	OutputMode     string         `json:"output_mode,omitempty" title:"输出模式" validate:"omitempty,oneof=text structured"`
	OutputSchema   map[string]any `json:"output_schema,omitempty" title:"输出结构"`
	Mode           string         `json:"mode,omitempty" title:"智能体模式" validate:"omitempty,oneof=custom reference"`
	SystemPrompt   string         `json:"system_prompt,omitempty" title:"系统提示词" x-ainp-multiline:"true"`
	Tools          []string       `json:"tools,omitempty" title:"允许使用的工具"`
	ReferenceTools []string       `json:"reference_tools,omitempty" title:"引用版本的工具范围"`
	aimodelruntime.ChatOptions

	MessageTemplate string            `json:"message_template,omitempty" title:"输入模板（用 {{message}} 引用消息）"`
	AgentCode       string            `json:"agent_code,omitempty" title:"智能体编码"`
	AgentVersion    int               `json:"agent_version,omitempty" validate:"omitempty,min=1" title:"发布版本号"`
	Arguments       *agentArguments   `json:"arguments,omitempty" title:"消息参数"`
	Mapping         map[string]string `json:"mapping,omitempty" title:"字段映射"`
	TimeoutSeconds  int               `json:"timeout_seconds,omitempty" validate:"omitempty,min=1" title:"超时秒数"`
}
type mediaConfig struct {
	WaiveConfirmation bool              `json:"waive_confirmation" validate:"required" title:"允许工作流付费生成"`
	Arguments         *MediaArguments   `json:"arguments,omitempty" title:"生成参数"`
	Mapping           map[string]string `json:"mapping,omitempty" title:"字段映射"`
}
