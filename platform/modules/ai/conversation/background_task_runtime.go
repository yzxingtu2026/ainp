package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aiagentruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/tooling"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const backgroundTaskTerminalEvent = "ai.background_task.terminal.v1"

// OnApprovedBackgroundTask bridges the confirmation path: approval starts the
// task, consumes the confirmation, then either keeps the Run paused or lets
// the existing confirmation resume path deliver the immediate task reference.
func (s *AgentRuntimeService) OnApprovedBackgroundTask(ctx context.Context, pending tooling.ToolBackgroundTaskPending, confirmation *tooling.ToolConfirmation) (*aitool.Result, error) {
	if confirmation == nil || confirmation.InvocationID != pending.InvocationID {
		return nil, errs.Validation("background task confirmation mismatch")
	}
	var step AgentStep
	if err := s.db.WithContext(ctx).Where("confirmation_id=? AND status=?", confirmation.ID, "waiting").Order("step_index DESC").First(&step).Error; err != nil {
		return nil, err
	}
	var run AgentRun
	if err := s.db.WithContext(ctx).Where("id=? AND status=?", step.RunID, string(aiagentruntime.RunWaitingConfirmation)).First(&run).Error; err != nil {
		return nil, err
	}
	task, err := s.StartBackgroundTask(ctx, BackgroundTaskStart{TaskType: pending.Request.TaskType, Payload: pending.Request.Payload, DeliveryMode: string(pending.Mode), ConversationID: run.ConversationID, RunID: run.ID, InvocationID: pending.InvocationID, ToolCallID: pending.ToolCallID, Deadline: s.now().Add(time.Duration(pending.Request.TimeoutSeconds) * time.Second)})
	if err != nil {
		return nil, err
	}
	ack := &aitool.Result{CallID: pending.ToolCallID, Status: aitool.ResultStatusCompleted, Summary: "background task started", Data: map[string]any{"task_id": task.ID, "status": task.Status}}
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if pending.Mode == aitool.AsyncDetached {
			if err := s.tools.CompleteClientFulfillment(ctx, tx, pending.InvocationID, ack); err != nil {
				return err
			}
		}
		return tx.Model(&tooling.ToolConfirmation{}).Where("id=? AND status=?", confirmation.ID, tooling.ToolConfirmationApproved).Updates(map[string]any{"status": tooling.ToolConfirmationConsumed, "consumed_at": s.now()}).Error
	}); err != nil {
		return nil, err
	}
	if pending.Mode == aitool.AsyncWait {
		if err := s.pauseApprovedBackgroundTask(ctx, &run, task.ID); err != nil {
			return nil, err
		}
	}
	return ack, nil
}

func (s *AgentRuntimeService) pauseApprovedBackgroundTask(ctx context.Context, run *AgentRun, taskID string) error {
	var terminal bool
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var locked AgentRun
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=?", run.ID).First(&locked).Error; err != nil {
			return err
		}
		if locked.Status != string(aiagentruntime.RunWaitingConfirmation) {
			return errs.New(errs.CodeConflict, "run is no longer waiting for approval")
		}
		var task BackgroundTask
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=? AND run_id=?", taskID, run.ID).First(&task).Error; err != nil {
			return err
		}
		res := tx.Model(&AgentRun{}).Where("id=? AND status=? AND revision=?", run.ID, locked.Status, locked.Revision).Updates(map[string]any{"status": string(aiagentruntime.RunPaused), "revision": gorm.Expr("revision+1")})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return errs.New(errs.CodeConflict, "run revision changed")
		}
		if err := s.appendEvent(ctx, tx, &locked, "run.paused", nil, map[string]any{"reason": "waiting_background_task", "task_id": task.ID}); err != nil {
			return err
		}
		*run = locked
		run.Status = string(aiagentruntime.RunPaused)
		run.Revision++
		terminal = task.Status == TaskCompleted || task.Status == TaskFailed || task.Status == TaskCancelled || task.Status == TaskTimedOut
		return nil
	})
	if err != nil {
		return err
	}
	if terminal {
		if _, err := s.setQueued(ctx, run, run.Revision, agentRunResumeEvent); err != nil {
			var latest AgentRun
			if s.db.WithContext(ctx).Where("id=? AND status=?", run.ID, string(aiagentruntime.RunQueued)).First(&latest).Error != nil {
				return err
			}
		}
	}
	return nil
}

