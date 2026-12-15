package studio

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/dblock"
	"github.com/yzxingtu2026/ainp/platform/framework/revision"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"gorm.io/gorm"
)

// videoTask is private to a tenant-scoped NodeRun. The parent row supplies
// run, iteration and logical identity. Never embed this record in an API DTO.
type videoTask struct {
	TaskID             string                    `json:"task_id"`
	DeploymentID       string                    `json:"deployment_id"`
	InvocationID       string                    `json:"invocation_id"`
	ProviderTaskID     string                    `json:"provider_task_id,omitempty"`
	AttachmentID       string                    `json:"attachment_id"`
	AttachmentRevision string                    `json:"attachment_revision,omitempty"`
	Stage              aimodelruntime.VideoStage `json:"stage"`
	ErrorCategory      string                    `json:"error_category,omitempty"`
	History            []videoPeriod             `json:"history"`
}

type videoPeriod struct {
	Stage      aimodelruntime.VideoStage `json:"stage"`
	StartedAt  time.Time                 `json:"started_at"`
	FinishedAt *time.Time                `json:"finished_at,omitempty"`
}

type VideoProgress struct {
	Stage          aimodelruntime.VideoStage `json:"stage" title:"阶段"`
	History        []VideoStagePeriod        `json:"history" title:"已发生阶段"`
	StartedAt      time.Time                 `json:"started_at" title:"提交开始时间"`
	FinishedAt     *time.Time                `json:"finished_at,omitempty" title:"任务结束时间"`
	ElapsedMS      int64                     `json:"elapsed_ms" title:"累计耗时（毫秒）"`
	StageElapsedMS int64                     `json:"stage_elapsed_ms" title:"当前阶段耗时（毫秒）"`
	ErrorCategory  string                    `json:"error_category,omitempty" title:"错误分类"`
}

// VideoStagePeriod contains only the display facts from a private checkpoint.
type VideoStagePeriod struct {
	Stage      aimodelruntime.VideoStage `json:"stage" title:"阶段"`
	StartedAt  time.Time                 `json:"started_at" title:"开始时间"`
	FinishedAt *time.Time                `json:"finished_at,omitempty" title:"结束时间"`
}

type VideoNodeProgress struct {
	NodeRunID   string  `json:"node_run_id" title:"节点运行标识"`
	NodeID      string  `json:"node_id" title:"节点标识"`
	ParentRunID *string `json:"parent_run_id,omitempty" title:"所属迭代节点运行"`
	ItemIndex   *int    `json:"item_index,omitempty" title:"迭代下标"`
	VideoProgress
}

func (t *videoTask) progress(now time.Time) *VideoProgress {
	if t == nil || len(t.History) == 0 {
		return nil
	}
	last := t.History[len(t.History)-1]
	if last.FinishedAt != nil {
		now = *last.FinishedAt
	}
	history := make([]VideoStagePeriod, 0, len(t.History))
	for _, period := range t.History {
		history = append(history, VideoStagePeriod{Stage: period.Stage, StartedAt: period.StartedAt, FinishedAt: period.FinishedAt})
	}
	return &VideoProgress{Stage: t.Stage, History: history, StartedAt: t.History[0].StartedAt, FinishedAt: last.FinishedAt,
		ElapsedMS:      max(0, now.Sub(t.History[0].StartedAt).Milliseconds()),
		StageElapsedMS: max(0, now.Sub(last.StartedAt).Milliseconds()), ErrorCategory: t.ErrorCategory}
}

func (t *videoTask) terminal() bool {
	switch t.Stage {
	case aimodelruntime.StageCompleted, aimodelruntime.StageFailed, aimodelruntime.StageExpired, aimodelruntime.StageCancelled, aimodelruntime.StageUnknown:
		return true
	}
	return false
}

func (t *videoTask) advance(stage aimodelruntime.VideoStage, category string, now time.Time) {
	if t.terminal() || t.Stage == stage {
		return
	}
	if n := len(t.History); n > 0 {
		t.History[n-1].FinishedAt = &now
	}
	t.Stage, t.ErrorCategory = stage, category
	period := videoPeriod{Stage: stage, StartedAt: now}
	if t.terminal() {
		period.FinishedAt = &now
	}
	t.History = append(t.History, period)
}

