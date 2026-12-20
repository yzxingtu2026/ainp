package conversation

import (
	"encoding/json"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
)

const (
	ConversationPurposeWorkspace      = "workspace"
	ConversationPurposeBuilderPreview = "builder_preview"
)

type Conversation struct {
	AutoTitleState     string     `gorm:"size:16;not null;default:'';check:ck_ai_conversations_auto_title,auto_title_state IN ('','pending','generating')" json:"auto_title_state,omitempty" title:"自动标题状态"`
	AutoTitleClaimedAt *time.Time `json:"-" title:"自动标题 claim 时间"`
	Temporary          bool       `gorm:"not null;default:false" json:"temporary" title:"临时对话"`
	MemoryProjectID    *string    `gorm:"size:128" json:"memory_project_id,omitempty" title:"记忆项目标识"`
	ID                 string     `gorm:"primaryKey;size:64;uniqueIndex:ux_ai_conversations_tenant_id,priority:2" json:"id" title:"标识"`
	TenantID           string     `gorm:"size:64;not null;index:idx_ai_conversation_list,priority:1;uniqueIndex:ux_ai_conversations_tenant_id,priority:1" json:"-"`
	OwnerUserID        string     `gorm:"size:64;not null;index:idx_ai_conversation_list,priority:2" json:"owner_user_id" title:"所有者标识"`
	Title              string     `gorm:"size:256;not null" json:"title" title:"标题"`
	AgentID            string     `gorm:"size:64;not null;index" json:"agent_id" title:"智能体标识"`
	AgentVersionID     string     `gorm:"size:64;not null;index" json:"agent_version_id" title:"智能体版本标识"`
	Purpose            string     `gorm:"size:32;not null;default:workspace;index" json:"purpose" title:"用途"`
	Visibility         string     `gorm:"size:16;not null;index;check:ck_ai_conversations_visibility,visibility IN ('private','tenant')" json:"visibility" title:"可见范围"`
	Status             string     `gorm:"size:16;not null;index:idx_ai_conversation_list,priority:3;check:ck_ai_conversations_status,status IN ('active','archived')" json:"status" title:"状态"`
	LastMessageAt      *time.Time `gorm:"index:idx_ai_conversation_list,priority:4" json:"last_message_at,omitempty" title:"最近消息时间"`
	Revision           uint64     `gorm:"not null;default:1" json:"revision" title:"修订号"`
	CreatedAt          time.Time  `json:"created_at" title:"创建时间"`
	UpdatedAt          time.Time  `json:"updated_at" title:"更新时间"`
}

func (Conversation) TableName() string { return "ai_conversations" }

type ConversationMessage struct {
	ID               string          `gorm:"primaryKey;size:64;uniqueIndex:ux_ai_messages_tenant_id,priority:2" json:"id" title:"标识"`
	TenantID         string          `gorm:"size:64;not null;uniqueIndex:ux_ai_message_sequence,priority:1;uniqueIndex:ux_ai_message_idem,priority:1;uniqueIndex:ux_ai_messages_tenant_id,priority:1" json:"-"`
	ConversationID   string          `gorm:"size:64;not null;uniqueIndex:ux_ai_message_sequence,priority:2;uniqueIndex:ux_ai_message_idem,priority:2;index;index:idx_ai_messages_conversation_status,priority:1" json:"conversation_id" title:"会话标识"`
	Role             string          `gorm:"size:16;not null;check:ck_ai_messages_role,role IN ('user','assistant','system','tool')" json:"role" title:"消息角色"`
	Status           string          `gorm:"size:16;not null;index;index:idx_ai_messages_conversation_status,priority:2;check:ck_ai_messages_status,status IN ('queued','pending','committed','failed','cancelled')" json:"status" title:"状态"`
	Sequence         uint64          `gorm:"not null;uniqueIndex:ux_ai_message_sequence,priority:3" json:"sequence" title:"消息序号"`
	ReplyToMessageID *string         `gorm:"size:64;index" json:"reply_to_message_id,omitempty" title:"被回复消息标识"`
	RunID            *string         `gorm:"size:64;index" json:"run_id,omitempty" title:"运行标识"`
	AuthorUserID     *string         `gorm:"size:64" json:"author_user_id,omitempty" title:"作者标识"`
	Content          json.RawMessage `gorm:"type:jsonb;not null" json:"content" title:"内容"`
	IdempotencyKey   string          `gorm:"size:191;not null;uniqueIndex:ux_ai_message_idem,priority:3" json:"-"`
	CreatedAt        time.Time       `json:"created_at" title:"创建时间"`
	CommittedAt      *time.Time      `json:"committed_at,omitempty" title:"提交时间"`
	Interject        bool            `gorm:"not null;default:false" json:"interject" title:"插话消息"`

	ToolPermissionMode aitool.PermissionMode `gorm:"size:16;not null;default:'ask';check:ck_ai_messages_tool_permission_mode,tool_permission_mode IN ('ask','auto','full')" json:"-"`
}

