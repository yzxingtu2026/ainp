package memory

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aiconversation"
	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/diagnostic"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/logging"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/prompt"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/conversation"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type AgentRun = conversation.AgentRun
type ConversationMessage = conversation.ConversationMessage
type agentVersionProjection struct {
	ID, AgentID  string
	MemoryPolicy json.RawMessage
}

const (
	MemoryExtractionJobType       = "ai.memory.evaluate_run"
	MemoryExtractionPromptVersion = "2"
	MemoryExtractionSchemaVersion = "3"

	memoryExtractionInvalidCandidateTimezone = "invalid_candidate_timezone"
	memoryExtractionInvalidRuntimeTimezone   = "invalid_runtime_timezone"
)

type memoryExtractionValidationError struct {
	category string
}

func (e memoryExtractionValidationError) Error() string { return e.category }

type MemoryCandidateExtractor interface {
	Generate(context.Context, aimodelruntime.GenerateRequest) (any, error)
}
type MemoryExtractionService struct {
	db                  tenantdata.GuardedDatabase
	nativeBackend       aimemory.Backend
	nativeStore         aimemory.NativeCoordinationStore
	nativeAuth          aimemory.NamespaceAuthorizer
	nativeModelResolver func(context.Context, string) (einoadapter.RuntimeModel, error)
	writer              outbox.Writer
	invocations         MemoryCandidateExtractor
}

func NewMemoryExtractionService(db *gorm.DB, invocations MemoryCandidateExtractor) *MemoryExtractionService {
	return &MemoryExtractionService{db: tenantdata.GuardedDB(db), invocations: invocations}
}

func (s *MemoryExtractionService) SetNativeMemory(backend aimemory.Backend, store aimemory.NativeCoordinationStore, authorizer aimemory.NamespaceAuthorizer, resolver func(context.Context, string) (einoadapter.RuntimeModel, error)) {
	s.nativeBackend, s.nativeStore, s.nativeAuth, s.nativeModelResolver = backend, store, authorizer, resolver
}

type memoryExtractionOutput struct {
	Candidates []memoryCandidate `json:"candidates"`
}
type memoryCandidate struct {
	Kind               aimemory.ItemType      `json:"kind"`
	Summary            string                 `json:"summary"`
	Content            string                 `json:"content"`
	OccurredAt         *string                `json:"occurred_at"`
	OccurredEndAt      *string                `json:"occurred_end_at"`
	OccurredTimezone   string                 `json:"occurred_timezone"`
	DatePrecision      aimemory.DatePrecision `json:"date_precision"`
	ValidFrom          *string                `json:"valid_from"`
	ValidTo            *string                `json:"valid_to"`
	Confidence         float64                `json:"confidence"`
	Sensitivity        aimemory.Sensitivity   `json:"sensitivity"`
	Importance         int                    `json:"importance"`
	ExplicitUserIntent bool                   `json:"explicit_user_intent"`
	DelegatedSummary   bool                   `json:"delegated_summary"`
	SourceMessageIDs   []string               `json:"source_message_ids"`
	Reason             string                 `json:"reason"`
	AttributeKey       string                 `json:"attribute_key"`
	AttributeValue     string                 `json:"attribute_value"`
}

func (s *MemoryExtractionService) EvaluateRun(ctx context.Context, runID string) error {
	return s.evaluate(ctx, runID, false, false)
}

// Immediate evaluates an explicit save or correction. A positive receipt requires
// a committed active item (including a merged evidence row), never model text.
func (s *MemoryExtractionService) Immediate(ctx context.Context, runID string) (bool, error) {
	return s.immediate(ctx, runID, false)
}
func delegatedCitation(delegated bool) string {
	if delegated {
		return "user_delegated_summary"
	}
	return ""
}

// DirectItem is assistant-authored memory content submitted through
// builtin:memory.save. The structural gate is the current Run's committed user
// trigger; intent and content quality are governed by the assistant prompt and
// by derived-observation governance (observing, expiry, user-manageable).
type DirectItem struct {
	Type           aimemory.ItemType
	Summary        string
	Content        string
	AttributeKey   string
	AttributeValue string
}

func directReason(kind aimemory.ItemType) string {
	switch kind {
	case aimemory.TypePreference:
		return "preference"
	case aimemory.TypeEvent:
		return "event"
	case aimemory.TypeContext:
		return "context"
	default:
		return "stable_fact"
	}
}

