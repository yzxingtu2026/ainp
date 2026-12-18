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

func grounded(c memoryCandidate, user string) bool {
	if UnsafeMemoryText(strings.Join([]string{c.Summary, c.Content, c.AttributeKey, c.AttributeValue}, "\n")) || transient.MatchString(c.Content) {
		return false
	}
	if !strings.Contains(user, strings.TrimSpace(c.Content)) {
		return false
	}
	if c.AttributeKey == "" {
		return c.AttributeValue == "" && c.Kind != aimemory.TypePreference
	}
	return attributeName.MatchString(c.AttributeKey) && strings.TrimSpace(c.AttributeValue) != "" && strings.Contains(c.Content, c.AttributeValue)
}

func sameFact(a, b MemoryItem) bool {
	if a.Type != b.Type || a.AttributeKey != b.AttributeKey {
		return false
	}
	if a.AttributeKey != "" {
		return strings.EqualFold(strings.TrimSpace(a.AttributeValue), strings.TrimSpace(b.AttributeValue))
	}
	return strings.EqualFold(strings.Join(strings.Fields(a.Content), " "), strings.Join(strings.Fields(b.Content), " "))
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
func (s *MemoryExtractionService) form(ctx context.Context, tx *gorm.DB, item *MemoryItem, run AgentRun, version agentVersionProjection, invocationID, hash, reason string) error {
	now := item.RecordedAt
	if item.ValidTo != nil && !item.ValidTo.After(now) {
		return nil
	}
	var history []MemoryItem
	q := tx.Where("user_id=? AND agent_id IS NOT DISTINCT FROM ? AND project_id IS NOT DISTINCT FROM ? AND attribute_key=?", item.UserID, item.AgentID, item.ProjectID, item.AttributeKey)
	if err := q.Where("status IN ('active','observing') OR forgotten_at IS NOT NULL").Order("recorded_at DESC,id").Find(&history).Error; err != nil {
		return err
	}
	var previous, duplicate *MemoryItem
	for i := range history {
		old := &history[i]
		same := sameFact(*old, *item)
		if !same && item.AttributeKey == "" {
			continue
		}
		if old.ForgottenAt != nil {
			if !item.ObservedAt.After(*old.ForgottenAt) {
				return nil
			}
			continue
		}
		if old.ValidTo != nil && !old.ValidTo.After(now) || old.ExpiresAt != nil && !old.ExpiresAt.After(now) {
			continue
		}
		if same {
			duplicate = old
			continue
		}
		if old.Status == aimemory.StatusActive {
			previous = old
		}
	}
	strong := item.ExplicitUserIntent && item.Confidence >= 0.85
	if previous != nil && (!strong || !item.ObservedAt.After(previous.ObservedAt)) {
		return nil
	}
	if duplicate != nil && previous != nil && duplicate.Status == aimemory.StatusObserving {
		// A past observation must not bypass a newer explicit correction.
		if !strong {
			return nil
		}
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
		if duplicate.Status == aimemory.StatusObserving && (strong || independent && item.Confidence >= 0.8 && duplicate.Confidence >= 0.8) || strong && duplicate.Inferred {
			duplicate.Status = aimemory.StatusActive
			duplicate.Inferred = !strong
			duplicate.ExplicitUserIntent = strong
			duplicate.Revision++
			if err := tx.Model(duplicate).Updates(map[string]any{"status": duplicate.Status, "revision": duplicate.Revision, "inferred": duplicate.Inferred, "explicit_user_intent": strong, "expires_at": nil}).Error; err != nil {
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
		if previous != nil {
			if previous.ValidFrom != nil && !previous.ValidFrom.Before(now) {
				return nil
			}
			previous.Status = aimemory.StatusSuperseded
			previous.Revision++
			if err := tx.Model(previous).Updates(map[string]any{"status": previous.Status, "revision": previous.Revision, "valid_to": now, "forgotten_at": now}).Error; err != nil {
				return err
			}
			if err := s.changed(ctx, tx, *previous, "supersede"); err != nil {
				return err
			}
			item.SupersedesItemID = &previous.ID
		}
		if err := tx.Create(item).Error; err != nil {
			return err
		}
		if err := tx.Create(&MemoryItemVersion{ID: uuid.NewString(), UserID: item.UserID, ItemID: item.ID, Revision: 1, Summary: item.Summary, Content: item.Content, ContentHash: hash, CreatedAt: now}).Error; err != nil {
			return err
		}
		if previous != nil {
			if err := tx.Create(&MemoryRelation{ID: uuid.NewString(), UserID: item.UserID, FromItemID: item.ID, ToItemID: previous.ID, Kind: "supersedes", CreatedAt: now}).Error; err != nil {
				return err
			}
		}
		if item.Status == aimemory.StatusActive {
			if err := s.changed(ctx, tx, *item, "activate"); err != nil {
				return err
			}
		}
	}
	evidence := MemoryEvidence{ID: uuid.NewString(), UserID: item.UserID, ItemID: item.ID, SourceKind: aimemory.SourceUserStatement, ConversationID: &run.ConversationID, MessageID: &run.TriggerMessageID, RunID: &run.ID, AgentID: &version.AgentID, AgentVersionID: &version.ID, ActorUserID: &run.UserID, ExtractionInvocationID: nullable(invocationID), Citation: reason, ContentHash: hash, SourceRevision: 1, CreatedAt: now}
	return tx.Create(&evidence).Error
}
