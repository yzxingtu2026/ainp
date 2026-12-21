package modelruntime

import (
	"encoding/json"
	"time"
)

type Provider struct {
	ID                   string          `gorm:"primaryKey;size:64" json:"id" title:"标识"`
	TenantID             string          `gorm:"size:64;not null;uniqueIndex:ux_ai_providers_tenant_code" json:"-"`
	Code                 string          `gorm:"size:64;not null;uniqueIndex:ux_ai_providers_tenant_code" json:"code" title:"编码"`
	Name                 string          `gorm:"size:128;not null" json:"name" title:"名称"`
	Protocols            []string        `gorm:"column:protocols_json;type:jsonb;serializer:json;not null" json:"protocols" title:"协议"`
	Revision             int64           `gorm:"not null;default:1" json:"revision" title:"修订号"`
	BaseURL              string          `gorm:"size:512" json:"base_url" title:"服务地址"`
	CredentialCiphertext string          `gorm:"type:text;not null" json:"-"`
	CredentialConfigured bool            `gorm:"-" json:"credential_configured" title:"已配置凭据"`
	Status               string          `gorm:"size:32;not null;default:enabled" json:"status" title:"状态"`
	ConfigJSON           json.RawMessage `gorm:"type:jsonb;not null;default:'{}'" json:"config_json" title:"配置"`
	CreatedAt            time.Time       `json:"created_at" title:"创建时间"`
	UpdatedAt            time.Time       `json:"updated_at" title:"更新时间"`
}

func (Provider) TableName() string { return "ai_providers" }

type Deployment struct {
	Protocol         string          `gorm:"size:64;not null" json:"protocol" title:"执行协议"`
	Revision         int64           `gorm:"not null;default:1" json:"revision" title:"修订号"`
	ID               string          `gorm:"primaryKey;size:64" json:"id" title:"标识"`
	TenantID         string          `gorm:"size:64;not null;uniqueIndex:ux_ai_deployments_tenant_code" json:"-"`
	ProviderID       string          `gorm:"size:64;not null;uniqueIndex:ux_ai_deployments_provider_remote;index" json:"provider_id" title:"供应商标识"`
	Code             string          `gorm:"size:64;not null;uniqueIndex:ux_ai_deployments_tenant_code" json:"code" title:"编码"`
	RemoteModelID    string          `gorm:"size:255;not null;uniqueIndex:ux_ai_deployments_provider_remote" json:"remote_model_id" title:"远端模型标识"`
	DisplayName      string          `gorm:"size:128;not null" json:"display_name" title:"显示名称"`
	ModelType        string          `gorm:"size:32;not null;check:ai_model_deployments_model_type_check,model_type IN ('chat','embedding','rerank','image','video','speech','audio','transcription')" json:"model_type" title:"模型类型"`
	CapabilitiesJSON json.RawMessage `gorm:"type:jsonb;not null" json:"capabilities_json" title:"能力配置"`
	LimitsJSON       json.RawMessage `gorm:"type:jsonb;not null" json:"limits_json" title:"模型限制"`
	Status           string          `gorm:"size:32;not null;default:enabled" json:"status" title:"状态"`
	ConfigJSON       json.RawMessage `gorm:"type:jsonb;not null;default:'{}'" json:"config_json" title:"配置"`
	CreatedAt        time.Time       `json:"created_at" title:"创建时间"`
	UpdatedAt        time.Time       `json:"updated_at" title:"更新时间"`
}

func (Deployment) TableName() string { return "ai_model_deployments" }

type Alias struct {
	ID           string    `gorm:"primaryKey;size:64" json:"id" title:"标识"`
	TenantID     string    `gorm:"size:64;not null;uniqueIndex:ux_ai_aliases_tenant_code" json:"-"`
	Code         string    `gorm:"size:64;not null;uniqueIndex:ux_ai_aliases_tenant_code" json:"code" title:"编码"`
	DeploymentID string    `gorm:"size:64;not null;index" json:"deployment_id" title:"部署标识"`
	CreatedAt    time.Time `json:"created_at" title:"创建时间"`
	UpdatedAt    time.Time `json:"updated_at" title:"更新时间"`
}

func (Alias) TableName() string { return "ai_model_aliases" }