func (s *AgentRuntimeService) beginBackgroundTask(ctx context.Context, run *AgentRun, step *AgentStep, pending tooling.ToolBackgroundTaskPending) (*BackgroundTask, error) {
	if pending.Mode != aitool.AsyncWait && pending.Mode != aitool.AsyncDetached {
		return nil, errs.Validation("invalid background task mode")
	}
	task, err := s.StartBackgroundTask(ctx, BackgroundTaskStart{TaskType: pending.Request.TaskType, Payload: pending.Request.Payload, DeliveryMode: string(pending.Mode), ConversationID: run.ConversationID, RunID: run.ID, InvocationID: pending.InvocationID, ToolCallID: pending.ToolCallID, Deadline: s.now().Add(time.Duration(pending.Request.TimeoutSeconds) * time.Second)})
	if err != nil {
		return nil, err
	}
	if pending.Mode == aitool.AsyncWait {
		step.ToolInvocationID = &pending.InvocationID
		if err := s.db.WithContext(ctx).Model(&AgentStep{}).Where("id=? AND status=?", step.ID, "running").Updates(map[string]any{"status": "waiting", "tool_invocation_id": pending.InvocationID}).Error; err != nil {
			return nil, err
		}
		step.Status = "waiting"
	}
	return task, nil
}

// finalizeBackgroundTaskWait releases the Agent worker lease. The Run and task
// locks use the same order as completion, so a very fast task cannot lose wakeup.
func (s *AgentRuntimeService) finalizeBackgroundTaskWait(ctx context.Context, run *AgentRun) error {
	var task BackgroundTask
	var revision uint64
	terminal := false
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var locked AgentRun
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=?", run.ID).First(&locked).Error; err != nil {
			return err
		}
		if locked.Status != "running" || locked.LeaseOwner != run.LeaseOwner {
			return errs.New(errs.CodeConflict, "run lease changed")
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("run_id=? AND delivery_mode=?", run.ID, TaskDeliveryWait).Order("created_at DESC").First(&task).Error; err != nil {
			return err
		}
		var conversation Conversation
		if err := tx.Where("id=?", run.ConversationID).First(&conversation).Error; err != nil {
			return err
		}
		if conversation.Status != "active" {
			return errs.New(errs.CodeConflict, "conversation is not active")
		}
		res := tx.Model(&AgentRun{}).Where("id=? AND status=? AND lease_owner=?", run.ID, "running", run.LeaseOwner).Updates(map[string]any{"status": string(aiagentruntime.RunPaused), "conversation_revision": conversation.Revision, "lease_owner": "", "lease_expires_at": nil, "revision": gorm.Expr("revision+1")})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return errs.New(errs.CodeConflict, "run lease changed")
		}
		if err := s.appendEvent(ctx, tx, run, "run.paused", nil, map[string]any{"reason": "waiting_background_task", "task_id": task.ID}); err != nil {
			return err
		}
		run.Status = string(aiagentruntime.RunPaused)
		run.ConversationRevision = conversation.Revision
		revision = locked.Revision + 1
		terminal = task.Status == TaskCompleted || task.Status == TaskFailed || task.Status == TaskCancelled || task.Status == TaskTimedOut
		return nil
	})
	if err != nil {
		return err
	}
	if terminal {
		run.Revision = revision
		_, err = s.setQueued(ctx, run, revision, agentRunResumeEvent)
		if err != nil {
			var latest AgentRun
			if s.db.WithContext(ctx).Where("id=? AND status=?", run.ID, string(aiagentruntime.RunQueued)).First(&latest).Error == nil {
				return nil
			}
		}
	}
	return err
}

