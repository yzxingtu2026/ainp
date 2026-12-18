package memory

import (
	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"time"
)

type MemoryItem struct {
	ProjectID          *string                `gorm:"size:128" json:"project_id,omitempty" title:"项目标识"`
	MemoryClass        string                 `gorm:"size:24;not null;default:semantic" json:"memory_class" title:"记忆类别"`
	Inferred           bool                   `gorm:"not null;default:false" json:"inferred" title:"推断记忆"`
	ForgottenAt        *time.Time             `json:"-"`
	ID                 string                 `gorm:"primaryKey;size:64" json:"id" title:"标识"`
	TenantID           string                 `gorm:"size:64;not null;index:idx_ai_memory_scope,priority:1;index:idx_ai_memory_current,priority:1" json:"-"`
	UserID             string                 `gorm:"size:64;not null;index:idx_ai_memory_scope,priority:2;index:idx_ai_memory_current,priority:2" json:"user_id" title:"用户标识"`
	AgentID            *string                `gorm:"size:64;index:idx_ai_memory_scope,priority:3" json:"agent_id,omitempty" title:"智能体标识"`
	Type               aimemory.ItemType      `gorm:"size:24;not null;index:idx_ai_memory_current,priority:3" json:"type" title:"类型"`
	Status             aimemory.ItemStatus    `gorm:"size:24;not null;index:idx_ai_memory_current,priority:4" json:"status" title:"状态"`
	Summary            string                 `gorm:"size:512;not null" json:"summary" title:"摘要"`
	Content            string                 `gorm:"type:text;not null" json:"content" title:"内容"`
	Confidence         float64                `gorm:"not null" json:"confidence" title:"置信度"`
	Sensitivity        aimemory.Sensitivity   `gorm:"size:16;not null" json:"sensitivity" title:"敏感等级"`
	Importance         int                    `gorm:"not null" json:"importance" title:"重要程度"`
	Revision           uint64                 `gorm:"not null;default:1" json:"revision" title:"修订号"`
	OccurredAt         *time.Time             `json:"occurred_at,omitempty" title:"发生时间"`
	OccurredEndAt      *time.Time             `json:"occurred_end_at,omitempty" title:"发生结束时间"`
	OccurredTimezone   string                 `gorm:"size:64;not null;default:''" json:"occurred_timezone" title:"发生地时区"`
	LocalDate          *time.Time             `gorm:"type:date;index" json:"local_date,omitempty" title:"本地日期"`
	DatePrecision      aimemory.DatePrecision `gorm:"size:16;not null" json:"date_precision" title:"日期精度"`
	ObservedAt         time.Time              `gorm:"not null" json:"observed_at" title:"观测时间"`
	RecordedAt         time.Time              `gorm:"not null" json:"recorded_at" title:"记录时间"`
	ValidFrom          *time.Time             `json:"valid_from,omitempty" title:"生效时间"`
	ValidTo            *time.Time             `json:"valid_to,omitempty" title:"失效时间"`
	ExpiresAt          *time.Time             `gorm:"index" json:"expires_at,omitempty" title:"过期时间"`
	LastRecalledAt     *time.Time             `json:"last_recalled_at,omitempty" title:"最近召回时间"`
	RecallCount        uint64                 `gorm:"not null;default:0" json:"recall_count" title:"召回次数"`
	SupersedesItemID   *string                `gorm:"size:64;index" json:"supersedes_item_id,omitempty" title:"被替代的记忆标识"`
	EvaluationID       *string                `gorm:"size:64;index" json:"evaluation_id,omitempty" title:"评估标识"`
	AgentVersionID     *string                `gorm:"size:64" json:"agent_version_id,omitempty" title:"智能体版本标识"`
	PolicyJSON         []byte                 `gorm:"type:jsonb" json:"policy,omitempty" title:"策略"`
	PromptVersion      string                 `gorm:"size:32;not null;default:''" json:"prompt_version,omitempty" title:"提示词版本"`
	SchemaVersion      string                 `gorm:"size:32;not null;default:''" json:"schema_version,omitempty" title:"结构版本"`
	ArgumentsHash      string                 `gorm:"size:64;not null;default:''" json:"arguments_hash,omitempty" title:"参数摘要"`
	ExplicitUserIntent bool                   `gorm:"not null;default:false" json:"explicit_user_intent" title:"用户已明确表达意图"`
	AttributeKey       string                 `gorm:"size:64;not null;default:''" json:"attribute_key,omitempty" title:"属性键"`
	AttributeValue     string                 `gorm:"size:512;not null;default:''" json:"attribute_value,omitempty" title:"属性值"`
	CreatedAt          time.Time              `json:"created_at" title:"创建时间"`
	UpdatedAt          time.Time              `json:"updated_at" title:"更新时间"`
}