// SaveDirect commits assistant-authored items as derived observations without
// a second extraction model hop. Receipt requires committed evidence for the
// Run, exactly like the immediate extraction path.
func (s *MemoryExtractionService) SaveDirect(ctx context.Context, runID string, items []DirectItem) (*aitool.Result, error) {
	if len(items) == 0 || len(items) > 8 {
		return nil, errs.New(errs.CodeValidation, "invalid save items")
	}
	db := s.db.WithContext(ctx)
	var run AgentRun
	if err := db.Where("id=?", runID).First(&run).Error; err != nil {
		return nil, err
	}
	if run.WorkflowRunID != nil {
		return nil, nil
	}
	ac := auth.MustFromContext(ctx)
	if ac.PrincipalID != run.UserID {
		return nil, aimemory.ErrUnauthorized
	}
	approved := run.Status == "waiting_confirmation" && ac.ToolInvocationID != ""
	if run.Status != "running" && !approved {
		return nil, errs.New(errs.CodeValidation, "run is not running")
	}
	var trigger ConversationMessage
	if err := db.Where("id=? AND conversation_id=? AND status='committed' AND role='user'", run.TriggerMessageID, run.ConversationID).First(&trigger).Error; err != nil {
		return nil, errs.New(errs.CodeValidation, "eligible trigger message missing")
	}
	if trigger.AuthorUserID != nil && *trigger.AuthorUserID != run.UserID {
		return nil, aimemory.ErrUnauthorized
	}
	tdb, err := s.db.Tenant(ctx)
	if err != nil {
		return nil, err
	}
	versions, err := tenantdata.TenantRaw[agentVersionProjection](tdb, `SELECT id,agent_id,memory_policy FROM ai_agent_versions WHERE tenant_id=? AND id=? LIMIT 1`, run.AgentVersionID)
	if err != nil || len(versions) != 1 {
		return nil, errs.New(errs.CodeValidation, "agent version missing")
	}
	version := versions[0]
	var policy aimemory.Policy
	if err := frozenPolicy(version.MemoryPolicy, &policy); err != nil || policy.Validate() != nil || !policy.Enabled {
		return nil, nil
	}
	source := trigger.CreatedAt
	if trigger.CommittedAt != nil {
		source = *trigger.CommittedAt
	}
	n, _, err := checkRun(ctx, db, run, version.AgentID, source)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	body, _ := json.Marshal(items)
	hash := sha256Hex(body)
	accepted := 0
	var conflicts []map[string]any
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockOwner(ctx, tx, run.UserID); err != nil {
			return err
		}
		var existing MemoryEvaluation
		if err := tx.Where("run_id=?", run.ID).Limit(1).Find(&existing).Error; err != nil {
			return err
		}
		evalID := existing.ID
		if evalID == "" {
			evalID = uuid.NewString()
			if err := tx.Create(&MemoryEvaluation{ID: evalID, UserID: run.UserID, ConversationID: run.ConversationID, RunID: run.ID, AgentVersionID: version.ID, SequenceFrom: trigger.Sequence, SequenceTo: trigger.Sequence, Status: "completed", ArgumentsHash: hash, Attempts: 1, CreatedAt: now, UpdatedAt: now, CompletedAt: &now}).Error; err != nil {
				return err
			}
		}
		for _, it := range items {
			c := memoryCandidate{Kind: it.Type, Summary: strings.TrimSpace(it.Summary), Content: strings.TrimSpace(it.Content), DatePrecision: aimemory.DateUnknown, Confidence: 0.75, Sensitivity: aimemory.SensitivityNormal, Importance: 60, SourceMessageIDs: []string{trigger.ID}, Reason: directReason(it.Type), AttributeKey: strings.TrimSpace(it.AttributeKey), AttributeValue: strings.TrimSpace(it.AttributeValue)}
			if err := validateCandidate(c, map[string]bool{trigger.ID: true}); err != nil {
				return err
			}
			if !grounded(c) {
				continue
			}
			item := MemoryItem{ID: uuid.NewString(), UserID: run.UserID, AgentID: memoryAgent(n, policy), ProjectID: n.ProjectID, MemoryClass: string(memoryClass(c)), Inferred: true, Type: c.Kind, Status: aimemory.StatusActive, Summary: c.Summary, Content: c.Content, Confidence: c.Confidence, Sensitivity: c.Sensitivity, Importance: c.Importance, Revision: 1, OccurredTimezone: run.Timezone, DatePrecision: c.DatePrecision, ObservedAt: now, RecordedAt: now, EvaluationID: &evalID, AgentVersionID: &version.ID, PolicyJSON: version.MemoryPolicy, PromptVersion: policy.PromptVersion, SchemaVersion: policy.SchemaVersion, ArgumentsHash: hash, AttributeKey: c.AttributeKey, AttributeValue: c.AttributeValue}
			// 派生观察无权取代同键既有事实；静默丢弃会让模型原地重试，
			// 这里把冲突事实回传给调用方改走 memory.update 纠正链。
			match, err := matchHistory(tx, item, false)
			if err != nil {
				return err
			}
			if len(match.previous) > 0 {
				for _, old := range match.previous {
					conflicts = append(conflicts, map[string]any{"id": old.ID, "revision": old.Revision, "attribute_key": old.AttributeKey})
				}
				continue
			}
			if err := s.form(ctx, tx, &item, run, version, "", sha256Hex([]byte(c.Summary+"\x00"+c.Content)), c.Reason, "assistant_direct_save"); err != nil {
				return err
			}
			accepted++
		}
		return tx.Model(&MemoryEvaluation{}).Where("id=?", evalID).Update("candidate_count", gorm.Expr("candidate_count + ?", accepted)).Error
	})
	if err != nil {
		return nil, err
	}
	rows, err := tenantdata.TenantRaw[struct{ ID string }](tdb, `SELECT i.id FROM ai_memory_items i JOIN ai_memory_evidence e ON e.tenant_id=i.tenant_id AND e.user_id=i.user_id AND e.item_id=i.id
 WHERE i.tenant_id=? AND i.user_id=? AND e.run_id=? AND e.revoked_at IS NULL AND i.status IN ('active','observing') LIMIT 1`, ac.PrincipalID, runID)
	if err != nil {
		return nil, err
	}
	data := map[string]any{"saved": len(rows) == 1}
	summary := "memory save checked"
	if len(conflicts) > 0 {
		data["conflicts"] = conflicts
		summary = "memory save checked: existing keyed facts must be corrected with builtin:memory.update"
	}
	return &aitool.Result{Status: "completed", Summary: summary, Data: data}, nil
}