func (s *AgentRuntimeService) resumeBackgroundTask(ctx context.Context, run *AgentRun) (bool, error) {
	var task BackgroundTask
	err := s.db.WithContext(ctx).Where("run_id=? AND delivery_mode=?", run.ID, TaskDeliveryWait).Order("created_at DESC").First(&task).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var step AgentStep
	if task.InvocationID == nil {
		return false, s.fail(ctx, run, "background_task_invocation_missing")
	}
	if err := s.db.WithContext(ctx).Where("run_id=? AND tool_invocation_id=?", run.ID, *task.InvocationID).Order("step_index DESC").First(&step).Error; err != nil {
		return false, err
	}
	if step.Status != "waiting" {
		if task.Status == TaskCompleted && task.TaskType == "ai.image_generation" {
			return false, s.appendTaskOutputImage(ctx, run, &task)
		}
		return false, nil
	}
	if task.Status == TaskQueued || task.Status == TaskRunning {
		return false, s.finalizeBackgroundTaskWait(ctx, run)
	}
	currentRevision := s.currentConversationRevision(ctx, run)
	if currentRevision != run.ConversationRevision {
		// A prior attempt may have committed the tool result and image before
		// marking the step complete. Only those exact idempotent writes are safe.
		var ownMessages int64
		if task.TaskType == "ai.image_generation" && task.Status == TaskCompleted {
			keys := []string{"run:" + run.ID + ":tool-result:" + task.ToolCallID, "generated-image:" + task.ID}
			if err := s.db.WithContext(ctx).Model(&ConversationMessage{}).Where("conversation_id=? AND idempotency_key IN ?", run.ConversationID, keys).Count(&ownMessages).Error; err != nil {
				return false, err
			}
		}
		if ownMessages == 0 || currentRevision != run.ConversationRevision+uint64(ownMessages) {
			return false, s.fail(ctx, run, "conversation_revision_changed")
		}
	}
	var invocation tooling.ToolInvocation
	if err := s.db.WithContext(ctx).Where("id=? AND status IN ?", *task.InvocationID, []string{tooling.ToolInvocationCompleted, tooling.ToolInvocationFailed}).First(&invocation).Error; err != nil {
		return false, s.fail(ctx, run, "background_task_result_missing")
	}
	var result aitool.Result
	if err := json.Unmarshal(invocation.ResultJSON, &result); err != nil {
		return false, s.fail(ctx, run, "background_task_result_invalid")
	}
	call := aimodelruntime.OutputItem{Type: aimodelruntime.PartToolCall, ToolCallID: task.ToolCallID, ToolName: tooling.ModelToolName(invocation.ToolID)}
	_, err = s.appendToolResult(ctx, run, &step, call, &result, nil)
	if err == nil && task.Status == TaskCompleted && task.TaskType == "ai.image_generation" {
		err = s.appendTaskOutputImage(ctx, run, &task)
	}
	return err == nil, err
}

func (s *AgentRuntimeService) appendTaskOutputImage(ctx context.Context, run *AgentRun, task *BackgroundTask) error {
	part, err := s.taskOutputImage(ctx, task)
	if err != nil {
		return err
	}
	_, err = s.conversations.AppendRuntimeMessage(ctx, run.ConversationID, run.ID, "assistant", "generated-image:"+task.ID, []aimodelruntime.ContentPart{{Type: aimodelruntime.PartOutputText, Text: "生成的图片已作为附件保存。"}, part})
	return err
}

// detachedTaskUserText keeps the conversation notice human-readable Chinese;
// the controlled English safe_summary stays on the task row for audit.
func detachedTaskUserText(task *BackgroundTask) string {
	label := "后台任务"
	if task.TaskType == "ai.image_generation" {
		label = "图片生成"
	}
	switch task.Status {
	case TaskCompleted:
		if task.TaskType == "ai.image_generation" {
			return "图片生成完成，图片已作为附件保存。"
		}
		if task.SafeSummary != "" {
			return label + "完成：" + task.SafeSummary
		}
		return label + "完成"
	case TaskCancelled:
		return label + "已取消"
	case TaskTimedOut:
		return label + "超时未完成，请稍后重试"
	}
	switch task.ErrorCategory {
	case "model_not_found", "model_unavailable":
		return label + "失败：模型不可用或未找到，请检查默认图像模型设置"
	case "provider_unavailable":
		return label + "失败：图像服务暂时不可用，自动重试未成功，请稍后再试"
	case "attachment_unavailable":
		return label + "失败：参考图片不可用或已更新"
	case "invalid_request":
		return label + "失败：生成请求参数无效"
	case "capability_not_supported", "model_protocol_unsupported":
		var payload struct {
			References []json.RawMessage `json:"references"`
		}
		_ = json.Unmarshal(task.PayloadJSON, &payload)
		if len(payload.References) > 0 {
			return label + "失败：当前默认图像模型不支持参考图（图生图），请去掉参考图重试或更换支持图生图的图像模型"
		}
		return label + "失败：当前图像模型不支持该请求"
	case "generation_failed":
		return label + "失败：图片生成失败，请稍后重试"
	}
	if task.SafeSummary != "" {
		return label + "失败：" + task.SafeSummary
	}
	return label + "失败，请稍后重试"
}