func (MemoryItem) TableName() string { return "ai_memory_items" }

type MemoryItemVersion struct {
	ID          string `gorm:"primaryKey;size:64"`
	TenantID    string `gorm:"size:64;not null"`
	UserID      string `gorm:"size:64;not null"`
	ItemID      string `gorm:"size:64;not null"`
	Revision    uint64
	Summary     string `gorm:"size:512;not null"`
	Content     string `gorm:"type:text;not null"`
	ContentHash string `gorm:"size:64;not null"`
	CreatedAt   time.Time
}

func (MemoryItemVersion) TableName() string { return "ai_memory_item_versions" }

type MemoryEvidence struct {
	ID                     string              `gorm:"primaryKey;size:64" title:"证据标识"`
	TenantID               string              `gorm:"size:64;not null" title:"租户标识"`
	UserID                 string              `gorm:"size:64;not null" title:"用户标识"`
	ItemID                 string              `gorm:"size:64;not null" title:"记忆标识"`
	SourceKind             aimemory.SourceKind `gorm:"size:24;not null" title:"来源类型"`
	ConversationID         *string             `gorm:"size:64" title:"会话标识" nullable:"true"`
	MessageID              *string             `gorm:"size:64" title:"消息标识" nullable:"true"`
	RunID                  *string             `gorm:"size:64" title:"运行标识" nullable:"true"`
	AgentID                *string             `gorm:"size:64" title:"智能体标识" nullable:"true"`
	AgentVersionID         *string             `gorm:"size:64" title:"智能体版本标识" nullable:"true"`
	ActorUserID            *string             `gorm:"size:64" title:"操作者标识" nullable:"true"`
	ExtractionInvocationID *string             `gorm:"size:64" title:"提取调用标识" nullable:"true"`
	Citation               string              `gorm:"size:512;not null;default:''" title:"引文"`
	ContentHash            string              `gorm:"size:64;not null" title:"内容摘要"`
	SourceRevision         uint64              `gorm:"not null;default:1" title:"来源修订号"`
	RevokedAt              *time.Time          `title:"撤销时间" nullable:"true"`
	CreatedAt              time.Time           `title:"创建时间"`
}

func (MemoryEvidence) TableName() string { return "ai_memory_evidence" }

type MemoryProjection struct {
	ID                       string                    `gorm:"primaryKey;size:64"`
	TenantID                 string                    `gorm:"size:64;not null"`
	UserID                   string                    `gorm:"size:64;not null"`
	ItemID                   string                    `gorm:"size:64;not null"`
	Kind                     aimemory.ProjectionKind   `gorm:"size:24;not null"`
	Status                   aimemory.ProjectionStatus `gorm:"size:16;not null"`
	ItemRevision             uint64                    `gorm:"not null"`
	ContentHash              string                    `gorm:"size:64;not null"`
	ModelAlias, DeploymentID string                    `gorm:"size:64"`
	Dimensions               int                       `gorm:"not null;default:0"`
	SearchText               string                    `gorm:"type:text"`
	VectorJSON               []byte                    `gorm:"type:jsonb"`
	CreatedAt, UpdatedAt     time.Time
}

func (MemoryProjection) TableName() string { return "ai_memory_projections" }

type MemoryDaySummary struct {
	ID                   string `gorm:"primaryKey;size:64"`
	TenantID             string `gorm:"size:64;not null"`
	UserID               string `gorm:"size:64;not null"`
	AgentID              *string
	LocalDate            time.Time `gorm:"type:date"`
	Timezone             string    `gorm:"size:64;not null"`
	SourceRevision       uint64
	Status               aimemory.ProjectionStatus `gorm:"size:16;not null"`
	Summary              string                    `gorm:"type:text;not null"`
	ContentHash          string                    `gorm:"size:64;not null"`
	DateGroup            string                    `gorm:"size:32;not null;default:'exact'"`
	PolicyVersion        string                    `gorm:"size:32;not null;default:''"`
	ModelInvocationID    *string                   `gorm:"size:64"`
	SourceItemsJSON      []byte                    `gorm:"type:jsonb;not null;default:'[]'"`
	CreatedAt, UpdatedAt time.Time
}

func (MemoryDaySummary) TableName() string { return "ai_memory_day_summaries" }

