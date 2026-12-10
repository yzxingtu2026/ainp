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

// ValidateJob binds the internal dispatch to an existing running tool invocation
// in the same run, principal and tenant. Approval remains owned by tool runtime.
func (s *AgentRuntimeService) ValidateJob(ctx context.Context, runID, invocationID string) (protocol.JobOwner, error) {
	var run AgentRun
	if err := s.db.WithContext(ctx).Where("id = ?", runID).First(&run).Error; err != nil {
		return protocol.JobOwner{}, errs.New(errs.CodeNotFound, "Agent Run 不存在")
	}
	ac := auth.MustFromContext(ctx)
	if run.UserID == "" || run.UserID != ac.PrincipalID || (ac.AgentRunID != "" && ac.AgentRunID != runID) || run.Status != string(aiagentruntime.RunRunning) {
		return protocol.JobOwner{}, errs.New(errs.CodeForbidden, "作业必须属于当前运行中的 Agent Run")
	}
	var invocation tooling.ToolInvocation
	if err := s.db.WithContext(ctx).Where("id = ? AND agent_run_id = ? AND principal_id = ? AND status = ?", invocationID, runID, ac.PrincipalID, tooling.ToolInvocationRunning).First(&invocation).Error; err != nil {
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