func taskToolResult(task *BackgroundTask, status, ref, summary, category string) *aitool.Result {
	if status == TaskCompleted {
		result := &aitool.Result{CallID: task.ToolCallID, Status: aitool.ResultStatusCompleted, Summary: summary, Data: map[string]any{"task_id": task.ID, "status": status, "result_ref": ref}}
		if ref != "" {
			result.ResourceRefs = []string{ref}
			if task.TaskType == "ai.image_generation" && strings.HasPrefix(ref, "attachment:") {
				result.Data = map[string]any{"task_id": task.ID, "status": status, "result_ref": ref, "attachment_id": strings.TrimPrefix(ref, "attachment:")}
			}
		}
		return result
	}
	return &aitool.Result{CallID: task.ToolCallID, Status: aitool.ResultStatusFailed, Summary: summary, ErrorCategory: category, Data: map[string]any{"task_id": task.ID, "status": status}}
}

func (s *AgentRuntimeService) taskOutputImage(ctx context.Context, task *BackgroundTask) (aimodelruntime.ContentPart, error) {
	id := strings.TrimPrefix(task.ResultRef, "attachment:")
	if id == "" || id == task.ResultRef || s.captureAssets == nil {
		return aimodelruntime.ContentPart{}, errs.New(errs.CodeNotFound, "generated image unavailable")
	}
	asset, err := s.captureAssets.Resolve(ctx, aimodelruntime.AssetResolveRequest{AttachmentID: id, Purpose: "model_input"})
	if err != nil {
		return aimodelruntime.ContentPart{}, err
	}
	clear(asset.Data)
	return aimodelruntime.ContentPart{Type: aimodelruntime.PartOutputImage, ImageAttachmentID: id, AttachmentRevision: asset.Revision}, nil
}

