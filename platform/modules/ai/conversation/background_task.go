package conversation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/logging"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/tooling"
	"gorm.io/gorm"
)

const (
	TaskKindExecuted             = "executed"
	TaskDeliveryWait             = "wait"
	TaskDeliveryDetached         = "detached"
	TaskQueued                   = "queued"
	TaskRunning                  = "running"
	TaskCompleted                = "completed"
	TaskFailed                   = "failed"
	TaskCancelled                = "cancelled"
	TaskTimedOut                 = "timed_out"
	backgroundTaskRequestedEvent = "ai.background_task.requested.v1"
)

// TaskExecutor is registered at startup in both API and worker processes.
type TaskExecutor = job.TaskExecutor

// ValidateConversationImageReference limits image generation inputs to media
// already present in the current conversation's canonical messages.
func (s *AgentRuntimeService) ValidateConversationImageReference(ctx context.Context, scopeID, attachmentID, revision string) bool {
	return s.conversationAttachment(ctx, scopeID, attachmentID, revision, true)
}

func (s *AgentRuntimeService) ValidateConversationAttachment(ctx context.Context, scopeID, attachmentID, revision string) bool {
	return s.conversationAttachment(ctx, scopeID, attachmentID, revision, false)
}
func (s *AgentRuntimeService) conversationAttachment(ctx context.Context, scopeID, attachmentID, revision string, imageOnly bool) bool {
	ac := action.NormalizeActor(auth.MustFromContext(ctx))
	if scopeID == "" || attachmentID == "" || revision == "" || !ac.Authenticated {
		return false
	}
	var scope tooling.ToolScope
	if s.db.WithContext(ctx).Where("id=? AND principal_id=?", scopeID, ac.PrincipalID).First(&scope).Error != nil || scope.ConversationID == nil || scope.AgentRunID == nil {
		return false
	}
	var messages []ConversationMessage
	if s.db.WithContext(ctx).Where("conversation_id=?", *scope.ConversationID).Select("content").Find(&messages).Error != nil {
		return false
	}
	for _, message := range messages {
		var parts []aimodelruntime.ContentPart
		if json.Unmarshal(message.Content, &parts) != nil {
			return false
		}
		for _, part := range parts {
			if (part.Type == aimodelruntime.PartInputImage || part.Type == aimodelruntime.PartOutputImage) && part.ImageAttachmentID == attachmentID && part.AttachmentRevision == revision {
				return true
			}
			if !imageOnly && part.AttachmentRevision == revision && ((part.Type == aimodelruntime.PartOutputAudio && part.AudioAttachmentID == attachmentID) || (part.Type == aimodelruntime.PartOutputVideo && part.VideoAttachmentID == attachmentID) || (part.Type == aimodelruntime.PartInputFile && part.FileAttachmentID == attachmentID)) {
				return true
			}
			if id, rev, ok := extractPageCaptureImagePart(part); ok && id == attachmentID && rev == revision {
				return true
			}
		}
	}
	return false
}

// RegisterLocalTaskExecutor binds an executor to one API/worker app instance.
func (s *AgentRuntimeService) RegisterLocalTaskExecutor(taskType string, executor TaskExecutor) error {
	if strings.TrimSpace(taskType) == "" || len(taskType) > 128 || executor == nil {
		return fmt.Errorf("invalid background task executor")
	}
	s.taskExecutorsMu.Lock()
	defer s.taskExecutorsMu.Unlock()
	if s.localTaskExecutors == nil {
		s.localTaskExecutors = make(map[string]TaskExecutor)
	}
	if s.localTaskExecutors[taskType] != nil {
		return fmt.Errorf("duplicate background task executor %s", taskType)
	}
	s.localTaskExecutors[taskType] = executor
	return nil
}

func (s *AgentRuntimeService) taskExecutor(taskType string) TaskExecutor {
	s.taskExecutorsMu.RLock()
	executor := s.localTaskExecutors[taskType]
	s.taskExecutorsMu.RUnlock()
	if executor != nil {
		return executor
	}
	return lookupTaskExecutor(taskType)
}

