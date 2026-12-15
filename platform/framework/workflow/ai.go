package workflow

import (
	"context"
	"encoding/json"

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
type mediaArguments struct {
	Prompt string `json:"prompt,omitempty" validate:"omitempty,max=16000" title:"生成提示词" x-ainp-multiline:"true"`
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
	Arguments         *mediaArguments   `json:"arguments,omitempty" title:"生成参数"`
	Mapping           map[string]string `json:"mapping,omitempty" title:"字段映射"`
}
type MediaOutput struct {
	AttachmentID string `json:"attachment_id" title:"生成附件标识"`
}