func (s *AgentRuntimeService) settleBackgroundTask(ctx context.Context, task *BackgroundTask, status, ref, summary, category string) error {
	if !validTaskTransition(task.Status, status) {
		return nil
	}
	now := s.now()
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var run AgentRun
		if task.DeliveryMode == TaskDeliveryWait && task.RunID != nil {
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=?", *task.RunID).First(&run).Error; err != nil {
				return err
			}
		}
		var locked BackgroundTask
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=?", task.ID).First(&locked).Error; err != nil {
			return err
		}
		if !validTaskTransition(locked.Status, status) {
			return nil
		}
		if task.LeaseOwner != "" && locked.LeaseOwner != task.LeaseOwner {
			return errs.New(errs.CodeConflict, "background task lease changed")
		}
		progress := locked.Progress
		if status == TaskCompleted {
			progress = 100
		}
		if err := tx.Model(&locked).Updates(map[string]any{"status": status, "progress": progress, "result_ref": ref, "safe_summary": summary, "error_category": category, "finished_at": now, "updated_at": now, "lease_owner": "", "lease_expires_at": nil}).Error; err != nil {
			return err
		}
		if locked.DeliveryMode == TaskDeliveryWait && locked.InvocationID != nil {
			result := taskToolResult(&locked, status, ref, summary, category)
			if err := s.tools.CompleteClientFulfillment(ctx, tx, *locked.InvocationID, result); err != nil {
				return err
			}
			if run.Status == string(aiagentruntime.RunPaused) {
				res := tx.Model(&AgentRun{}).Where("id=? AND status=? AND revision=?", run.ID, string(aiagentruntime.RunPaused), run.Revision).Updates(map[string]any{"status": string(aiagentruntime.RunQueued), "lease_owner": "", "lease_expires_at": nil, "revision": gorm.Expr("revision+1")})
				if res.Error != nil {
					return res.Error
				}
				if res.RowsAffected == 1 && s.writer != nil {
					if err := s.appendEvent(ctx, tx, &run, "run.queued", nil, map[string]any{"resume": true, "reason": "background_task_settled"}); err != nil {
						return err
					}
					_, err := s.writer.Append(ctx, tx, outbox.AppendInput{EventType: agentRunResumeEvent, AggregateType: "ai_agent_run", AggregateID: run.ID, AggregateVersion: int64(run.Revision + 1), Payload: map[string]any{"run_id": run.ID}})
					if err != nil {
						return err
					}
				}
			}
		} else if locked.DeliveryMode == TaskDeliveryDetached && s.writer != nil {
			_, err := s.writer.Append(ctx, tx, outbox.AppendInput{EventType: backgroundTaskTerminalEvent, AggregateType: "ai_background_task", AggregateID: locked.ID, AggregateVersion: 1, Payload: map[string]any{"task_id": locked.ID}})
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// DeliverDetachedTask consumes a terminal task event in a worker process.
// Replaying the same event keeps the conversation message idempotent.
func (s *AgentRuntimeService) DeliverDetachedTask(ctx context.Context, taskID string) error {
	var task BackgroundTask
	if err := s.db.WithContext(ctx).Where("id=? AND delivery_mode=?", taskID, TaskDeliveryDetached).First(&task).Error; err != nil {
		return err
	}
	if task.ConversationID == nil || task.RunID == nil {
		return nil
	}
	if task.Status == TaskQueued || task.Status == TaskRunning {
		return fmt.Errorf("task is not terminal")
	}
	text := detachedTaskUserText(&task)
	parts := []aimodelruntime.ContentPart{{Type: aimodelruntime.PartOutputText, Text: text}}
	if task.Status == TaskCompleted && task.TaskType == "ai.image_generation" {
		part, err := s.taskOutputImage(ctx, &task)
		if err != nil {
			return err
		}
		parts = append(parts, part)
	}
	_, err := s.conversations.AppendRuntimeMessage(ctx, *task.ConversationID, *task.RunID, "assistant", "background-task:"+task.ID, parts)
	if err != nil {
		return err
	}
	if s.writer == nil {
		return nil
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var locked BackgroundTask
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=?", task.ID).First(&locked).Error; err != nil {
			return err
		}
		var existing int64
		if err := tx.Model(&outbox.Event{}).Where("aggregate_type=? AND aggregate_id=? AND event_type=?", "ai_background_task", task.ID, "notification.requested.v1").Count(&existing).Error; err != nil {
			return err
		}
		if existing > 0 {
			return nil
		}
		_, err := s.writer.Append(ctx, tx, outbox.AppendInput{EventType: "notification.requested.v1", AggregateType: "ai_background_task", AggregateID: task.ID, AggregateVersion: 1,
			Payload: map[string]any{"definition_key": "ai.background_task_finished", "recipients": []map[string]any{{"type": "user", "id": task.PrincipalID}}, "variables": map[string]any{"task_id": task.ID, "status": task.Status}, "locale": "zh-CN", "idempotency_key": "background-task:" + task.ID}})
		return err
	})
}

type backgroundTaskReporter struct {
	service *AgentRuntimeService
	taskID  string
	base    job.Reporter
}

func (r backgroundTaskReporter) Progress(ctx context.Context, percent int, message string) error {
	if percent < 0 || percent > 100 {
		return errs.Validation("invalid task progress")
	}
	if err := r.service.db.WithContext(ctx).Model(&BackgroundTask{}).Where("id=? AND status=? AND progress<=?", r.taskID, TaskRunning, percent).Update("progress", percent).Error; err != nil {
		return err
	}
	return r.base.Progress(ctx, percent, message)
}

func (r backgroundTaskReporter) SetResultRef(ctx context.Context, ref string) error {
	return r.base.SetResultRef(ctx, ref)
}

func taskContextFromEnvelope(ctx context.Context, env outbox.Envelope) context.Context {
	return auth.WithContext(ctx, &auth.Context{TenantID: env.TenantID, Realm: auth.NormalizeRealm(auth.Realm(env.Realm)), PrincipalID: env.ActorID, Principal: env.Principal, ClientSurface: env.ClientSurface, Audience: env.Audience, RequestID: env.CorrelationID, Authenticated: true, Client: "outbox"})
}
