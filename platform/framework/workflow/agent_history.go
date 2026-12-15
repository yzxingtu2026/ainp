package workflow

import (
	"context"
	"time"
)

// AgentHistoryReader supplements workflow node history for runtimes that persist agent runs.
type AgentHistoryReader interface {
	WorkflowAgentHistory(ctx context.Context, workflowRunID string, nodeRunIDs []string) (map[string]*AgentExecution, error)
}

type AgentExecution struct {
	ID          string            `json:"id" title:"智能体运行标识"`
	Status      string            `json:"status" title:"智能体状态"`
	Compactions int               `json:"compactions" title:"已完成压缩次数"`
	Steps       []AgentStepRecord `json:"steps,omitempty" title:"模型与工具步骤"`
	Models      []AgentModelCall  `json:"models,omitempty" title:"模型调用账本"`
}

type AgentStepRecord struct {
	Index      int        `json:"index" title:"步骤序号"`
	Type       string     `json:"type" title:"步骤类型"`
	Status     string     `json:"status" title:"步骤状态"`
	ToolID     string     `json:"tool_id,omitempty" title:"工具"`
	StartedAt  *time.Time `json:"started_at,omitempty" title:"开始时间"`
	FinishedAt *time.Time `json:"finished_at,omitempty" title:"结束时间"`
}

type AgentModelCall struct {
	ID           string     `json:"id" title:"模型调用标识"`
	Alias        string     `json:"alias,omitempty" title:"模型别名"`
	Status       string     `json:"status" title:"调用状态"`
	StartedAt    time.Time  `json:"started_at" title:"开始时间"`
	FinishedAt   *time.Time `json:"finished_at,omitempty" title:"结束时间"`
	InputTokens  *int64     `json:"input_tokens,omitempty" title:"输入 Token"`
	OutputTokens *int64     `json:"output_tokens,omitempty" title:"输出 Token"`
	CostUSD      *string    `json:"cost_usd,omitempty" title:"美元费用"`
}