// PersistBackgroundTaskResult stores a full bounded tool result on the leased
// task row so the wait wake path can deliver more than the 255-byte summary.
func (s *AgentRuntimeService) PersistBackgroundTaskResult(ctx context.Context, taskID string, result *aitool.Result) error {
	if strings.TrimSpace(taskID) == "" || result == nil {
		return errs.Validation("invalid background task result")
	}
	encoded, err := json.Marshal(result)
	if err != nil || len(encoded) > 64*1024 {
		return errs.Validation("invalid background task result")
	}
	res := s.db.WithContext(ctx).Model(&BackgroundTask{}).Where("id=? AND status=?", taskID, TaskRunning).Update("result_json", encoded)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != 1 {
		return errs.New(errs.CodeConflict, "background task is no longer running")
	}
	return nil
}

type BackgroundTaskStart struct {
	TaskType                                        string
	Payload                                         json.RawMessage
	DeliveryMode                                    string
	ConversationID, RunID, InvocationID, ToolCallID string
	Deadline                                        time.Time
}

type BackgroundTaskListRequest struct {
	ConversationID string `json:"conversation_id,omitempty" validate:"omitempty"`
	Status         string `json:"status,omitempty" validate:"omitempty"`
	Limit          int    `json:"limit,omitempty" validate:"omitempty,min=1,max=100"`
}

type BackgroundTaskIDRequest struct {
	ID string `json:"id" validate:"required"`
}

var taskExecutors = struct {
	sync.RWMutex
	items map[string]TaskExecutor
}{items: make(map[string]TaskExecutor)}

// RegisterTaskExecutor provides a bounded extension point for executed tasks.
// No request may select an arbitrary Job Type or function.
func RegisterTaskExecutor(taskType string, executor TaskExecutor) error {
	if strings.TrimSpace(taskType) == "" || len(taskType) > 128 || executor == nil {
		return fmt.Errorf("invalid background task executor")
	}
	taskExecutors.Lock()
	defer taskExecutors.Unlock()
	if taskExecutors.items[taskType] != nil {
		return fmt.Errorf("duplicate background task executor %s", taskType)
	}
	taskExecutors.items[taskType] = executor
	return nil
}

func lookupTaskExecutor(taskType string) TaskExecutor {
	taskExecutors.RLock()
	defer taskExecutors.RUnlock()
	return taskExecutors.items[taskType]
}

func validTaskTransition(from, to string) bool {
	switch from {
	case TaskQueued:
		return to == TaskRunning || to == TaskFailed || to == TaskCancelled || to == TaskTimedOut
	case TaskRunning:
		return to == TaskCompleted || to == TaskFailed || to == TaskCancelled || to == TaskTimedOut || to == TaskQueued
	default:
		return false
	}
}

// StartBackgroundTask is called only by a trusted tool executor after it has
// passed ToolService authorization. The task and enqueue intent share a DB tx.
func (s *AgentRuntimeService) StartBackgroundTask(ctx context.Context, input BackgroundTaskStart) (*BackgroundTask, error) {
	return s.startBackgroundTask(ctx, s.db.WithContext(ctx), input)
}