func (s *MemoryExtractionService) immediate(ctx context.Context, runID string, fromTool bool) (bool, error) {
	if err := s.evaluate(ctx, runID, true, fromTool); err != nil {
		return false, err
	}
	ac := auth.MustFromContext(ctx)
	db, err := s.db.Tenant(ctx)
	if err != nil {
		return false, err
	}
	// A running Run has only immediate-mode evidence: background evaluation
	// requires a completed Run. A delegated summary commits an observing item,
	// so the receipt accepts both active and observing commits.
	rows, err := tenantdata.TenantRaw[struct{ ID string }](db, `SELECT i.id FROM ai_memory_items i JOIN ai_memory_evidence e ON e.tenant_id=i.tenant_id AND e.user_id=i.user_id AND e.item_id=i.id
 WHERE i.tenant_id=? AND i.user_id=? AND e.run_id=? AND e.revoked_at IS NULL AND i.status IN ('active','observing') LIMIT 1`, ac.PrincipalID, runID)
	return len(rows) == 1, err
}
func (s *MemoryExtractionService) evaluate(ctx context.Context, runID string, immediate, fromTool bool) error {
	started := time.Now()
	if strings.TrimSpace(runID) == "" {
		return jobPermanent(errs.New(errs.CodeValidation, "run id required"))
	}
	db := s.db.WithContext(ctx)
	var run AgentRun
	if err := db.Where("id=?", runID).First(&run).Error; err != nil {
		return err
	}
	if run.WorkflowRunID != nil {
		return nil
	}
	if ac, ok := auth.FromContext(ctx); !ok || ac == nil || ac.PrincipalID != run.UserID {
		return aimemory.ErrUnauthorized
	}
	// Only the executor reached through ToolService's confirmation claim may
	// continue an explicit request on a paused Run.
	approved := fromTool && run.Status == "waiting_confirmation" && auth.MustFromContext(ctx).ToolInvocationID != ""
	if (!immediate && run.Status != "completed") || (immediate && run.Status != "running" && !approved) {
		return jobPermanent(fmt.Errorf("run is not completed"))
	}
	var existing MemoryEvaluation
	lookup := db.Where("run_id=?", run.ID).Limit(1).Find(&existing)
	if lookup.Error != nil {
		return lookup.Error
	}
	if lookup.RowsAffected == 1 && existing.Status == "completed" {
		return nil
	}
	if existing.ID != "" && existing.Status == "running" && existing.UpdatedAt.After(time.Now().UTC().Add(-5*time.Minute)) {
		return aimemory.ErrLeaseUnavailable
	}
	tdb, err := s.db.Tenant(ctx)
	if err != nil {
		return err
	}
	versions, err := tenantdata.TenantRaw[agentVersionProjection](tdb, `SELECT id,agent_id,memory_policy FROM ai_agent_versions WHERE tenant_id=? AND id=? LIMIT 1`, run.AgentVersionID)
	if err != nil || len(versions) != 1 {
		if err != nil {
			return err
		}
		return gorm.ErrRecordNotFound
	}
	version := versions[0]
	var policy aimemory.Policy
	if string(version.MemoryPolicy) == "{}" || len(version.MemoryPolicy) == 0 {
		return s.recordSkipped(ctx, run, "policy_disabled")
	}
	if err := frozenPolicy(version.MemoryPolicy, &policy); err != nil || policy.Validate() != nil {
		return jobPermanent(fmt.Errorf("invalid frozen memory policy"))
	}
	if !policy.Enabled {
		return s.recordSkipped(ctx, run, "policy_disabled")
	}
	var trigger ConversationMessage
	if err := db.Where("id=? AND conversation_id=? AND status='committed' AND role='user'", run.TriggerMessageID, run.ConversationID).First(&trigger).Error; err != nil {
		return jobPermanent(fmt.Errorf("eligible trigger message missing"))
	}
	userText, ok := eligibleText(trigger, aimodelruntime.PartInputText)
	if !ok || trigger.AuthorUserID != nil && *trigger.AuthorUserID != run.UserID {
		return s.recordSkipped(ctx, run, "ineligible_delta")
	}
	source := trigger.CreatedAt
	if trigger.CommittedAt != nil {
		source = *trigger.CommittedAt
	}
	n, ctrl, err := checkRun(ctx, db, run, version.AgentID, source)
	if errors.Is(err, aimemory.ErrUnauthorized) || err == nil && ctrl.WriteCutoff != nil && !source.After(*ctrl.WriteCutoff) {
		return s.recordSkipped(ctx, run, "control_denied")
	}
	if err != nil {
		return err
	}
	if !immediate && (!ctrl.AutoLearning || policy.DisableAutoLearning) {
		return s.recordSkipped(ctx, run, "learning_disabled")
	}
	// A committed deletion cannot be relearned from its own trigger.
	var receipt MemoryForgetReceipt
	result := db.Where("user_id=? AND run_id=?", run.UserID, run.ID).Limit(1).Find(&receipt)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected > 0 {
		return s.recordSkipped(ctx, run, "forget_receipt")
	}
	if s.nativeAuth != nil {
		if err := s.nativeAuth.Authorize(ctx, n); err != nil {
			return err
		}
	}
	allowed := map[string]bool{trigger.ID: true}
	sequenceTo := trigger.Sequence
	if !immediate {
		var reply ConversationMessage
		q := db.Where("conversation_id=? AND run_id=? AND status='committed' AND role='assistant' AND sequence>?", run.ConversationID, run.ID, trigger.Sequence)
		if run.TerminalMessageID != nil {
			q = q.Where("id=?", *run.TerminalMessageID)
		}
		res := q.Order("sequence DESC").Limit(1).Find(&reply)
		if res.Error != nil {
			return res.Error
		}
		if _, ok := eligibleText(reply, aimodelruntime.PartOutputText); !ok || res.RowsAffected != 1 {
			return s.recordSkipped(ctx, run, "ineligible_delta")
		}
		sequenceTo = reply.Sequence
	}
	// Assistant output, tools, attachments and external text cannot supply
	// user evidence. Only the final canonical reply closes the delta.
	hints, err := activeAttributes(db, n, policy)
	if err != nil {
		return err
	}
	arguments := map[string]any{"explicit_only": immediate, "active_attributes": hints, "run_id": run.ID, "conversation_id": run.ConversationID, "observed_at": source, "user_message": map[string]any{"id": trigger.ID, "sequence": trigger.Sequence, "text": userText}, "allowed_source_message_ids": mapKeys(allowed), "max_candidates": policy.MaxCandidatesPerTurn, "policy_version": policy.PolicyVersion, "prompt_version": policy.PromptVersion, "schema_version": policy.SchemaVersion}
	body, _ := json.Marshal(arguments)
	hash := sha256Hex(body)
	evaluation := existing
	if evaluation.ID == "" {
		evaluation = MemoryEvaluation{ID: uuid.NewString(), UserID: run.UserID, ConversationID: run.ConversationID, RunID: run.ID, AgentVersionID: run.AgentVersionID, SequenceFrom: trigger.Sequence, SequenceTo: sequenceTo, Status: "running", ArgumentsHash: hash, Attempts: 1}
		res := db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "tenant_id"}, {Name: "run_id"}}, DoNothing: true}).Create(&evaluation)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return aimemory.ErrLeaseUnavailable
		}
	} else {
		res := db.Model(&MemoryEvaluation{}).Where("id=? AND attempts=? AND (status='failed' OR (status='running' AND updated_at < ?))", evaluation.ID, evaluation.Attempts, time.Now().UTC().Add(-5*time.Minute)).Updates(map[string]any{"status": "running", "attempts": gorm.Expr("attempts+1"), "error_category": "", "sequence_to": sequenceTo, "arguments_hash": hash})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return aimemory.ErrLeaseUnavailable
		}
		evaluation.Attempts++
	}
	max := int64(policy.MaxRecallTokens)
	temp := float64(0)
	var value any
	if s.nativeBackend != nil && !immediate {
		value, err = s.nativeProposal(ctx, run, n, evaluation, policy, body)
	} else {
		value, err = s.invocations.Generate(ctx, aimodelruntime.GenerateRequest{
			ModelAlias:       policy.ExtractionModelAlias,
			Instructions:     prompt.MustGet("ai/memory-extraction"),
			Messages:         []aimodelruntime.Message{{Role: aimodelruntime.RoleUser, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: string(body)}}}},
			StructuredOutput: &aimodelruntime.StructuredOutput{Name: "extract_memory_candidates", Description: "Extract memory candidates from the conversation", Schema: memoryCandidateSchema(), Strict: true},
			MaxOutputTokens:  &max,
			Temperature:      &temp,
			TimeoutMS:        60000,
			Metadata:         map[string]string{"purpose": "memory_candidate_extraction", "run_id": run.ID, "policy_version": policy.PolicyVersion, "prompt_version": policy.PromptVersion, "schema_version": policy.SchemaVersion},
		})
	}
	if err != nil {
		_ = s.markFailed(ctx, evaluation, "model_error")
		return err
	}
	response, ok := asGenerateResponse(value)
	if !ok || aimodelruntime.ValidateStructuredResponse(&response, &aimodelruntime.StructuredOutput{Schema: memoryCandidateSchema()}) != nil {
		_ = s.markFailed(ctx, evaluation, "invalid_response")
		return jobPermanent(fmt.Errorf("invalid extraction response"))
	}
	text := ""
	for _, item := range response.Output {
		if item.Type == aimodelruntime.PartOutputText {
			text += item.Text
		}
	}
	var output memoryExtractionOutput
	if err = strictJSON([]byte(text), &output); err != nil || len(output.Candidates) > policy.MaxCandidatesPerTurn {
		logging.Warn(ctx, "memory extraction schema mismatch", "run_id", run.ID, "text_len", len(text), "candidate_count", len(output.Candidates), "max_allowed", policy.MaxCandidatesPerTurn)
		_ = s.markFailed(ctx, evaluation, "invalid_schema")
		return jobPermanent(fmt.Errorf("invalid candidate schema"))
	}
	if immediate {
		explicit := output.Candidates[:0]
		for _, c := range output.Candidates {
			if c.ExplicitUserIntent || c.DelegatedSummary {
				explicit = append(explicit, c)
			}
		}
		output.Candidates = explicit
	}
	if err = s.persistCandidates(ctx, run, version, policy, evaluation, response.InvocationID, hash, allowed, output.Candidates, n, ctrl, source); err != nil {
		category := "persistence_error"
		var validationErr memoryExtractionValidationError
		if errors.As(err, &validationErr) {
			category = validationErr.category
		}
		_ = s.markFailed(ctx, evaluation, category)
		return err
	}
	types, sensitivities := map[string]int{}, map[string]int{}
	for _, candidate := range output.Candidates {
		types[string(candidate.Kind)]++
		sensitivities[string(candidate.Sensitivity)]++
	}
	logging.Info(ctx, "memory evaluation completed", "run_id", run.ID, "candidate_count", len(output.Candidates), "empty", len(output.Candidates) == 0, "type_counts", types, "sensitivity_counts", sensitivities, "duration_ms", time.Since(started).Milliseconds(), "input_tokens", response.Usage.InputTokens, "output_tokens", response.Usage.OutputTokens)
	return nil
}

