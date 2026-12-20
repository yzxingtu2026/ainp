package agent

import (
	"encoding/json"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"gorm.io/gorm"
	"time"
)

type Agent struct {
	ID                 string  `gorm:"primaryKey;size:64;uniqueIndex:ux_ai_agents_tenant_id,priority:2" json:"id" title:"智能体标识"`
	TenantID           string  `gorm:"size:64;not null;uniqueIndex:ux_ai_agents_tenant_code;uniqueIndex:ux_ai_agents_tenant_id,priority:1" json:"-"`
	OwnerUserID        *string `gorm:"size:64;index" json:"owner_user_id,omitempty" title:"所有者标识"`
	ContractKey        string  `gorm:"size:128;index" json:"contract_key,omitempty" title:"契约键"`
	ContractVersion    string  `gorm:"size:32" json:"contract_version,omitempty" title:"契约版本"`
	Code               string  `gorm:"size:64;not null;uniqueIndex:ux_ai_agents_tenant_code" json:"code" title:"编码"`
	Name               string  `gorm:"size:128;not null" json:"name" title:"智能体名称"`
	Description        string  `gorm:"size:512" json:"description" title:"说明"`
	AvatarAttachmentID *string `gorm:"size:64" json:"avatar_attachment_id,omitempty" title:"头像附件标识"`
	Source             string  `gorm:"size:16;not null;index" json:"source" title:"来源"`
	Visibility         string  `gorm:"size:16;not null;index" json:"visibility" title:"可见范围"`
	Status             string  `gorm:"size:16;not null;index" json:"status" title:"状态"`
	CurrentVersion     int     `gorm:"not null;default:0" json:"current_version" title:"当前版本"`
	// Builder 草稿：与元数据一同保存；Workspace/正式 Run 仍只消费 current Version。
	HasDraft                bool            `gorm:"not null;default:false" json:"has_draft" title:"有草稿"`
	DraftTenantInstructions string          `gorm:"type:text" json:"draft_tenant_instructions,omitempty" title:"草稿租户指令"`
	DraftModelAlias         string          `gorm:"size:64" json:"draft_model_alias,omitempty" title:"草稿模型别名"`
	DraftGenerationConfig   json.RawMessage `gorm:"type:jsonb;not null;default:'{}'" json:"draft_generation_config,omitempty" title:"草稿生成配置"`
	DraftToolPolicy         json.RawMessage `gorm:"type:jsonb;not null;default:'{}'" json:"draft_tool_policy,omitempty" title:"草稿工具策略"`
	DraftMemoryPolicy       json.RawMessage `gorm:"type:jsonb" json:"draft_memory_policy,omitempty" title:"草稿记忆策略"`
	Revision                uint64          `gorm:"not null;default:1" json:"revision" title:"修订号"`
	CreatedAt               time.Time       `json:"created_at" title:"创建时间"`
	UpdatedAt               time.Time       `json:"updated_at" title:"更新时间"`
}

func (Agent) TableName() string { return "ai_agents" }

const (
	AgentVersionKindRelease = "release"
	AgentVersionKindPreview = "preview"
)

type AgentVersion struct {
	ID                 string          `gorm:"primaryKey;size:64;uniqueIndex:ux_ai_agent_versions_tenant_id,priority:2" json:"id" title:"标识"`
	TenantID           string          `gorm:"size:64;not null;uniqueIndex:ux_ai_agent_version;uniqueIndex:ux_ai_agent_versions_tenant_id,priority:1" json:"-"`
	AgentID            string          `gorm:"size:64;not null;uniqueIndex:ux_ai_agent_version;index" json:"agent_id" title:"智能体标识"`
	Version            int             `gorm:"not null;uniqueIndex:ux_ai_agent_version" json:"version" title:"版本"`
	Kind               string          `gorm:"size:16;not null;default:release;index" json:"kind" title:"类别"`
	ContentHash        string          `gorm:"size:64;not null;default:''" json:"content_hash,omitempty" title:"内容摘要"`
	ModelAlias         string          `gorm:"size:64;not null" json:"model_alias" title:"模型别名"`
	TenantInstructions string          `gorm:"type:text" json:"tenant_instructions,omitempty" title:"租户指令"`
	GenerationConfig   json.RawMessage `gorm:"type:jsonb;not null;default:'{}'" json:"generation_config" title:"生成配置"`
	ToolPolicy         json.RawMessage `gorm:"type:jsonb;not null;default:'{}'" json:"tool_policy" title:"工具策略"`
	MemoryPolicy       json.RawMessage `gorm:"type:jsonb;not null;default:'{}'" json:"memory_policy" title:"记忆策略"`
	MemoryPolicySource string          `gorm:"size:32;not null;default:'system_default'" json:"memory_policy_source" title:"记忆策略来源"`
	CreatedBy          string          `gorm:"size:64;not null" json:"created_by" title:"创建人"`
	CreatedAt          time.Time       `json:"created_at" title:"创建时间"`
}

func (AgentVersion) TableName() string { return "ai_agent_versions" }

type AgentToolBinding struct {
	ID           string             `gorm:"primaryKey;size:64" json:"id" title:"标识"`
	TenantID     string             `gorm:"size:64;not null;uniqueIndex:ux_ai_agent_tool" json:"-"`
	AgentID      string             `gorm:"size:64;not null;uniqueIndex:ux_ai_agent_tool;index" json:"agent_id" title:"智能体标识"`
	ToolID       string             `gorm:"size:255;not null;uniqueIndex:ux_ai_agent_tool" json:"tool_id" title:"工具标识"`
	Source       string             `gorm:"size:32;not null" json:"source" title:"来源"`
	Status       string             `gorm:"size:16;not null" json:"status" title:"状态"`
	CreatedBy    string             `gorm:"size:64;not null" json:"created_by" title:"创建人"`
	CreatedAt    time.Time          `json:"created_at" title:"创建时间"`
	Required     bool               `gorm:"-" json:"required" title:"必需"`
	Name         string             `gorm:"-" json:"name,omitempty" title:"名称"`
	BindingMode  aitool.BindingMode `gorm:"-" json:"binding_mode,omitempty" title:"绑定模式"`
	LoadingMode  aitool.LoadingMode `gorm:"-" json:"loading_mode,omitempty" title:"加载模式"`
	BindingGroup string             `gorm:"-" json:"binding_group,omitempty" title:"绑定组"`
}

func (AgentToolBinding) TableName() string { return "ai_agent_tool_bindings" }

func AutoMigrateAgents(db *gorm.DB) error {
	return db.AutoMigrate(&Agent{}, &AgentVersion{}, &AgentToolBinding{}, &AgentSlotBinding{}, &AgentSlotPreference{})
}