func (s *AgentRuntimeService) startBackgroundTask(ctx context.Context, db *gorm.DB, input BackgroundTaskStart) (*BackgroundTask, error) {
	ac, err := runActor(ctx)
	if err != nil {
		return nil, err
	}
	ac = action.NormalizeActor(ac)
	if s.taskExecutor(input.TaskType) == nil {
		return nil, errs.Validation("unknown background task type")
	}
	if input.DeliveryMode != TaskDeliveryWait && input.DeliveryMode != TaskDeliveryDetached {
		return nil, errs.Validation("invalid task delivery mode")
	}
	if input.DeliveryMode == TaskDeliveryWait && (input.RunID == "" || input.InvocationID == "") {
		return nil, errs.Validation("wait task requires run and invocation")
	}
	if !json.Valid(input.Payload) || len(input.Payload) > 64*1024 {
		return nil, errs.Validation("invalid task payload")
	}
	if s.writer == nil {
		return nil, errs.New(errs.CodeInternal, "background task outbox unavailable")
	}
	now := s.now()
	if !input.Deadline.After(now) || input.Deadline.After(now.Add(24*time.Hour)) {
		return nil, errs.Validation("invalid task deadline")
	}
	row := &BackgroundTask{ID: uuid.NewString(), TenantID: ac.TenantID, PrincipalID: ac.PrincipalID, PrincipalKind: string(ac.Principal.Kind), ClientSurface: ac.ClientSurface, Audience: ac.Audience, SessionID: ac.SessionID, AuthVersion: ac.AuthVersion,
		Kind: TaskKindExecuted, TaskType: input.TaskType, DeliveryMode: input.DeliveryMode, Status: TaskQueued, PayloadJSON: append(json.RawMessage(nil), input.Payload...), ToolCallID: input.ToolCallID, DeadlineAt: input.Deadline, CreatedAt: now, UpdatedAt: now}
	if input.ConversationID != "" {
		row.ConversationID = &input.ConversationID
	}
	if input.RunID != "" {
		row.RunID = &input.RunID
	}
	if input.InvocationID != "" {
		row.InvocationID = &input.InvocationID
	}
	err = db.Transaction(func(tx *gorm.DB) error {
		if row.RunID != nil {
			var run AgentRun
			if err := tx.Where("id=? AND user_id=? AND conversation_id=?", *row.RunID, row.PrincipalID, input.ConversationID).First(&run).Error; err != nil {
				return errs.New(errs.CodeNotFound, "task source run not found")
			}
		}
		if row.InvocationID != nil {
			var inv tooling.ToolInvocation
			if err := tx.Where("id=? AND principal_id=? AND tool_call_id=?", *row.InvocationID, row.PrincipalID, row.ToolCallID).First(&inv).Error; err != nil {
				return errs.New(errs.CodeNotFound, "task source invocation not found")
			}
			if row.RunID != nil && (inv.AgentRunID == nil || *inv.AgentRunID != *row.RunID) {
				return errs.Validation("task invocation run mismatch")
			}
		}
		if row.InvocationID != nil {
			var existing BackgroundTask
			e := tx.Where("invocation_id=?", *row.InvocationID).First(&existing).Error
			if e == nil {
				if existing.TaskType != row.TaskType || existing.DeliveryMode != row.DeliveryMode || !bytes.Equal(existing.PayloadJSON, row.PayloadJSON) {
					return errs.New(errs.CodeIdempotencyConflict, "background task invocation changed")
				}
				*row = existing
				return nil
			}
			if !errors.Is(e, gorm.ErrRecordNotFound) {
				return e
			}
		}
		if e := tx.Create(row).Error; e != nil {
			return e
		}
		_, e := s.writer.Append(ctx, tx, outbox.AppendInput{EventType: backgroundTaskRequestedEvent, AggregateType: "ai_background_task", AggregateID: row.ID, AggregateVersion: 1, Payload: map[string]any{"task_id": row.ID}})
		return e
	})
	if err != nil {
		return nil, err
	}
	return row, nil
}

func (s *AgentRuntimeService) ListBackgroundTasks(ctx context.Context, r BackgroundTaskListRequest) (any, error) {
	ac, err := runActor(ctx)
	if err != nil {
		return nil, err
	}
	limit := r.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 100 {
		return nil, errs.Validation("invalid task list limit")
	}
	q := s.db.WithContext(ctx).Where("principal_id=?", action.NormalizeActor(ac).PrincipalID)
	if r.ConversationID != "" {
		q = q.Where("conversation_id=?", r.ConversationID)
	}
	if r.Status != "" {
		q = q.Where("status=?", r.Status)
	}
	var rows []BackgroundTask
	if err := q.Order("created_at DESC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	if err := s.attachFollowupViews(ctx, rows); err != nil {
		return nil, err
	}
	return rows, nil
}