func (ConversationMessage) TableName() string { return "ai_messages" }

type ContextSnapshot struct {
	ID                     string          `gorm:"primaryKey;size:64;uniqueIndex:ux_ai_context_snapshots_tenant_id,priority:2" json:"id"`
	TenantID               string          `gorm:"size:64;not null;uniqueIndex:ux_ai_snapshot_idem,priority:1;uniqueIndex:ux_ai_context_snapshots_tenant_id,priority:1" json:"-"`
	ConversationID         string          `gorm:"size:64;not null;uniqueIndex:ux_ai_snapshot_idem,priority:2;index" json:"conversation_id"`
	ConversationRevision   uint64          `gorm:"not null" json:"conversation_revision"`
	AgentVersionID         string          `gorm:"size:64;not null" json:"agent_version_id"`
	ModelDeploymentID      string          `gorm:"size:64;not null" json:"model_deployment_id"`
	SourceSequenceFrom     uint64          `gorm:"not null" json:"source_sequence_from"`
	SourceSequenceTo       uint64          `gorm:"not null;check:ck_ai_snapshot_range,source_sequence_from <= source_sequence_to" json:"source_sequence_to"`
	ParentSnapshotID       *string         `gorm:"size:64;index" json:"parent_snapshot_id,omitempty"`
	Kind                   string          `gorm:"size:16;not null;check:ck_ai_snapshot_kind,kind IN ('raw','assembled','compacted')" json:"kind"`
	PolicyVersion          string          `gorm:"size:32;not null" json:"policy_version"`
	SchemaVersion          string          `gorm:"size:32;not null;default:''" json:"schema_version"`
	PromptVersion          string          `gorm:"size:32;not null;default:''" json:"prompt_version"`
	SummarizerDeploymentID string          `gorm:"size:64;not null;default:''" json:"summarizer_deployment_id,omitempty"`
	CompactionDepth        int             `gorm:"not null;default:0;check:ck_ai_snapshot_depth,compaction_depth >= 0 AND compaction_depth <= 3" json:"compaction_depth"`
	Reason                 string          `gorm:"size:64;not null;default:''" json:"reason"`
	QualityStatus          string          `gorm:"size:16;not null;default:'valid';check:ck_ai_snapshot_quality,quality_status IN ('valid','invalid')" json:"quality_status"`
	TokenEstimate          int             `gorm:"not null" json:"token_estimate"`
	Status                 string          `gorm:"size:16;not null;check:ck_ai_snapshot_status,status IN ('ready','invalid')" json:"status"`
	Payload                json.RawMessage `gorm:"type:jsonb;not null" json:"payload"`
	RuntimeContextRefs     json.RawMessage `gorm:"type:jsonb;not null;default:'{}'" json:"runtime_context_refs,omitempty"`
	MemoryRecallRefs       json.RawMessage `gorm:"type:jsonb;not null;default:'[]'" json:"memory_recall_refs,omitempty"`
	PageContextRefs        json.RawMessage `gorm:"type:jsonb;not null;default:'{}'" json:"page_context_refs,omitempty"`
	IdempotencyKey         string          `gorm:"size:191;not null;uniqueIndex:ux_ai_snapshot_idem,priority:3" json:"-"`
	CreatedAt              time.Time       `json:"created_at"`
	Current                bool            `gorm:"-" json:"is_current"`
}

func (ContextSnapshot) TableName() string { return "ai_context_snapshots" }