type MemoryExtractionBacklog struct {
	Pending int64 `json:"pending"`
	Failed  int64 `json:"failed"`
}

func (s *MemoryExtractionService) Backlog(ctx context.Context) (MemoryExtractionBacklog, error) {
	var out MemoryExtractionBacklog
	db := s.db.WithContext(ctx)
	if err := db.Model(&MemoryEvaluation{}).Where("status='running'").Count(&out.Pending).Error; err != nil {
		return out, err
	}
	if err := db.Model(&MemoryEvaluation{}).Where("status='failed'").Count(&out.Failed).Error; err != nil {
		return out, err
	}
	return out, nil
}

// eligibleText reads the canonical body of a message. Reasoning parts are
// model scratch space, not dialogue: they neither disqualify a turn nor
// supply evidence.
func eligibleText(message ConversationMessage, expected aimodelruntime.PartType) (string, bool) {
	var parts []aimodelruntime.ContentPart
	if json.Unmarshal(message.Content, &parts) != nil || len(parts) == 0 {
		return "", false
	}
	texts := []string{}
	for _, p := range parts {
		if p.Type == aimodelruntime.PartReasoningText {
			continue
		}
		if p.Type != expected || p.DerivedSource != nil {
			return "", false
		}
		if strings.TrimSpace(p.Text) != "" {
			texts = append(texts, p.Text)
		}
	}
	return strings.Join(texts, "\n"), len(texts) > 0
}
func strictJSON(body []byte, out any) error {
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		return err
	}
	var trailing any
	if err := d.Decode(&trailing); err != io.EOF {
		return fmt.Errorf("trailing json")
	}
	return nil
}

