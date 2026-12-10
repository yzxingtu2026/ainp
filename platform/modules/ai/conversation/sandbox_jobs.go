package conversation

import (
	"context"
	"errors"
	"strconv"

	"github.com/yzxingtu2026/ainp/platform/framework/aiagentruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/dblock"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	protocol "github.com/yzxingtu2026/ainp/platform/framework/sandboxrunner"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/tooling"
	"gorm.io/gorm"
)

// ValidateJob binds the internal dispatch to an authorized tool invocation in
// the same run, principal and tenant. Approval remains owned by tool runtime:
// the invocation may be running, covered by an approved/consumed confirmation
// (ask approval executes while the Run waits), or referenced by a started
// background task (detached fulfillment completes the invocation early).
func (s *AgentRuntimeService) ValidateJob(ctx context.Context, runID, invocationID string) (protocol.JobOwner, error) {
	var run AgentRun
	if err := s.db.WithContext(ctx).Where("id = ?", runID).First(&run).Error; err != nil {
		return protocol.JobOwner{}, errs.New(errs.CodeNotFound, "Agent Run 不存在")
	}
	ac := auth.MustFromContext(ctx)
	if run.UserID == "" || run.UserID != ac.PrincipalID || (ac.AgentRunID != "" && ac.AgentRunID != runID) {
		return protocol.JobOwner{}, errs.New(errs.CodeForbidden, "作业必须属于当前用户的 Agent Run")
	}
	switch run.Status {
	case string(aiagentruntime.RunRunning), string(aiagentruntime.RunQueued), string(aiagentruntime.RunWaitingConfirmation), string(aiagentruntime.RunPaused):
	default:
		return protocol.JobOwner{}, errs.New(errs.CodeForbidden, "Agent Run 已结束，不能派发沙箱作业")
	}
	var invocation tooling.ToolInvocation
	if err := s.db.WithContext(ctx).Where("id = ? AND agent_run_id = ? AND principal_id = ?", invocationID, runID, ac.PrincipalID).First(&invocation).Error; err != nil {
		return protocol.JobOwner{}, errs.New(errs.CodeForbidden, "作业必须关联当前已授权的工具调用")
	}
	authorized := invocation.Status == tooling.ToolInvocationRunning
	if !authorized {
		var confirmations int64
		if err := s.db.WithContext(ctx).Model(&tooling.ToolConfirmation{}).Where("invocation_id = ? AND status IN ?", invocationID, []string{tooling.ToolConfirmationApproved, tooling.ToolConfirmationConsumed}).Count(&confirmations).Error; err != nil {
			return protocol.JobOwner{}, err
		}
		authorized = confirmations > 0
	}
	if !authorized {
		var tasks int64
		if err := s.db.WithContext(ctx).Model(&BackgroundTask{}).Where("invocation_id = ? AND status IN ?", invocationID, []string{TaskQueued, TaskRunning, TaskCompleted, TaskFailed}).Count(&tasks).Error; err != nil {
			return protocol.JobOwner{}, err
		}
		authorized = tasks > 0
	}
	if !authorized {
		return protocol.JobOwner{}, errs.New(errs.CodeForbidden, "作业必须关联当前已授权的工具调用")
	}
	return protocol.JobOwner{ConversationID: run.ConversationID, UserID: run.UserID}, nil
}
func (s *AgentRuntimeService) DeliverJobEvent(ctx context.Context, event protocol.Event) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := dblock.LockForTenant(tx, "ai_agent_runs", auth.MustFromContext(ctx).TenantID, event.RunID); err != nil {
			return err
		}
		var run AgentRun
		if err := tx.Where("id = ?", event.RunID).First(&run).Error; err != nil {
			return err
		}
		var prior AgentRunEvent
		err := tx.Where("run_id = ? AND type IN ? AND payload->>'job_id' = ? AND payload->>'job_sequence' = ?", run.ID, []string{protocol.JobOutputEvent, protocol.JobTerminalEvent}, event.JobID, strconv.FormatInt(event.Sequence, 10)).First(&prior).Error
		if err == nil {
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		kind := protocol.JobOutputEvent
		if event.Status != "" {
			kind = protocol.JobTerminalEvent
		}
		return s.appendEvent(ctx, tx, &run, kind, nil, event)
	})
}
