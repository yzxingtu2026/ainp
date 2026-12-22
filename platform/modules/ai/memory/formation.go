package memory

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"gorm.io/gorm"
)

var attributeName = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,63}$`)

func memoryClass(c memoryCandidate) aimemory.Class {
	switch {
	case c.Kind == aimemory.TypeContext && c.Reason == "context":
		return aimemory.ClassSession
	case c.Kind == aimemory.TypeEvent:
		return aimemory.ClassEpisodic
	case c.Kind == aimemory.TypeContext:
		return aimemory.ClassWorking
	case c.Reason == "procedure":
		return aimemory.ClassProcedural
	default:
		return aimemory.ClassSemantic
	}
}

// grounded keeps only structural attribute governance. Content may be the
// model's faithful induction, not a verbatim user fragment; source message
// references are validated separately, and sensitive material is governed by
// the extraction prompt rather than mechanical detection.
func grounded(c memoryCandidate) bool {
	if c.AttributeKey == "" {
		return c.AttributeValue == "" && c.Kind != aimemory.TypePreference
	}
	return attributeName.MatchString(c.AttributeKey) && strings.TrimSpace(c.AttributeValue) != ""
}

func (s *MemoryExtractionService) changed(ctx context.Context, tx *gorm.DB, item MemoryItem, action string) error {
	if s.writer == nil {
		return nil
	}
	_, err := s.writer.Append(ctx, tx, outbox.AppendInput{EventType: MemoryItemChangedEvent, AggregateType: "ai_memory_item", AggregateID: item.ID, AggregateVersion: int64(item.Revision), Payload: map[string]any{"item_id": item.ID, "user_id": item.UserID, "status": item.Status, "revision": item.Revision, "action": action}})
	return err
}

// form runs under the owner lock and the evaluation attempt fence. Evidence
// is appended to the surviving item, never copied into a second active fact.
func (s *MemoryExtractionService) form(ctx context.Context, tx *gorm.DB, item *MemoryItem, run AgentRun, version agentVersionProjection, invocationID, hash, reason, assistantCitation string) error {
	now := item.RecordedAt
	if item.ValidTo != nil && !item.ValidTo.After(now) {
		return nil
	}
	strong := item.ExplicitUserIntent && item.Confidence >= 0.85
	match, err := matchHistory(tx, *item, strong)
	if err != nil || match.blocked {
		return err
	}
	duplicate, previous := match.duplicate, match.previous
	for _, old := range previous {
		if !strong || !item.ObservedAt.After(old.ObservedAt) || old.ValidFrom != nil && !old.ValidFrom.Before(now) {
			return nil
		}
	}
	if duplicate != nil && len(previous) > 0 && duplicate.Status == aimemory.StatusObserving {
		// A past observation must not bypass a newer explicit correction.
		if err := tx.Model(duplicate).Updates(map[string]any{"status": aimemory.StatusExpired, "revision": gorm.Expr("revision+1")}).Error; err != nil {
			return err
		}
		duplicate = nil
	}
	if duplicate != nil {
		var prior []MemoryEvidence
		if err := tx.Where("item_id=? AND user_id=? AND revoked_at IS NULL", duplicate.ID, item.UserID).Find(&prior).Error; err != nil {
			return err
		}
		independent := false
		for _, e := range prior {
			if e.MessageID != nil && *e.MessageID == run.TriggerMessageID {
				return nil
			}
			if e.ConversationID != nil && *e.ConversationID != run.ConversationID {
				independent = true
			}
		}
		promote := duplicate.Status == aimemory.StatusObserving && (strong || independent && item.Confidence >= 0.8 && duplicate.Confidence >= 0.8)
		reinforce := duplicate.Status == aimemory.StatusActive && duplicate.Inferred && (strong || independent && item.Confidence >= 0.8)
		if promote || reinforce {
			duplicate.Status = aimemory.StatusActive
			duplicate.Inferred = !strong
			duplicate.ExplicitUserIntent = strong
			duplicate.Revision++
			duplicate.ExpiresAt = nil
			if !strong {
				expiry := now.Add(90 * 24 * time.Hour)
				duplicate.ExpiresAt = &expiry
			}
			if err := tx.Model(duplicate).Updates(map[string]any{"status": duplicate.Status, "revision": duplicate.Revision, "inferred": duplicate.Inferred, "explicit_user_intent": strong, "expires_at": duplicate.ExpiresAt}).Error; err != nil {
				return err
			}
			if err := s.changed(ctx, tx, *duplicate, "reinforce"); err != nil {
				return err
			}
		}
		item.ID = duplicate.ID
	} else {
		if !strong {
			expires := now.Add(14 * 24 * time.Hour)
			item.Status = aimemory.StatusObserving
			item.ExpiresAt = &expires
			item.Inferred = true
			item.ExplicitUserIntent = false
		}
		if len(previous) > 0 {
			item.SupersedesItemID = &previous[0].ID
			item.AttributeKey = previous[0].AttributeKey
		}
		for _, old := range previous {
			old.Status = aimemory.StatusSuperseded
			old.Revision++
			if err := tx.Model(old).Updates(map[string]any{"status": old.Status, "revision": old.Revision, "valid_to": now, "forgotten_at": now}).Error; err != nil {
				return err
			}
			if err := s.changed(ctx, tx, *old, "supersede"); err != nil {
				return err
			}
		}
		if err := tx.Create(item).Error; err != nil {
			return err
		}
		if err := tx.Create(&MemoryItemVersion{ID: uuid.NewString(), UserID: item.UserID, ItemID: item.ID, Revision: 1, Summary: item.Summary, Content: item.Content, ContentHash: hash, CreatedAt: now}).Error; err != nil {
			return err
		}
		for _, old := range previous {
			if err := tx.Create(&MemoryRelation{ID: uuid.NewString(), UserID: item.UserID, FromItemID: item.ID, ToItemID: old.ID, Kind: "supersedes", CreatedAt: now}).Error; err != nil {
				return err
			}
		}
		if item.Status == aimemory.StatusActive {
			if err := s.changed(ctx, tx, *item, "activate"); err != nil {
				return err
			}
		}
	}
	sourceKind, citation := aimemory.SourceUserStatement, reason
	if assistantCitation != "" {
		sourceKind, citation = aimemory.SourceAssistant, assistantCitation
	}
	evidence := MemoryEvidence{ID: uuid.NewString(), UserID: item.UserID, ItemID: item.ID, SourceKind: sourceKind, ConversationID: &run.ConversationID, MessageID: &run.TriggerMessageID, RunID: &run.ID, AgentID: &version.AgentID, AgentVersionID: &version.ID, ActorUserID: &run.UserID, ExtractionInvocationID: nullable(invocationID), Citation: citation, ContentHash: hash, SourceRevision: 1, CreatedAt: now}
	if err := tx.Create(&evidence).Error; err != nil {
		return err
	}
	// Repeated evidence need not change Item revision. Give the event its own
	// aggregate so redelivery cannot collide with the original activation.
	if s.writer != nil && (duplicate != nil || item.Status == aimemory.StatusObserving) {
		_, err := s.writer.Append(ctx, tx, outbox.AppendInput{EventType: MemoryItemChangedEvent, AggregateType: "ai_memory_evidence", AggregateID: evidence.ID, AggregateVersion: 1, Payload: map[string]any{"item_id": item.ID, "user_id": item.UserID, "action": "evidence"}})
		return err
	}
	return nil
}
