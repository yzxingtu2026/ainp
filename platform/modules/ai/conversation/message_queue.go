package conversation

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/dblock"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"gorm.io/gorm"
)

var unfinishedRunStatuses = []string{"queued", "running", "waiting_confirmation", "paused"}

func (s *ConversationService) CancelQueuedMessage(ctx context.Context, r MessageGetRequest) (any, error) {
	ac, err := conversationActor(ctx)
	if err != nil {
		return nil, err
	}
	var message ConversationMessage
	db := s.db.WithContext(ctx)
	if err := db.Where("id=? AND author_user_id=? AND status=?", r.ID, ac.PrincipalID, "queued").First(&message).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errs.New(errs.CodeNotFound, "queued message not found")
		}
		return nil, err
	}
	if _, _, err := s.get(ctx, message.ConversationID, true); err != nil {
		return nil, err
	}
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := dblock.LockForTenant(tx, "ai_conversations", ac.TenantID, message.ConversationID); err != nil {
			return err
		}
		res := tx.Model(&ConversationMessage{}).Where("id=? AND author_user_id=? AND status=?", r.ID, ac.PrincipalID, "queued").Update("status", "cancelled")
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return errs.New(errs.CodeConflict, "message already consumed or withdrawn")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	message.Status = "cancelled"
	return message, nil
}

func (s *ConversationService) InterjectQueuedMessage(ctx context.Context, r MessageGetRequest) (any, error) {
	ac, err := conversationActor(ctx)
	if err != nil {
		return nil, err
	}
	var message ConversationMessage
	db := s.db.WithContext(ctx)
	if err := db.Where("id=? AND author_user_id=? AND status=?", r.ID, ac.PrincipalID, "queued").First(&message).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errs.New(errs.CodeNotFound, "queued message not found")
		}
		return nil, err
	}
	if _, _, err := s.get(ctx, message.ConversationID, true); err != nil {
		return nil, err
	}
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := dblock.LockForTenant(tx, "ai_conversations", ac.TenantID, message.ConversationID); err != nil {
			return err
		}
		res := tx.Model(&ConversationMessage{}).Where("id=? AND author_user_id=? AND status=?", r.ID, ac.PrincipalID, "queued").Update("interject", true)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return errs.New(errs.CodeConflict, "message already consumed or withdrawn")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	message.Interject = true
	return message, nil
}

// The caller holds the conversation lock shared with enqueue and withdrawal.
// interjectOnly limits selection to messages the author explicitly marked for
// mid-run interjection. limit caps how many messages one consumption event
// commits (queue drains and follow-up runs take one message at a time); 0
// commits the whole selection, used by explicit Start supersede.
func commitMessageQueue(tx *gorm.DB, conversation *Conversation, now time.Time, interjectOnly bool, limit int) ([]string, error) {
	queue := tx.Model(&ConversationMessage{}).Where("conversation_id=? AND status=?", conversation.ID, "queued")
	if interjectOnly {
		queue = queue.Where("interject=?", true)
	}
	var ids []string
	head := queue.Session(&gorm.Session{}).Order("sequence ASC")
	if limit > 0 {
		head = head.Limit(limit)
	}
	if err := head.Pluck("id", &ids).Error; err != nil || len(ids) == 0 {
		return nil, err
	}
	// Enqueue-time sequences only order the queue; history must follow commit
	// order so a queued user message never precedes an earlier assistant reply.
	var last uint64
	if err := tx.Model(&ConversationMessage{}).Where("conversation_id=?", conversation.ID).Select("COALESCE(MAX(sequence),0)").Scan(&last).Error; err != nil {
		return nil, err
	}
	for _, id := range ids {
		last++
		if err := tx.Model(&ConversationMessage{}).Where("id=?", id).Updates(map[string]any{"status": "committed", "committed_at": now, "sequence": last}).Error; err != nil {
			return nil, err
		}
	}
	conversation.Revision++
	if err := tx.Model(&Conversation{}).Where("id=?", conversation.ID).Updates(map[string]any{"revision": conversation.Revision, "last_message_at": now}).Error; err != nil {
		return nil, err
	}
	return ids, nil
}

