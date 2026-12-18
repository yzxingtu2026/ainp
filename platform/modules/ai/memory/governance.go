package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"gorm.io/gorm"
)

const MemoryItemChangedEvent = "ai.memory.item.changed"
const MemoryProjectionJobType = "ai.memory.rebuild_projections"

type MemoryGovernanceService struct {
	db     tenantdata.GuardedDatabase
	writer outbox.Writer
}

func NewMemoryGovernanceService(db *gorm.DB, writer outbox.Writer) *MemoryGovernanceService {
	return &MemoryGovernanceService{db: tenantdata.GuardedDB(db), writer: writer}
}

type MemoryDecisionRequest struct {
	ItemID         string
	Revision       uint64
	Action         string
	IdempotencyKey string
}

func (s *MemoryGovernanceService) Decide(ctx context.Context, r MemoryDecisionRequest) error {
	if r.ItemID == "" || r.Revision == 0 || r.IdempotencyKey == "" {
		return errs.New(errs.CodeValidation, "invalid memory decision")
	}
	if r.Action != "revoke" {
		return errs.New(errs.CodeValidation, "invalid memory action")
	}
	db := s.db.WithContext(ctx)
	return db.Transaction(func(tx *gorm.DB) error {
		ac, err := memoryActor(ctx)
		if err != nil {
			return err
		}
		if err = lockOwner(ctx, tx, ac.PrincipalID); err != nil {
			return err
		}
		var prior MemoryGovernanceDecision
		if result := tx.Where("idempotency_key=?", r.IdempotencyKey).Limit(1).Find(&prior); result.Error != nil {
			return result.Error
		} else if result.RowsAffected == 1 {
			return nil
		}
		var item MemoryItem
		if err := tx.Where("id=? AND user_id=?", r.ItemID, ac.PrincipalID).First(&item).Error; err != nil {
			return err
		}
		now := time.Now().UTC()
		to := aimemory.StatusRevoked
		action := r.Action
		updates := map[string]any{"status": to, "forgotten_at": now, "revision": gorm.Expr("revision+1")}
		if err := tx.Model(&MemoryEvidence{}).Where("user_id=? AND item_id=?", item.UserID, item.ID).Update("revoked_at", now).Error; err != nil {
			return err
		}
		res := tx.Model(&MemoryItem{}).Where("id=? AND revision=? AND status IN ?", item.ID, r.Revision, []aimemory.ItemStatus{aimemory.StatusActive, aimemory.StatusObserving}).Updates(updates)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return errs.New(errs.CodeConflict, "memory revision conflict")
		}
		policyVersion := ""
		var policy aimemory.Policy
		if strictJSON(item.PolicyJSON, &policy) == nil {
			policyVersion = policy.PolicyVersion
		}
		decision := MemoryGovernanceDecision{ID: uuid.NewString(), UserID: item.UserID, ItemID: item.ID, ItemRevision: r.Revision, Action: action, Reason: "user_decision", PolicyVersion: policyVersion, IdempotencyKey: r.IdempotencyKey, CreatedAt: now}
		if err := tx.Create(&decision).Error; err != nil {
			return err
		}
		if s.writer != nil {
			_, err := s.writer.Append(ctx, tx, outbox.AppendInput{EventType: MemoryItemChangedEvent, AggregateType: "ai_memory_item", AggregateID: item.ID, AggregateVersion: int64(r.Revision + 1), Payload: map[string]any{"item_id": item.ID, "user_id": item.UserID, "status": to, "revision": r.Revision + 1, "action": action}})
			return err
		}
		return nil
	})
}

type memorySourceRef struct {
	ID       string `json:"id" title:"标识"`
	Revision uint64 `json:"revision" title:"修订号"`
}
type MemoryProjectionService struct {
	db         tenantdata.GuardedDatabase
	embeddings aimodelruntime.EmbeddingRuntime
	completed  func(context.Context, string, uint64) error
}