// Only opaque identifiers can enter the checkpoint, even with a custom runtime.
var videoID = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,256}$`)

func (n *WorkflowNodeRun) observe(event aimodelruntime.VideoTaskEvent) error {
	t := n.VideoTask
	stage := event.Stage
	if stage == aimodelruntime.StageSubmitting {
		// Repeating the intent is never permission for another paid call.
		if t != nil || !videoID.MatchString(event.DeploymentID) {
			return aimodelruntime.ErrVideoCheckpoint
		}
		t = &videoTask{TaskID: n.ID, DeploymentID: event.DeploymentID,
			InvocationID: aimodelruntime.VideoInvocationID(n.TenantID, n.ID), AttachmentID: aimodelruntime.VideoAttachmentID(n.ID)}
		n.VideoTask = t
	} else if t == nil || t.terminal() {
		return aimodelruntime.ErrVideoCheckpoint
	}
	polling := t.Stage == aimodelruntime.StageSubmitted || t.Stage == aimodelruntime.StageQueued || t.Stage == aimodelruntime.StageGenerating
	category := ""
	switch stage {
	case aimodelruntime.StageSubmitting:
	case aimodelruntime.StageSubmitted:
		if t.Stage != aimodelruntime.StageSubmitting || !videoID.MatchString(event.ProviderTaskID) || !videoID.MatchString(event.InvocationID) {
			return aimodelruntime.ErrVideoCheckpoint
		}
		t.ProviderTaskID, t.InvocationID = event.ProviderTaskID, event.InvocationID
	case aimodelruntime.StageSaving:
		if t.Stage != aimodelruntime.StageDownloading {
			return aimodelruntime.ErrVideoCheckpoint
		}
	case aimodelruntime.StageQueued, aimodelruntime.StageGenerating, aimodelruntime.StageDownloading,
		aimodelruntime.StageCancelled, aimodelruntime.StageExpired, aimodelruntime.StageFailed:
		if !polling || stage == aimodelruntime.StageQueued && t.Stage == aimodelruntime.StageGenerating {
			return aimodelruntime.ErrVideoCheckpoint
		}
		switch stage {
		case aimodelruntime.StageFailed:
			category = "provider_failed"
		case aimodelruntime.StageCancelled:
			category = "cancelled"
		case aimodelruntime.StageExpired:
			category = "expired"
		}
	default:
		return aimodelruntime.ErrVideoCheckpoint
	}
	t.advance(stage, category, time.Now().UTC())
	return nil
}

// All task writes lock the Run first, just like node admission. A claim or
// cancellation cannot commit between the attempt check and the node update.
// No lock is held across Submit, Poll, Fetch or object storage.
func (x *nodeRunner) writeVideo(ctx context.Context, id string, fields map[string]any, change func(*WorkflowNodeRun) error) error {
	return x.service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := dblock.LockForTenant(tx, "workflow_runs", x.run.TenantID, x.run.ID); err != nil {
			return err
		}
		var run WorkflowRun
		if err := tx.Select("id").Take(&run, "id=? AND worker_attempt=? AND status=?", x.run.ID, x.run.WorkerAttempt, Running).Error; err != nil {
			return err
		}
		var node WorkflowNodeRun
		if err := tx.Select("id", "tenant_id", "video_task", "revision").Take(&node, "id=? AND run_id=? AND status=?", id, x.run.ID, Running).Error; err != nil {
			return err
		}
		if err := change(&node); err != nil {
			return err
		}
		return node.saveVideo(tx, fields)
	})
}

func (n *WorkflowNodeRun) saveVideo(tx *gorm.DB, fields map[string]any) error {
	if n.VideoTask != nil {
		for i := range n.VideoTask.History {
			period := &n.VideoTask.History[i]
			period.StartedAt = period.StartedAt.Truncate(time.Microsecond)
			if period.FinishedAt != nil {
				finished := period.FinishedAt.Truncate(time.Microsecond)
				period.FinishedAt = &finished
			}
		}
		raw, err := json.Marshal(n.VideoTask)
		if err != nil {
			return err
		}
		fields["video_task"] = json.RawMessage(raw)
	}
	fields["revision"] = n.Revision + 1
	return revision.CheckUpdateResult(tx.Model(&WorkflowNodeRun{}).Scopes(revision.WithExpectedRevision(n.Revision)).
		Where("id=? AND status=?", n.ID, Running).Updates(fields))
}

func (x *nodeRunner) finishVideo(ctx context.Context, id string, fields map[string]any, out json.RawMessage, failure error, resumed bool) error {
	return x.writeVideo(ctx, id, fields, func(n *WorkflowNodeRun) error {
		t := n.VideoTask
		if t == nil {
			return nil // legacy recovery, preflight failure or custom MediaRuntime
		}
		now := fields["finished_at"].(time.Time).Truncate(time.Microsecond)
		fields["finished_at"] = now
		switch {
		case failure == nil:
			var result workflow.MediaOutput
			if t.terminal() || json.Unmarshal(out, &result) != nil || result.AttachmentID != t.AttachmentID || !videoID.MatchString(result.Revision) {
				return aimodelruntime.ErrVideoCheckpoint
			}
			t.AttachmentRevision = result.Revision
			t.advance(aimodelruntime.StageCompleted, "", now)
		case t.terminal():
			// Preserve explicit provider failures across a crash before node commit.
			// The final period ends with the node, even when the provider reported
			// its terminal state before the node transaction committed.
			if len(t.History) > 0 {
				t.History[len(t.History)-1].FinishedAt = &now
			}
		case errors.Is(failure, aimodelruntime.ErrVideoCheckpoint):
			t.advance(aimodelruntime.StageUnknown, "checkpoint_failed", now)
		case resumed:
			t.advance(aimodelruntime.StageUnknown, "interrupted", now)
		case t.Stage == aimodelruntime.StageDownloading:
			t.advance(aimodelruntime.StageFailed, "download_failed", now)
		case t.Stage == aimodelruntime.StageSaving:
			t.advance(aimodelruntime.StageFailed, "attachment_failed", now)
		case t.Stage == aimodelruntime.StageSubmitting:
			t.advance(aimodelruntime.StageUnknown, "submit_unknown", now)
		default:
			t.advance(aimodelruntime.StageUnknown, "poll_unknown", now)
		}
		return nil
	})
}

// Called after the Run update has acquired the parent row lock.
func stopVideos(tx *gorm.DB, runID, status string, now time.Time) error {
	var nodes []WorkflowNodeRun
	if err := tx.Select("id", "video_task", "revision").Where("run_id=? AND status=? AND video_task IS NOT NULL", runID, Running).Find(&nodes).Error; err != nil {
		return err
	}
	for i := range nodes {
		n := &nodes[i]
		if status == Cancelled {
			n.VideoTask.advance(aimodelruntime.StageCancelled, "cancelled", now)
		} else {
			n.VideoTask.advance(aimodelruntime.StageUnknown, "interrupted", now)
		}
		if err := n.saveVideo(tx, map[string]any{}); err != nil {
			return err
		}
	}
	return nil
}