func lockQueueConversation(tx *gorm.DB, run *AgentRun) (*Conversation, error) {
	if err := dblock.LockForTenant(tx, "ai_conversations", run.TenantID, run.ConversationID); err != nil {
		return nil, err
	}
	var conversation Conversation
	err := tx.Where("id=?", run.ConversationID).First(&conversation).Error
	return &conversation, err
}

func (s *AgentRuntimeService) drainAtTurnBoundary(ctx context.Context, run *AgentRun) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		conversation, err := lockQueueConversation(tx, run)
		if err != nil {
			return err
		}
		ids, err := commitMessageQueue(tx, conversation, s.now(), true, 1)
		if err != nil || len(ids) == 0 {
			return err
		}
		res := tx.Model(&AgentRun{}).Where("id=? AND status=? AND lease_owner=?", run.ID, "running", run.LeaseOwner).Update("conversation_revision", conversation.Revision)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return errs.New(errs.CodeConflict, "agent run lease changed")
		}
		run.ConversationRevision = conversation.Revision
		return s.appendEvent(ctx, tx, run, "queue.consumed", nil, map[string]any{"message_ids": ids, "conversation_revision": conversation.Revision})
	})
}

// Authorization is checked afresh by Execute using the persisted actor and session.
func (s *AgentRuntimeService) startQueuedFollowUp(ctx context.Context, tx *gorm.DB, source *AgentRun) (string, error) {
	conversation, err := lockQueueConversation(tx, source)
	if err != nil {
		return "", err
	}
	ids, err := commitMessageQueue(tx, conversation, s.now(), false, 1)
	if err != nil || len(ids) == 0 {
		return "", err
	}
	var trigger ConversationMessage
	if err := tx.Select("author_user_id", "tool_permission_mode").Where("id=?", ids[0]).First(&trigger).Error; err != nil {
		return "", err
	}
	run := AgentRun{
		ToolPermissionMode: trigger.permissionModeFor(source.UserID),
		ID:                 uuid.NewString(), TenantID: source.TenantID, UserID: source.UserID, PrincipalKind: source.PrincipalKind,
		SessionID: source.SessionID, AuthVersion: source.AuthVersion, ClientSurface: source.ClientSurface, Audience: source.Audience,
		OriginRequestID: source.OriginRequestID, TraceID: source.TraceID, ConversationID: conversation.ID, ConversationRevision: conversation.Revision,
		TriggerMessageID: ids[0], AgentVersionID: conversation.AgentVersionID, ModelAliasOverride: source.ModelAliasOverride, ReasoningEffort: source.ReasoningEffort,
		PageContextJSON: source.PageContextJSON, PageContextType: source.PageContextType, PageContextStatus: source.PageContextStatus, PageContextBytes: source.PageContextBytes,
		Status: "queued", ExecutionMode: "normal", BudgetJSON: jsonBytes(map[string]any{}), IdempotencyKey: "queue-follow-up:" + ids[0], Revision: 1,
	}
	if err := s.enqueueRun(ctx, tx, &run); err != nil {
		return "", err
	}
	return run.ID, nil
}

func (s *AgentRuntimeService) enqueueRun(ctx context.Context, tx *gorm.DB, run *AgentRun) error {
	if err := tx.Create(run).Error; err != nil {
		return err
	}
	if err := s.appendEvent(ctx, tx, run, "run.queued", nil, map[string]any{"conversation_revision": run.ConversationRevision, "page_context_status": run.PageContextStatus, "page_type": run.PageContextType, "page_context_bytes": run.PageContextBytes}); err != nil {
		return err
	}
	if s.writer == nil {
		return nil
	}
	_, err := s.writer.Append(ctx, tx, outbox.AppendInput{EventType: agentRunRequestedEvent, AggregateType: "ai_agent_run", AggregateID: run.ID, AggregateVersion: 1, Payload: map[string]any{"run_id": run.ID}})
	return err
}