type MemoryCurrentProfile struct {
	ID                   string `gorm:"primaryKey;size:64"`
	TenantID             string `gorm:"size:64;not null"`
	UserID               string `gorm:"size:64;not null"`
	AgentID              *string
	SourceRevision       uint64
	Status               aimemory.ProjectionStatus `gorm:"size:16;not null"`
	ProfileJSON          []byte                    `gorm:"type:jsonb;not null"`
	ContentHash          string                    `gorm:"size:64;not null"`
	PolicyVersion        string                    `gorm:"size:32;not null;default:''"`
	ModelInvocationID    *string                   `gorm:"size:64"`
	SourceItemsJSON      []byte                    `gorm:"type:jsonb;not null;default:'[]'"`
	CreatedAt, UpdatedAt time.Time
}

func (MemoryCurrentProfile) TableName() string { return "ai_memory_current_profiles" }

type MemoryEvaluation struct {
	ID                   string  `gorm:"primaryKey;size:64" json:"id"`
	TenantID             string  `gorm:"size:64;not null;uniqueIndex:ux_ai_memory_evaluation_run" json:"-"`
	UserID               string  `gorm:"size:64;not null" json:"user_id"`
	ConversationID       string  `gorm:"size:64;not null;index" json:"conversation_id"`
	RunID                string  `gorm:"size:64;not null;uniqueIndex:ux_ai_memory_evaluation_run" json:"run_id"`
	AgentVersionID       string  `gorm:"size:64;not null" json:"agent_version_id"`
	SequenceFrom         uint64  `gorm:"not null" json:"sequence_from"`
	SequenceTo           uint64  `gorm:"not null" json:"sequence_to"`
	Status               string  `gorm:"size:24;not null;index" json:"status"`
	CandidateCount       int     `gorm:"not null;default:0" json:"candidate_count"`
	InvocationID         *string `gorm:"size:64" json:"invocation_id,omitempty"`
	ArgumentsHash        string  `gorm:"size:64;not null" json:"arguments_hash"`
	ErrorCategory        string  `gorm:"size:64;not null;default:''" json:"error_category,omitempty"`
	Attempts             int     `gorm:"not null;default:0" json:"attempts"`
	CreatedAt, UpdatedAt time.Time
	CompletedAt          *time.Time
}

func (MemoryEvaluation) TableName() string { return "ai_memory_evaluations" }

type MemoryGovernanceDecision struct {
	ID             string  `gorm:"primaryKey;size:64"`
	TenantID       string  `gorm:"size:64;not null;index"`
	UserID         string  `gorm:"size:64;not null"`
	ItemID         string  `gorm:"size:64;not null;index"`
	ItemRevision   uint64  `gorm:"not null"`
	Action         string  `gorm:"size:32;not null"`
	Reason         string  `gorm:"size:64;not null"`
	RelatedItemID  *string `gorm:"size:64"`
	PolicyVersion  string  `gorm:"size:32;not null"`
	IdempotencyKey string  `gorm:"size:191;not null;uniqueIndex"`
	CreatedAt      time.Time
}

func (MemoryGovernanceDecision) TableName() string { return "ai_memory_governance_decisions" }

type MemoryRelation struct {
	ID         string `gorm:"primaryKey;size:64"`
	TenantID   string `gorm:"size:64;not null;uniqueIndex:ux_ai_memory_relation"`
	UserID     string `gorm:"size:64;not null"`
	FromItemID string `gorm:"size:64;not null;uniqueIndex:ux_ai_memory_relation"`
	ToItemID   string `gorm:"size:64;not null;uniqueIndex:ux_ai_memory_relation"`
	Kind       string `gorm:"size:24;not null;uniqueIndex:ux_ai_memory_relation"`
	CreatedAt  time.Time
}

func (MemoryRelation) TableName() string { return "ai_memory_relations" }

type MemoryConsolidationBatch struct {
	ID                   string `gorm:"primaryKey;size:64"`
	TenantID             string `gorm:"size:64;not null;uniqueIndex:ux_ai_memory_consolidation_user"`
	UserID               string `gorm:"size:64;not null;uniqueIndex:ux_ai_memory_consolidation_user"`
	Status               string `gorm:"size:24;not null;index"`
	WatermarkAt          *time.Time
	LeaseOwner           string `gorm:"size:128"`
	LeaseExpiresAt       *time.Time
	InvocationID         *string `gorm:"size:64"`
	PlanJSON             []byte  `gorm:"type:jsonb;not null;default:'{}'"`
	Attempts             int     `gorm:"not null;default:0"`
	ErrorCategory        string  `gorm:"size:64;not null;default:''"`
	CreatedAt, UpdatedAt time.Time
}

func (MemoryConsolidationBatch) TableName() string { return "ai_memory_consolidation_batches" }
