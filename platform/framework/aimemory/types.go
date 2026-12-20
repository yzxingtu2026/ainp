package aimemory

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

const SettingKeyPolicyDefaults = "ai.memory_policy"

type Policy struct {
	Enabled                 bool   `json:"enabled"`
	ExtractionModelAlias    string `json:"extraction_model_alias"`
	ConsolidationModelAlias string `json:"consolidation_model_alias,omitempty"`
	DisableAutoLearning     bool   `json:"disable_auto_learning,omitempty"`
	DisableExperience       bool   `json:"disable_experience,omitempty"`
	DisableHistoryReference bool   `json:"disable_history_reference,omitempty"`
	AgentSpecificScope      bool   `json:"agent_specific_scope"`
	MaxCandidatesPerTurn    int    `json:"max_candidates_per_turn"`
	MaxConsolidationItems   int    `json:"max_consolidation_items"`
	MaxRecallItems          int    `json:"max_recall_items"`
	MaxRecallTokens         int    `json:"max_recall_tokens"`
	// ExperienceTTLDays bounds uncorroborated experience notes, including
	// agent self-reflection grounded only in a task trajectory. Zero means
	// the default so immutable v1 snapshots keep their original semantics.
	ExperienceTTLDays int    `json:"experience_ttl_days,omitempty"`
	PolicyVersion     string `json:"policy_version"`
	PromptVersion     string `json:"prompt_version"`
	SchemaVersion     string `json:"schema_version"`
}

func SystemDefaultPolicy() Policy {
	return Policy{Enabled: false, ExtractionModelAlias: "default", MaxCandidatesPerTurn: 8, MaxConsolidationItems: 50, MaxRecallItems: 10, MaxRecallTokens: 2000, ExperienceTTLDays: 14, PolicyVersion: "1", PromptVersion: "2", SchemaVersion: "2"}
}

const DefaultExperienceTTLDays = 14

// ExperienceTTL resolves the effective lifetime of uncorroborated experience
// notes; frozen snapshots without the field keep the 14-day default.
func (p Policy) ExperienceTTL() time.Duration {
	days := p.ExperienceTTLDays
	if days == 0 {
		days = DefaultExperienceTTLDays
	}
	return time.Duration(days) * 24 * time.Hour
}

// UnmarshalJSON accepts immutable v1 snapshots without restoring review semantics.
func (p *Policy) UnmarshalJSON(data []byte) error {
	type canonical Policy
	v := struct {
		*canonical
		LegacyAutoSave *bool   `json:"auto_save_low_sensitive"`
		LegacyApproval *string `json:"write_approval_mode"`
	}{canonical: (*canonical)(p)}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return decoder.Decode(&v)
}

func (p Policy) Validate() error {
	if p.Enabled && p.ExtractionModelAlias == "" {
		return fmt.Errorf("%w: extraction alias required", ErrInvalidMemory)
	}
	if p.MaxCandidatesPerTurn < 1 || p.MaxCandidatesPerTurn > 100 || p.MaxConsolidationItems < 1 || p.MaxConsolidationItems > 1000 || p.MaxRecallItems < 1 || p.MaxRecallItems > 100 || p.MaxRecallTokens < 128 || p.MaxRecallTokens > 100000 {
		return fmt.Errorf("%w: invalid budget", ErrInvalidMemory)
	}
	if p.ExperienceTTLDays < 0 || p.ExperienceTTLDays > 90 {
		return fmt.Errorf("%w: invalid experience ttl", ErrInvalidMemory)
	}
	if p.PolicyVersion == "" || p.PromptVersion == "" || p.SchemaVersion == "" {
		return fmt.Errorf("%w: versions required", ErrInvalidMemory)
	}
	return nil
}

type ItemType string
type ItemStatus string
type SourceKind string
type DatePrecision string
type Sensitivity string
type ProjectionKind string
type ProjectionStatus string

const (
	TypePreference ItemType = "preference"
	TypeFact       ItemType = "fact"
	TypeContext    ItemType = "context"
	TypeEvent      ItemType = "event"

	StatusObserving  ItemStatus = "observing"
	StatusActive     ItemStatus = "active"
	StatusSuperseded ItemStatus = "superseded"
	StatusRevoked    ItemStatus = "revoked"
	StatusExpired    ItemStatus = "expired"
	StatusDeleted    ItemStatus = "deleted"

	SourceUserStatement SourceKind = "user_statement"
	SourceAssistant     SourceKind = "assistant_inference"
	SourceTool          SourceKind = "tool"
	SourceKnowledge     SourceKind = "knowledge"
	SourceWeb           SourceKind = "web"

	DateExactTime   DatePrecision = "exact_time"
	DateExactDay    DatePrecision = "exact_day"
	DateRange       DatePrecision = "range"
	DateApproximate DatePrecision = "approximate"
	DateUnknown     DatePrecision = "unknown"

	SensitivityNormal     Sensitivity = "normal"
	SensitivitySensitive  Sensitivity = "sensitive"
	SensitivityRestricted Sensitivity = "restricted"

	ProjectionExact   ProjectionKind = "exact"
	ProjectionFTS     ProjectionKind = "fts"
	ProjectionVector  ProjectionKind = "vector"
	ProjectionDay     ProjectionKind = "day_summary"
	ProjectionProfile ProjectionKind = "current_profile"

	ProjectionPending ProjectionStatus = "pending"
	ProjectionReady   ProjectionStatus = "ready"
	ProjectionStale   ProjectionStatus = "stale"
	ProjectionDeleted ProjectionStatus = "deleted"
)

var (
	ErrInvalidMemory = errors.New("invalid memory item")
	ErrUnsafeSource  = errors.New("non-user source cannot become an active user fact")
)

func ValidItemType(v ItemType) bool {
	return v == TypePreference || v == TypeFact || v == TypeContext || v == TypeEvent
}
func ValidStatus(v ItemStatus) bool {
	switch v {
	case StatusObserving, StatusActive, StatusSuperseded, StatusRevoked, StatusExpired, StatusDeleted:
		return true
	}
	return false
}
func ValidSource(v SourceKind) bool {
	switch v {
	case SourceUserStatement, SourceAssistant, SourceTool, SourceKnowledge, SourceWeb:
		return true
	}
	return false
}
func ValidDatePrecision(v DatePrecision) bool {
	switch v {
	case DateExactTime, DateExactDay, DateRange, DateApproximate, DateUnknown:
		return true
	}
	return false
}

// Class distinguishes short-lived execution state from durable user memory.
// Working data lives in Run/Step, session data in canonical messages.
type Class string

const (
	ClassWorking    Class = "working"
	ClassSession    Class = "session"
	ClassEpisodic   Class = "episodic"
	ClassSemantic   Class = "semantic"
	ClassProcedural Class = "procedural"
)

func (c Class) Durable() bool {
	return c == ClassEpisodic || c == ClassSemantic || c == ClassProcedural
}