func NewMemoryProjectionService(db *gorm.DB, embeddings ...aimodelruntime.EmbeddingRuntime) *MemoryProjectionService {
	var runtime aimodelruntime.EmbeddingRuntime
	if len(embeddings) > 0 {
		runtime = embeddings[0]
	}
	return &MemoryProjectionService{db: tenantdata.GuardedDB(db), embeddings: runtime}
}
func (s *MemoryProjectionService) SetCompletedHook(hook func(context.Context, string, uint64) error) {
	s.completed = hook
}
func (s *MemoryProjectionService) Rebuild(ctx context.Context, userID string) error {
	now := time.Now().UTC()
	db := s.db.WithContext(ctx)
	ctrl, err := control(ctx, db, userID)
	if err != nil || !ctrl.Enabled {
		return err
	}
	var items []MemoryItem
	if err := currentItems(db, userID).Order("recorded_at,id").Find(&items).Error; err != nil {
		return err
	}
	vectorRows := map[string]MemoryProjection{}
	if s.embeddings != nil && len(items) > 0 {
		inputs := make([]aimodelruntime.EmbeddingItem, len(items))
		for i, item := range items {
			inputs[i] = aimodelruntime.EmbeddingItem{ID: item.ID, Text: item.Summary + "\n" + item.Content}
		}
		if response, embedErr := s.embeddings.Embed(ctx, aimodelruntime.EmbeddingRequest{ModelAlias: "default", Inputs: inputs, Purpose: aimodelruntime.EmbeddingPurposeMemory, Preprocessing: aimodelruntime.EmbeddingPreprocessingCosineNorm}); embedErr == nil && response != nil && response.Dimensions > 0 && response.Model.DeploymentID != "" {
			for _, vector := range response.Vectors {
				body, _ := json.Marshal(vector.Vector)
				vectorRows[vector.ID] = MemoryProjection{ID: uuid.NewString(), UserID: userID, ItemID: vector.ID, Kind: aimemory.ProjectionVector, Status: aimemory.ProjectionReady, ModelAlias: "default", DeploymentID: response.Model.DeploymentID, Dimensions: response.Dimensions, VectorJSON: body, CreatedAt: now, UpdatedAt: now}
			}
		}
	}
	var profileRevision uint64
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := recheckItems(ctx, tx, userID, ctrl.Epoch, items); err != nil {
			return err
		}
		var total int64
		if err := currentItems(tx, userID).Model(&MemoryItem{}).Count(&total).Error; err != nil {
			return err
		}
		if total != int64(len(items)) {
			return aimemory.ErrRevisionConflict
		}
		if err := tx.Where("user_id=? AND kind IN ?", userID, []aimemory.ProjectionKind{aimemory.ProjectionExact, aimemory.ProjectionFTS, aimemory.ProjectionVector}).Delete(&MemoryProjection{}).Error; err != nil {
			return err
		}
		for _, item := range items {
			text := item.Summary + "\n" + item.Content
			hash := sha256Hex([]byte(text))
			for _, kind := range []aimemory.ProjectionKind{aimemory.ProjectionExact, aimemory.ProjectionFTS} {
				row := MemoryProjection{ID: uuid.NewString(), UserID: userID, ItemID: item.ID, Kind: kind, Status: aimemory.ProjectionReady, ItemRevision: item.Revision, ContentHash: hash, SearchText: text, CreatedAt: now, UpdatedAt: now}
				if err := tx.Create(&row).Error; err != nil {
					return err
				}
			}
			if row, ok := vectorRows[item.ID]; ok {
				row.ItemRevision = item.Revision
				row.ContentHash = hash
				if err := tx.Create(&row).Error; err != nil {
					return err
				}
			}
		}
		if err := tx.Where("user_id=?", userID).Delete(&MemoryDaySummary{}).Error; err != nil {
			return err
		}
		if err := tx.Where("user_id=?", userID).Delete(&MemoryCurrentProfile{}).Error; err != nil {
			return err
		}
		groups := map[string][]MemoryItem{}
		for _, item := range items {
			key := dayGroupKey(item)
			groups[key] = append(groups[key], item)
		}
		keys := make([]string, 0, len(groups))
		for key := range groups {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			group := groups[key]
			date, dateGroup := projectionDate(group[0])
			refs, revision, policy := sourceRefs(group)
			encoded, _ := json.Marshal(refs)
			row := MemoryDaySummary{ID: uuid.NewString(), UserID: userID, LocalDate: date, Timezone: group[0].OccurredTimezone, SourceRevision: revision, Status: aimemory.ProjectionReady, Summary: fmt.Sprintf("%d active memory items", len(group)), ContentHash: sha256Hex(encoded), DateGroup: dateGroup, PolicyVersion: policy, SourceItemsJSON: encoded, CreatedAt: now, UpdatedAt: now}
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
		}
		profile := map[string]any{"preferred_address": "", "preferences": map[string]string{}, "facts": map[string]string{}}
		preferences := profile["preferences"].(map[string]string)
		facts := profile["facts"].(map[string]string)
		for _, item := range items {
			if item.AttributeKey == "preferred_address" {
				profile["preferred_address"] = item.AttributeValue
			}
			if item.AttributeKey != "" {
				if item.Type == aimemory.TypePreference {
					preferences[item.AttributeKey] = item.AttributeValue
				} else if item.Type == aimemory.TypeFact {
					facts[item.AttributeKey] = item.AttributeValue
				}
			}
		}
		payload, _ := json.Marshal(profile)
		refs, revision, policy := sourceRefs(items)
		// The same number of source rows can represent a different profile
		// after a correction. Pin caches to this build, not the sum of revisions.
		revision = uint64(now.UnixMicro())
		profileRevision = revision
		encoded, _ := json.Marshal(refs)
		row := MemoryCurrentProfile{ID: uuid.NewString(), UserID: userID, SourceRevision: revision, Status: aimemory.ProjectionReady, ProfileJSON: payload, ContentHash: sha256Hex(payload), PolicyVersion: policy, SourceItemsJSON: encoded, CreatedAt: now, UpdatedAt: now}
		return tx.Create(&row).Error
	})
	if err != nil {
		return err
	}
	if s.completed != nil {
		return s.completed(ctx, userID, profileRevision)
	}
	return nil
}
func dayGroupKey(item MemoryItem) string {
	date, group := projectionDate(item)
	return date.Format("2006-01-02") + "|" + item.OccurredTimezone + "|" + group
}
func projectionDate(item MemoryItem) (time.Time, string) {
	if item.DatePrecision == aimemory.DateUnknown || item.LocalDate == nil {
		return time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC), "unknown"
	}
	if item.DatePrecision == aimemory.DateRange {
		return *item.LocalDate, "range"
	}
	return *item.LocalDate, "exact"
}
func sourceRefs(items []MemoryItem) ([]memorySourceRef, uint64, string) {
	refs := make([]memorySourceRef, 0, len(items))
	var revision uint64
	policy := ""
	for _, item := range items {
		refs = append(refs, memorySourceRef{item.ID, item.Revision})
		revision += item.Revision
		var p aimemory.Policy
		if strictJSON(item.PolicyJSON, &p) == nil && p.PolicyVersion > policy {
			policy = p.PolicyVersion
		}
	}
	return refs, revision, policy
}