// Frozen policy snapshots are immutable history. Fields removed by later
// versions must not silently discard the traces and facts they govern, so
// snapshot reads tolerate unknown fields; live policy input stays strict.
func frozenPolicy(body []byte, out *aimemory.Policy) error {
	type snapshot aimemory.Policy
	var p snapshot
	if err := json.Unmarshal(body, &p); err != nil {
		return err
	}
	*out = aimemory.Policy(p)
	return nil
}
func sha256Hex(v []byte) string { sum := sha256.Sum256(v); return hex.EncodeToString(sum[:]) }
func mapKeys(v map[string]bool) []string {
	out := make([]string, 0, len(v))
	for k := range v {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
func (s *MemoryExtractionService) recordSkipped(ctx context.Context, run AgentRun, reason string) error {
	now := time.Now().UTC()
	row := MemoryEvaluation{ID: uuid.NewString(), UserID: run.UserID, ConversationID: run.ConversationID, RunID: run.ID, AgentVersionID: run.AgentVersionID, Status: "completed", ErrorCategory: reason, Attempts: 1, CompletedAt: &now}
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "tenant_id"}, {Name: "run_id"}}, DoUpdates: clause.Assignments(map[string]any{"status": "completed", "completed_at": now, "error_category": reason}), Where: clause.Where{Exprs: []clause.Expression{clause.Expr{SQL: "ai_memory_evaluations.status <> 'completed'"}}}}).Create(&row).Error
}
func (s *MemoryExtractionService) markFailed(ctx context.Context, e MemoryEvaluation, category string) error {
	return s.db.WithContext(ctx).Model(&MemoryEvaluation{}).Where("id=? AND status='running' AND attempts=?", e.ID, e.Attempts).Updates(map[string]any{"status": "failed", "error_category": category}).Error
}

