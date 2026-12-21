package conversation

import (
	"context"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"gorm.io/gorm"
)

// Capture both counters under the same conversation lock used by message
// appends. Queued inputs may have a sequence without advancing the revision.
func waitPosition(tx *gorm.DB, run *AgentRun) (revision, sequence uint64, err error) {
	conversation, err := lockQueueConversation(tx, run)
	if err != nil {
		return 0, 0, err
	}
	if conversation.Status != "active" {
		return 0, 0, errs.New(errs.CodeConflict, "conversation is not active")
	}
	err = tx.Model(&ConversationMessage{}).Where("conversation_id=?", run.ConversationID).Select("COALESCE(MAX(sequence),0)").Scan(&sequence).Error
	return conversation.Revision, sequence, err
}

// Read the current revision and the writes explaining its delta in the same
// database snapshot. An old media message must never excuse a later edit.
func (s *AgentRuntimeService) waitRevisionMatches(ctx context.Context, run *AgentRun) (bool, error) {
	tdb, err := s.db.Tenant(ctx)
	if err != nil {
		return false, err
	}
	rows, err := tenantdata.TenantRaw[struct{ Matches bool }](tdb, `
		WITH current_conversation AS (
			SELECT id, tenant_id, status, revision FROM ai_conversations WHERE tenant_id=? AND id=?
		)
		SELECT status='active' AND CASE WHEN revision=? THEN true ELSE revision-? = (
			SELECT count(*) FROM ai_messages m
			WHERE m.tenant_id=c.tenant_id AND m.conversation_id=c.id AND m.run_id=?
			  AND m.status='committed' AND m.sequence > (
				SELECT (e.payload->>'message_sequence')::bigint FROM ai_agent_run_events e
				WHERE e.tenant_id=m.tenant_id AND e.run_id=m.run_id AND e.type IN ('run.paused','run.waiting_confirmation')
				  AND (e.payload->>'conversation_revision')::bigint=? AND e.payload->>'message_sequence' IS NOT NULL
				ORDER BY e.sequence DESC LIMIT 1
			  )
			  AND EXISTS (
				SELECT 1 FROM ai_background_tasks t
				WHERE t.tenant_id=m.tenant_id AND t.conversation_id=m.conversation_id AND t.run_id=m.run_id
				  AND t.status=? AND t.task_type IN (?,?,?,?)
				  AND ((t.delivery_mode=? AND m.role='assistant' AND m.idempotency_key='background-task:' || t.id)
				    OR (t.delivery_mode=? AND (
					(m.role='tool' AND m.idempotency_key='run:' || t.run_id || ':tool-result:' || t.tool_call_id)
					OR (m.role='assistant' AND m.idempotency_key=(CASE WHEN t.task_type=? THEN 'generated-image:' WHEN t.task_type=? THEN 'generated-video:' ELSE 'generated-audio:' END) || t.id)
				    )))
			  )
		) END AS matches FROM current_conversation c`, run.ConversationID, run.ConversationRevision, run.ConversationRevision,
		run.ID, run.ConversationRevision, TaskCompleted, aimodelruntime.ImageGenerationTaskType, aimodelruntime.VideoGenerationTaskType,
		aimodelruntime.SpeechGenerationTaskType, aimodelruntime.AudioGenerationTaskType,
		TaskDeliveryDetached, TaskDeliveryWait, aimodelruntime.ImageGenerationTaskType, aimodelruntime.VideoGenerationTaskType)
	return len(rows) == 1 && rows[0].Matches, err
}