type ModelInvocation struct {
	MediaFailure             json.RawMessage `gorm:"type:jsonb" json:"media_failure,omitempty" title:"媒体生成错误"`
	ID                       string          `gorm:"primaryKey;size:64" json:"id"`
	TenantID                 string          `gorm:"size:64;not null;index" json:"-"`
	UserID                   string          `gorm:"size:64;not null;index" json:"user_id"`
	SessionID                string          `gorm:"size:64" json:"session_id,omitempty"`
	AgentID                  *string         `gorm:"size:64" json:"agent_id,omitempty"`
	AgentRunID               *string         `gorm:"size:64" json:"agent_run_id,omitempty"`
	ModelAlias               string          `gorm:"size:64;not null" json:"model_alias"`
	ProviderID               string          `gorm:"size:64;not null" json:"provider_id"`
	DeploymentID             string          `gorm:"size:64;not null" json:"deployment_id"`
	RemoteModelID            string          `gorm:"size:255;not null" json:"remote_model_id"`
	Mode                     string          `gorm:"size:16;not null;check:ai_model_invocations_mode_check,mode IN ('generate','stream','embedding','image','video','speech','audio')" json:"mode"`
	StructuredOutputStrategy string          `gorm:"size:32" json:"structured_output_strategy,omitempty"`
	Status                   string          `gorm:"size:16;not null;index" json:"status"`
	StartedAt                time.Time       `gorm:"not null" json:"started_at"`
	FirstTokenAt             *time.Time      `json:"first_token_at,omitempty"`
	FinishedAt               *time.Time      `json:"finished_at,omitempty"`
	LatencyMS                *int64          `json:"latency_ms,omitempty"`
	FirstTokenLatencyMS      *int64          `json:"first_token_latency_ms,omitempty"`
	InputTokens              *int64          `json:"input_tokens,omitempty"`
	OutputTokens             *int64          `json:"output_tokens,omitempty"`
	TotalTokens              *int64          `json:"total_tokens,omitempty"`
	CachedInputTokens        *int64          `json:"cached_input_tokens,omitempty"`
	ReasoningTokens          *int64          `json:"reasoning_tokens,omitempty"`
	CostUSD                  *string         `gorm:"type:numeric" json:"cost_usd,omitempty"`
	AudioDurationMS          *int64          `gorm:"check:ai_model_invocations_audio_duration_ms_check,audio_duration_ms >= 0" json:"audio_duration_ms,omitempty"`
	InputCharacters          *int64          `gorm:"check:ai_model_invocations_input_characters_check,input_characters >= 0" json:"input_characters,omitempty"`
	VideoSeconds             *int64          `json:"video_seconds,omitempty"`
	UsageReported            bool            `gorm:"not null;default:false" json:"usage_reported"`
	FinishReason             string          `gorm:"size:32" json:"finish_reason,omitempty"`
	ErrorCategory            string          `gorm:"size:64" json:"error_category,omitempty"`
	SafeSummary              string          `gorm:"size:255;not null;default:''" json:"safe_summary,omitempty"`
	ProviderRequestID        string          `gorm:"size:255" json:"provider_request_id,omitempty"`
	RequestID                string          `gorm:"size:64;index" json:"request_id,omitempty"`
	TraceID                  string          `gorm:"size:64;index" json:"trace_id,omitempty"`
	InputModalitiesJSON      json.RawMessage `gorm:"type:jsonb;not null;default:'[]'" json:"input_modalities"`
	InputAttachmentCount     int             `gorm:"not null;default:0" json:"input_attachment_count"`
	InputAttachmentBytes     int64           `gorm:"not null;default:0" json:"input_attachment_bytes"`
	EmbeddingPurpose         string          `gorm:"size:32" json:"embedding_purpose,omitempty"`
	EmbeddingItemCount       int             `gorm:"not null;default:0" json:"embedding_item_count"`
	EmbeddingTextBytes       int64           `gorm:"not null;default:0" json:"embedding_text_bytes"`
	EmbeddingDimensions      *int            `json:"embedding_dimensions,omitempty"`
	EmbeddingSubBatches      *int            `json:"embedding_sub_batches,omitempty"`
	CreatedAt                time.Time       `json:"created_at"`
	UpdatedAt                time.Time       `json:"updated_at"`
}

func (ModelInvocation) TableName() string { return "ai_model_invocations" }
