package studio

import (
	"encoding/json"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"gorm.io/gorm"
)

const (
	Draft     = "draft"
	Published = "published"
)

type Workflow struct {
	InputSchema        *workflow.ManualInputSchema `gorm:"-" json:"input_schema" title:"已发布版本的输入结构"`
	ID                 string                      `gorm:"primaryKey" json:"id" title:"工作流标识"`
	TenantID           string                      `gorm:"not null" json:"-"`
	OwnerID            string                      `json:"owner_id" title:"创建主体"`
	Code               string                      `json:"code" title:"工作流编码"`
	Name               string                      `json:"name" title:"名称"`
	Description        string                      `json:"description" title:"说明"`
	Enabled            bool                        `json:"enabled" title:"启用"`
	PublishedVersionID *string                     `json:"published_version_id" title:"已发布版本标识"`
	Revision           int64                       `json:"revision" title:"修订号"`
	CreatedAt          time.Time                   `json:"created_at" title:"创建时间"`
	UpdatedAt          time.Time                   `json:"updated_at" title:"更新时间"`
	DeletedAt          gorm.DeletedAt              `gorm:"index" json:"-"`
}

func (Workflow) TableName() string { return "workflows" }

type WorkflowVersion struct {
	ID         string         `gorm:"primaryKey" json:"id" title:"版本标识"`
	TenantID   string         `gorm:"not null" json:"-"`
	WorkflowID string         `json:"workflow_id" title:"工作流标识"`
	Number     int64          `json:"number" title:"版本号"`
	Status     string         `json:"status" title:"版本状态"`
	GraphJSON  workflow.Graph `gorm:"serializer:json;type:jsonb" json:"graph_json" title:"画布图"`
	CreatedAt  time.Time      `json:"created_at" title:"创建时间"`
}

func (WorkflowVersion) TableName() string { return "workflow_versions" }

type RunSnapshot struct {
	Status     string          `json:"status" title:"状态"`
	InputJSON  json.RawMessage `gorm:"type:jsonb" json:"input_json" title:"输入快照"`
	OutputJSON json.RawMessage `gorm:"type:jsonb" json:"output_json" title:"输出快照"`
	Error      string          `json:"error,omitempty" title:"错误"`
	StartedAt  time.Time       `json:"started_at" title:"开始时间"`
	FinishedAt *time.Time      `json:"finished_at" title:"结束时间"`
}
type WorkflowRun struct {
	DraftRevision     *int64              `json:"-"`
	VideoTasks        []VideoNodeProgress `gorm:"-" json:"video_tasks,omitempty" title:"视频任务阶段"`
	NodeDebugSnapshot *NodeDebugSnapshot  `gorm:"serializer:json;type:jsonb" json:"-"`
	GraphSnapshot     *workflow.Graph     `gorm:"serializer:json;type:jsonb" json:"graph_snapshot,omitempty" title:"草稿图快照"`

	OwnerAuthVersion uint64  `json:"-"`
	SourceEventID    *string `json:"source_event_id,omitempty" title:"来源事件标识"`
	TriggerID        *string `json:"trigger_id,omitempty" title:"触发器标识"`
	WorkerJobID      string  `json:"-"`
	WorkerAttempt    int     `json:"-"`
	ID               string  `gorm:"primaryKey" json:"id" title:"记录标识"`
	TenantID         string  `gorm:"not null" json:"-"`
	WorkflowID       string  `json:"workflow_id" title:"工作流标识"`
	SessionID        string  `json:"-"`
	AuthVersion      uint64  `json:"-"`
	ClientSurface    string  `json:"-"`
	Audience         string  `json:"-"`
	AgentRunID       string  `json:"-"`
	ToolInvocationID string  `json:"-"`
	Depth            int     `json:"depth" title:"触发深度"`
	VersionID        string  `json:"version_id" title:"版本标识"`
	TriggerSource    string  `json:"trigger_source" title:"触发来源"`
	TriggeredBy      string  `json:"triggered_by" title:"触发者"`
	RunSnapshot
}

func (WorkflowRun) TableName() string { return "workflow_runs" }

type WorkflowNodeRun struct {
	MediaFailure *aimodelruntime.MediaFailure `gorm:"serializer:json;type:jsonb" json:"media_failure,omitempty" title:"媒体生成错误"`
	Agent        *workflow.AgentExecution     `gorm:"-" json:"agent,omitempty" title:"智能体执行记录"`

	VideoTask      *videoTask     `gorm:"serializer:json;type:jsonb" json:"-"`
	Revision       int64          `json:"-"`
	Video          *VideoProgress `gorm:"-" json:"video,omitempty" title:"视频任务阶段"`
	SkippedSources []string       `gorm:"serializer:json;type:jsonb" json:"skipped_sources,omitempty" title:"被分支跳过的来源路径"`
	ParentRunID    *string        `json:"parent_run_id,omitempty" title:"所属迭代节点运行"`
	ItemIndex      *int           `json:"item_index,omitempty" title:"迭代下标"`
	ID             string         `gorm:"primaryKey" json:"id" title:"记录标识"`
	TenantID       string         `gorm:"not null" json:"-"`
	RunID          string         `json:"run_id" title:"运行标识"`
	NodeID         string         `json:"node_id" title:"画布节点标识"`
	RunSnapshot
}

func (WorkflowNodeRun) TableName() string { return "workflow_node_runs" }

func init() {
	for _, m := range []any{connectorRecord{}, WorkflowTrigger{}, Workflow{}, WorkflowVersion{}, WorkflowRun{}, WorkflowNodeRun{}} {
		_, softDelete := m.(Workflow)
		if err := tenant.DefaultRegistry.Register(m, tenant.ModelOptions{Kind: tenant.TenantOwned, InjectOnCreate: true, SoftDelete: softDelete}); err != nil {
			panic(err)
		}
	}
}
