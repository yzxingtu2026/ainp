package memory

import "time"

// Native memory tables are installed by migration 0106. Registering their
// models keeps the tenant data access inventory complete.
type MemoryNamespace struct {
	TenantID       string
	UserID         string
	ScopeKey       string
	AgentID        *string
	ProjectID      *string
	OrganizationID *string
	CreatedAt      time.Time
}

func (MemoryNamespace) TableName() string { return "ai_memory_namespaces" }

type MemoryProjectGrant struct {
	TenantID  string
	ProjectID string
	UserID    string
	RevokedAt *time.Time
	CreatedAt time.Time
}

func (MemoryProjectGrant) TableName() string { return "ai_memory_project_grants" }

type MemoryTopicHead struct {
	TenantID             string
	UserID               string
	ScopeKey             string
	Path                 string
	ItemID               string
	Revision             uint64
	ContentHash          string
	CreatedAt, UpdatedAt time.Time
}

func (MemoryTopicHead) TableName() string { return "ai_memory_topic_heads" }

type MemoryTopicChange struct {
	TenantID       string
	UserID         string
	ScopeKey       string
	IdempotencyKey string
	Path           string
	Revision       uint64
	ItemID         string
	PreviousHash   string
	ContentHash    string
	CreatedAt      time.Time
}

func (MemoryTopicChange) TableName() string { return "ai_memory_topic_changes" }

type MemoryCoordinationRecord struct {
	TenantID  string
	UserID    string
	ScopeKey  string
	Key       string
	Value     []byte
	Owner     *string
	ExpiresAt *time.Time
	UpdatedAt time.Time
}

func (MemoryCoordinationRecord) TableName() string { return "ai_memory_coordination" }

type MemoryDreamTouch struct {
	TenantID  string
	UserID    string
	ScopeKey  string
	SessionID string
	TouchedAt time.Time
}

func (MemoryDreamTouch) TableName() string { return "ai_memory_dream_touches" }