func (s *MemoryExtractionService) persistCandidates(ctx context.Context, run AgentRun, version agentVersionProjection, policy aimemory.Policy, evaluation MemoryEvaluation, invocationID, argsHash string, allowed map[string]bool, candidates []memoryCandidate, n aimemory.Namespace, ctrl aimemory.Control, source time.Time) error {
	now := time.Now().UTC()
	policyJSON, _ := json.Marshal(policy)
	db := s.db.WithContext(ctx)
	return db.Transaction(func(tx *gorm.DB) error {
		if err := lockOwner(ctx, tx, run.UserID); err != nil {
			return err
		}
		fresh, latest, err := checkRun(ctx, tx, run, version.AgentID, source)
		if err != nil {
			return err
		}
		if latest.WriteCutoff != nil && !source.After(*latest.WriteCutoff) {
			candidates = nil
		} else if latest.Epoch != ctrl.Epoch || fresh.Key() != n.Key() {
			return aimemory.ErrUnauthorized
		}
		var state AgentRun
		if err := tx.Where("id=? AND status=?", run.ID, run.Status).First(&state).Error; err != nil {
			return err
		}
		claimed := tx.Model(&MemoryEvaluation{}).Where("id=? AND status='running' AND attempts=?", evaluation.ID, evaluation.Attempts).Update("status", "completed")
		if claimed.Error != nil {
			return claimed.Error
		}
		if claimed.RowsAffected != 1 {
			return aimemory.ErrLeaseUnavailable
		}
		accepted := 0
		for i := range candidates {
			c := candidates[i]
			if err := validateCandidate(c, allowed); err != nil {
				return jobPermanent(err)
			}
			// A delegated summary is model-authored text the user asked to
			// keep: it never becomes a strong user statement, only a derived
			// observation with an expiry the user can review or delete.
			if c.DelegatedSummary {
				c.ExplicitUserIntent = false
			}
			occurred, err := parseOptionalTime(c.OccurredAt)
			if err != nil {
				return err
			}
			end, err := parseOptionalTime(c.OccurredEndAt)
			if err != nil {
				return err
			}
			validFrom, err := parseOptionalTime(c.ValidFrom)
			if err != nil {
				return err
			}
			validTo, err := parseOptionalTime(c.ValidTo)
			if err != nil {
				return err
			}
			if end != nil && occurred == nil || c.DatePrecision == aimemory.DateRange && (occurred == nil || end == nil) || occurred == nil && c.DatePrecision != aimemory.DateUnknown {
				return jobPermanent(fmt.Errorf("invalid occurred precision"))
			}
			if occurred != nil && end != nil && end.Before(*occurred) {
				return jobPermanent(fmt.Errorf("invalid occurred range"))
			}
			localDate, occurredTimezone, err := candidateLocalDate(occurred, c.OccurredTimezone, run.Timezone)
			if err != nil {
				return jobPermanent(err)
			}
			if validFrom != nil && validTo != nil && !validTo.After(*validFrom) {
				return jobPermanent(fmt.Errorf("invalid validity range"))
			}
			id := uuid.NewString()
			agentID := memoryAgent(n, policy)
			evalID := evaluation.ID
			verID := version.ID
			contentHash := sha256Hex([]byte(c.Summary + "\x00" + c.Content))
			item := MemoryItem{ID: id, UserID: run.UserID, AgentID: agentID, ProjectID: n.ProjectID, MemoryClass: string(memoryClass(c)), Inferred: !c.ExplicitUserIntent, Type: c.Kind, Status: aimemory.StatusActive, Summary: c.Summary, Content: c.Content, Confidence: c.Confidence, Sensitivity: c.Sensitivity, Importance: c.Importance, Revision: 1, OccurredAt: occurred, OccurredEndAt: end, OccurredTimezone: occurredTimezone, LocalDate: localDate, DatePrecision: c.DatePrecision, ObservedAt: source, RecordedAt: now, ValidFrom: validFrom, ValidTo: validTo, EvaluationID: &evalID, AgentVersionID: &verID, PolicyJSON: policyJSON, PromptVersion: policy.PromptVersion, SchemaVersion: policy.SchemaVersion, ArgumentsHash: argsHash, ExplicitUserIntent: c.ExplicitUserIntent, AttributeKey: strings.TrimSpace(c.AttributeKey), AttributeValue: strings.TrimSpace(c.AttributeValue)}
			if !grounded(c) || c.Sensitivity != aimemory.SensitivityNormal || c.Confidence < 0.65 || !memoryClass(c).Durable() {
				continue
			}
			accepted++
			if err = s.form(ctx, tx, &item, run, version, invocationID, contentHash, c.Reason, delegatedCitation(c.DelegatedSummary)); err != nil {
				return err
			}
		}
		updates := map[string]any{"status": "completed", "candidate_count": accepted, "completed_at": now}
		if invocationID != "" {
			updates["invocation_id"] = invocationID
		}
		return tx.Model(&MemoryEvaluation{}).Where("id=?", evaluation.ID).Updates(updates).Error
	})
}
func validateCandidate(c memoryCandidate, allowed map[string]bool) error {
	if !aimemory.ValidItemType(c.Kind) || !aimemory.ValidDatePrecision(c.DatePrecision) || strings.TrimSpace(c.Summary) == "" || strings.TrimSpace(c.Content) == "" || c.Confidence < 0 || c.Confidence > 1 || c.Importance < 0 || c.Importance > 100 || len(c.SourceMessageIDs) != 1 || len([]rune(c.Summary)) > 512 || len(c.Content) > 4096 || len(c.AttributeKey) > 64 || len([]rune(c.AttributeValue)) > 512 {
		return fmt.Errorf("invalid candidate")
	}
	if c.Sensitivity != aimemory.SensitivityNormal && c.Sensitivity != aimemory.SensitivitySensitive && c.Sensitivity != aimemory.SensitivityRestricted {
		return fmt.Errorf("invalid sensitivity")
	}
	if c.Reason != "preference" && c.Reason != "stable_fact" && c.Reason != "context" && c.Reason != "event" && c.Reason != "procedure" {
		return fmt.Errorf("invalid reason")
	}
	for _, id := range c.SourceMessageIDs {
		if !allowed[id] {
			return fmt.Errorf("source message out of bounds")
		}
	}
	return nil
}
func parseOptionalTime(v *string) (*time.Time, error) {
	if v == nil {
		return nil, nil
	}
	// 模型常抖出空格分隔/无时区/斜杠等常见写法，先归一化再判废，
	// 避免一次格式抖动 permanently 杀掉整轮自动学习。
	for _, layout := range []string{time.RFC3339, "2006-01-02", "2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02 15:04", "2006/01/02", "2006/01/02 15:04:05"} {
		if t, err := time.Parse(layout, *v); err == nil {
			return &t, nil
		}
	}
	return nil, fmt.Errorf("invalid memory time")
}
func candidateLocalDate(occurred *time.Time, candidateTimezone, runtimeTimezone string) (*time.Time, string, error) {
	if occurred == nil {
		return nil, "", nil
	}
	timezone := strings.TrimSpace(candidateTimezone)
	category := memoryExtractionInvalidCandidateTimezone
	diagnosticCategory := diagnostic.UpstreamInvalidResponse
	if timezone == "" {
		timezone = strings.TrimSpace(runtimeTimezone)
		category = memoryExtractionInvalidRuntimeTimezone
		diagnosticCategory = diagnostic.Validation
	}
	location, err := time.LoadLocation(timezone)
	if err != nil {
		validationErr := memoryExtractionValidationError{category: category}
		return nil, "", diagnostic.New(diagnosticCategory, "ai.memory_extraction.candidate_validation", "memory extraction timezone validation failed", validationErr, nil)
	}
	local := occurred.In(location)
	date := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
	return &date, timezone, nil
}
func memoryCandidateSchema() json.RawMessage {
	return json.RawMessage(`{"type":"object","additionalProperties":false,"required":["candidates"],"properties":{"candidates":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["kind","summary","content","occurred_at","occurred_end_at","occurred_timezone","date_precision","valid_from","valid_to","confidence","sensitivity","importance","explicit_user_intent","delegated_summary","source_message_ids","reason","attribute_key","attribute_value"],"properties":{"kind":{"type":"string","enum":["preference","fact","context","event"]},"summary":{"type":"string"},"content":{"type":"string"},"occurred_at":{"type":["string","null"]},"occurred_end_at":{"type":["string","null"]},"occurred_timezone":{"type":"string","description":"IANA timezone name such as Asia/Shanghai for occurred_at; use an empty string when the timezone cannot be determined. Do not emit abbreviations, UTC offsets, or localized names."},"date_precision":{"type":"string","enum":["exact_time","exact_day","range","approximate","unknown"]},"valid_from":{"type":["string","null"]},"valid_to":{"type":["string","null"]},"confidence":{"type":"number","minimum":0,"maximum":1},"sensitivity":{"type":"string","enum":["normal","sensitive","restricted"]},"importance":{"type":"integer","minimum":0,"maximum":100},"explicit_user_intent":{"type":"boolean"},"delegated_summary":{"type":"boolean","description":"True only when the user explicitly delegates saving the assistant's own summary or lesson; the content is then model-authored and stored as a derived, expiring observation."},"source_message_ids":{"type":"array","items":{"type":"string"}},"reason":{"type":"string","enum":["preference","stable_fact","context","event","procedure"]},"attribute_key":{"type":"string"},"attribute_value":{"type":"string"}}}}}}`)
}

func (s *MemoryExtractionService) FlushBeforeCompaction(ctx context.Context, conversationID string, from, to uint64) error {
	var runs []AgentRun
	err := s.db.WithContext(ctx).Where("conversation_id=? AND status='completed'", conversationID).Find(&runs).Error
	if err != nil {
		return err
	}
	for _, run := range runs {
		var trigger ConversationMessage
		res := s.db.WithContext(ctx).Where("id=? AND conversation_id=? AND sequence BETWEEN ? AND ?", run.TriggerMessageID, conversationID, from, to).Limit(1).Find(&trigger)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 1 {
			if err = s.EvaluateRun(ctx, run.ID); err != nil && !errors.Is(err, aimemory.ErrLeaseUnavailable) {
				return err
			}
		}
	}
	return nil
}

var _ aiconversation.DurableMemoryFlushHook = (*MemoryExtractionService)(nil)