// attachFollowupViews exposes the wake-up Run so clients can refresh conversation
// messages while a detached terminal task's follow-up is still composing.
func (s *AgentRuntimeService) attachFollowupViews(ctx context.Context, rows []BackgroundTask) error {
	keys := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.DeliveryMode == TaskDeliveryDetached && row.Status != TaskQueued && row.Status != TaskRunning {
			keys = append(keys, "background-task-followup:"+row.ID)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	var runs []AgentRun
	if err := s.db.WithContext(ctx).Where("idempotency_key IN ?", keys).Find(&runs).Error; err != nil {
		return err
	}
	byKey := make(map[string]AgentRun, len(runs))
	for _, run := range runs {
		byKey[run.IdempotencyKey] = run
	}
	for i := range rows {
		if run, ok := byKey["background-task-followup:"+rows[i].ID]; ok {
			rows[i].FollowupRunID = run.ID
			rows[i].FollowupStatus = run.Status
		}
	}
	return nil
}

func (s *AgentRuntimeService) GetBackgroundTask(ctx context.Context, r BackgroundTaskIDRequest) (any, error) {
	ac, err := runActor(ctx)
	if err != nil {
		return nil, err
	}
	var row BackgroundTask
	if err := s.db.WithContext(ctx).Where("id=? AND principal_id=?", r.ID, action.NormalizeActor(ac).PrincipalID).First(&row).Error; err != nil {
		return nil, errs.New(errs.CodeNotFound, "background task not found")
	}
	return row, nil
}

func (s *AgentRuntimeService) CancelBackgroundTask(ctx context.Context, r BackgroundTaskIDRequest) (any, error) {
	ac, err := runActor(ctx)
	if err != nil {
		return nil, err
	}
	var row BackgroundTask
	if err := s.db.WithContext(ctx).Where("id=? AND principal_id=?", r.ID, action.NormalizeActor(ac).PrincipalID).First(&row).Error; err != nil {
		return nil, errs.New(errs.CodeNotFound, "background task not found")
	}
	if row.Status != TaskCancelled && !validTaskTransition(row.Status, TaskCancelled) {
		return nil, errs.New(errs.CodeConflict, "background task is terminal")
	}
	row.LeaseOwner = "" // cancellation wins over any worker lease
	err = s.settleBackgroundTask(ctx, &row, TaskCancelled, "", "Task cancelled", "cancelled")
	if err != nil {
		return nil, err
	}
	ac.SetAuditResource("ai_background_task", row.ID)
	return s.GetBackgroundTask(ctx, r)
}

func taskFailure(err error) (status, category, summary string, retry bool) {
	if err == nil {
		return TaskCompleted, "", "", false
	}
	if errors.Is(err, context.Canceled) || job.IsCancelled(err) {
		return TaskCancelled, "cancelled", "Task cancelled", false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return TaskTimedOut, "timeout", "Task timed out", false
	}
	category, _, summary = job.ErrorFacts(err)
	if category == "" {
		category = "task_failed"
	}
	if summary == "" {
		summary = "Background task failed"
	}
	return TaskFailed, category, summary, job.IsRetryable(err)
}

func (s *AgentRuntimeService) executeBackgroundTask(ctx context.Context, taskID string, reporter job.Reporter) error {
	var task BackgroundTask
	if err := s.db.WithContext(ctx).Where("id=?", taskID).First(&task).Error; err != nil {
		return job.Permanent(err)
	}
	ac := auth.MustFromContext(ctx)
	if task.TenantID != ac.TenantID || task.PrincipalID != ac.PrincipalID {
		return job.Permanent(errors.New("task owner mismatch"))
	}
	if s.authorization == nil {
		return job.Permanent(errors.New("task authorization unavailable"))
	}
	principal := auth.PrincipalRef{Kind: auth.PrincipalKind(task.PrincipalKind), ID: task.PrincipalID}
	if !principal.Valid() {
		return job.Permanent(errors.New("invalid task principal"))
	}
	snapshot, authErr := s.authorization.LoadAuthorization(ctx, auth.AuthorizationRequest{TenantID: task.TenantID, Principal: principal, PrincipalID: task.PrincipalID, SessionID: task.SessionID, Realm: auth.RealmTenant, AuthVersion: task.AuthVersion, Audience: task.Audience, ClientSurface: task.ClientSurface})
	if authErr != nil || snapshot == nil || snapshot.TenantID != task.TenantID || snapshot.PrincipalID != task.PrincipalID || snapshot.AuthVersion != task.AuthVersion {
		if err := s.settleBackgroundTask(ctx, &task, TaskFailed, "", "Task authorization changed", "authorization_changed"); err != nil {
			return job.Retryable(err)
		}
		return job.ClassifiedPermanent("authorization_changed", "authorize", "Task authorization changed", authErr)
	}
	ctx = auth.WithContext(ctx, &auth.Context{TenantID: snapshot.TenantID, Principal: principal, PrincipalID: snapshot.PrincipalID, ClientSurface: snapshot.ClientSurface, Audience: snapshot.Audience, SessionID: snapshot.SessionID, OrgID: snapshot.OrgID, DeptID: snapshot.DeptID, Roles: snapshot.Roles, Permissions: snapshot.Permissions, AuthVersion: snapshot.AuthVersion, Realm: auth.RealmTenant, Authenticated: true, Client: "job"})
	if task.InvocationID != nil {
		auth.MustFromContext(ctx).ToolInvocationID = *task.InvocationID
	}
	if task.RunID != nil {
		auth.MustFromContext(ctx).AgentRunID = *task.RunID
	}
	if task.Kind != TaskKindExecuted {
		if err := s.settleBackgroundTask(ctx, &task, TaskFailed, "", "Unsupported task kind", "unsupported_kind"); err != nil {
			return job.Retryable(err)
		}
		return job.ClassifiedPermanent("unsupported_kind", "execute", "Unsupported task kind", nil)
	}
	executor := s.taskExecutor(task.TaskType)
	if executor == nil {
		if err := s.settleBackgroundTask(ctx, &task, TaskFailed, "", "Task executor unavailable", "executor_unavailable"); err != nil {
			return job.Retryable(err)
		}
		return job.ClassifiedPermanent("executor_unavailable", "execute", "Task executor unavailable", nil)
	}
	if task.Status == TaskCompleted || task.Status == TaskCancelled || task.Status == TaskTimedOut {
		return nil
	}
	if task.Status == TaskFailed {
		return job.Permanent(errors.New("task already failed"))
	}
	if task.Status == TaskRunning && task.LeaseExpiresAt != nil && task.LeaseExpiresAt.After(s.now()) {
		return job.Retryable(errors.New("task lease is active"))
	}
	if task.Attempt >= 3 {
		return s.settleBackgroundTask(ctx, &task, TaskFailed, "", "Task interrupted too many times", "execution_interrupted")
	}
	if !task.DeadlineAt.After(s.now()) {
		return s.settleBackgroundTask(ctx, &task, TaskTimedOut, "", "Task timed out", "timeout")
	}
	now := s.now()
	owner := uuid.NewString()
	leaseExpiresAt := now.Add(20 * time.Second)
	claimed := s.db.WithContext(ctx).Model(&task).Where("id=? AND (status=? OR (status=? AND lease_expires_at<?))", task.ID, TaskQueued, TaskRunning, now).Updates(map[string]any{"status": TaskRunning, "started_at": now, "updated_at": now, "attempt": gorm.Expr("attempt+1"), "lease_owner": owner, "lease_expires_at": leaseExpiresAt})
	if claimed.Error != nil {
		return job.Retryable(claimed.Error)
	}
	if claimed.RowsAffected != 1 {
		return job.Retryable(errors.New("task is already running"))
	}
	task.Status = TaskRunning
	task.Attempt++
	task.LeaseOwner = owner
	workCtx, cancel := context.WithDeadline(ctx, task.DeadlineAt)
	defer cancel()
	// A user cancellation in another process is observed while the executor is
	// running. Executor implementations must also honor ctx.Done().
	stop := make(chan struct{})
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-workCtx.Done():
				return
			case <-ticker.C:
				if s.db.WithContext(ctx).Model(&BackgroundTask{}).Where("id=? AND status=? AND lease_owner=?", task.ID, TaskRunning, owner).Update("lease_expires_at", s.now().Add(20*time.Second)).RowsAffected == 0 {
					cancel()
					return
				}
				var status string
				if s.db.WithContext(ctx).Model(&BackgroundTask{}).Where("id=?", task.ID).Select("status").Scan(&status).Error == nil && status == TaskCancelled {
					cancel()
					return
				}
			}
		}
	}()
	taskCtx := job.WithTaskAttempt(job.WithTaskID(workCtx, task.ID), task.Attempt)
	ref, summary, execErr := executor(taskCtx, task.PayloadJSON, backgroundTaskReporter{service: s, taskID: task.ID, base: reporter})
	close(stop)
	if errors.Is(execErr, job.ErrTaskPending) {
		// Make the next check durable before relinquishing this job. An
		// observation does not consume the interrupted-execution retry budget.
		return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			res := tx.Model(&BackgroundTask{}).Where("id=? AND status=? AND lease_owner=?", task.ID, TaskRunning, owner).Updates(map[string]any{"status": TaskQueued, "attempt": 0, "result_ref": ref, "lease_owner": "", "lease_expires_at": nil, "updated_at": s.now()})
			if res.Error != nil || res.RowsAffected == 0 {
				return res.Error
			}
			_, err := s.writer.Append(ctx, tx, outbox.AppendInput{EventType: backgroundTaskRequestedEvent, AggregateType: "ai_background_task", AggregateID: task.ID, Payload: map[string]any{"task_id": task.ID, "observe": true}})
			return err
		})
	}
	status, category, fallback, retry := taskFailure(execErr)
	if retry && task.Attempt < 3 {
		reset := s.db.WithContext(ctx).Model(&task).Where("id=? AND status=? AND lease_owner=?", task.ID, TaskRunning, owner).Updates(map[string]any{"status": TaskQueued, "error_category": category, "safe_summary": fallback, "updated_at": s.now(), "lease_owner": "", "lease_expires_at": nil})
		if reset.Error != nil {
			return job.Retryable(reset.Error)
		}
		if reset.RowsAffected == 0 {
			return job.Cancelled(errors.New("task was cancelled"))
		}
		return execErr
	}
	if summary == "" {
		summary = fallback
	}
	if len(summary) > 255 {
		summary = summary[:255]
	}
	if len(ref) > 255 {
		if err := s.settleBackgroundTask(ctx, &task, TaskFailed, "", "Task result reference is invalid", "invalid_result"); err != nil {
			return job.Retryable(err)
		}
		return job.ClassifiedPermanent("invalid_result", "result", "Task result reference is invalid", errors.New("task result reference too long"))
	}
	if err := s.settleBackgroundTask(ctx, &task, status, ref, summary, category); err != nil {
		return job.Retryable(err)
	}
	if execErr != nil {
		logging.Warn(ctx, "background task finished with error", "task_id", task.ID, "error_category", category)
	}
	if execErr != nil {
		if status == TaskCancelled {
			return job.Cancelled(execErr)
		}
		return job.ClassifiedPermanent(category, "execute", summary, execErr)
	}
	return nil
}

// ExecuteBackgroundTask is the worker entry point. The JobRun envelope must
// supply the trusted tenant and principal in ctx before calling it.
func (s *AgentRuntimeService) ExecuteBackgroundTask(ctx context.Context, taskID string, reporter job.Reporter) error {
	return s.executeBackgroundTask(ctx, taskID, reporter)
}
