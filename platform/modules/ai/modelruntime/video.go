package modelruntime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"gorm.io/gorm"
)

type VideoRuntime struct{ Invocations *InvocationService }

var _ aimodelruntime.VideoRuntime = VideoRuntime{}
var _ aimodelruntime.VideoTaskAborter = VideoRuntime{}

func (r VideoRuntime) Submit(ctx context.Context, req aimodelruntime.VideoGenerateRequest) (aimodelruntime.VideoTaskHandle, error) {
	return r.Invocations.SubmitVideo(ctx, req)
}
func (r VideoRuntime) Poll(ctx context.Context, handle aimodelruntime.VideoTaskHandle) (aimodelruntime.VideoTaskStatus, error) {
	return r.Invocations.PollVideo(ctx, handle)
}
func (r VideoRuntime) Fetch(ctx context.Context, handle aimodelruntime.VideoTaskHandle) (*aimodelruntime.VideoGenerateResponse, error) {
	return r.Invocations.FetchVideo(ctx, handle)
}
func (r VideoRuntime) Abort(ctx context.Context, handle aimodelruntime.VideoTaskHandle, reason error) error {
	_, _, row, err := r.Invocations.videoHandle(ctx, handle)
	if err != nil {
		return err
	}
	if row.Status != "running" {
		return nil
	}
	return r.Invocations.finishVideoError(ctx, row, reason)
}

func videoResolveError(err error) error {
	category := aimodelruntime.ErrorInvalidRequest
	if appErr, ok := errs.AsAppError(err); ok && appErr.Code == errs.CodeValidation {
		category = aimodelruntime.ErrorCapabilityNotSupported
	}
	return &aimodelruntime.RuntimeError{Category: category, Stage: "resolve", Message: "video model configuration is unavailable", Cause: err}
}

func (s *InvocationService) SubmitVideo(ctx context.Context, req aimodelruntime.VideoGenerateRequest) (aimodelruntime.VideoTaskHandle, error) {
	if err := req.Validate(); err != nil {
		return aimodelruntime.VideoTaskHandle{}, err
	}
	if s.videoAdapters == nil {
		return aimodelruntime.VideoTaskHandle{}, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorModelProtocolUnsupported, Stage: "resolve", Message: "video adapter registry is not configured"}
	}
	resolved, err := s.resolver.Resolve(ctx, req.ModelAlias, aimodel.VideoRequirements(len(req.References) > 0))
	if err != nil {
		return aimodelruntime.VideoTaskHandle{}, videoResolveError(err)
	}
	adapter, ok := s.videoAdapters.Get(resolved.Protocol)
	if !ok {
		return aimodelruntime.VideoTaskHandle{}, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorModelProtocolUnsupported, Stage: "resolve", Message: "video provider protocol is not supported"}
	}
	if err := req.Target.Check(resolved); err != nil {
		return aimodelruntime.VideoTaskHandle{}, err
	}
	if resolved.Limits.MaxInputImages > 0 && int64(len(req.References)) > resolved.Limits.MaxInputImages {
		return aimodelruntime.VideoTaskHandle{}, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorInputTooLarge, Stage: "resolve", Message: "reference count exceeds deployment max_input_images"}
	}
	req, err = aimodelruntime.PrepareVideoIntent(req, resolved)
	if err != nil {
		return aimodelruntime.VideoTaskHandle{}, err
	}
	ac, ok := auth.FromContext(ctx)
	if !ok || !ac.Authenticated || ac.TenantID == "" || ac.PrincipalID == "" {
		return aimodelruntime.VideoTaskHandle{}, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorPermissionDenied, Stage: "resolve", Message: "authenticated tenant context is required"}
	}
	modalities := []aimodel.Modality{aimodel.ModalityText}
	var imageBytes int64
	if len(req.References) > 0 {
		modalities = append(modalities, aimodel.ModalityImage)
		for _, ref := range req.References {
			imageBytes += int64(len(ref.Data))
		}
	}
	modalitiesJSON, _ := json.Marshal(modalities)
	row := &ModelInvocation{ID: uuid.NewString(), TenantID: ac.TenantID, UserID: ac.PrincipalID, SessionID: ac.SessionID, ModelAlias: req.ModelAlias, ProviderID: resolved.ProviderID, DeploymentID: resolved.DeploymentID, RemoteModelID: resolved.RemoteModelID, Mode: "video", Status: "running", StartedAt: time.Now().UTC(), RequestID: ac.RequestID, TraceID: ac.TraceID, InputModalitiesJSON: modalitiesJSON, InputAttachmentCount: len(req.References), InputAttachmentBytes: imageBytes}
	if v := strings.TrimSpace(req.Metadata["agent_id"]); v != "" {
		row.AgentID = &v
	}
	if v := strings.TrimSpace(req.Metadata["agent_run_id"]); v != "" {
		row.AgentRunID = &v
	}
	if taskID := job.TaskIDFromContext(ctx); taskID != "" {
		// An expired worker lease may resume polling. Never re-submit a paid
		// request whose submission outcome is unknown to the replacement worker.
		row.ID = aimodelruntime.VideoInvocationID(ac.TenantID, taskID)
		var existing ModelInvocation
		err := s.db.WithContext(ctx).Where("id=?", row.ID).First(&existing).Error
		if err == nil {
			if existing.UserID != ac.PrincipalID || existing.Mode != "video" || existing.Status != "running" || existing.ProviderRequestID == "" || existing.ModelAlias != req.ModelAlias || existing.DeploymentID != resolved.DeploymentID || existing.ProviderID != resolved.ProviderID {
				return aimodelruntime.VideoTaskHandle{}, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorInvalidRequest, Stage: "resume", Message: "video submission cannot be replayed"}
			}
			return aimodelruntime.VideoTaskHandle{TaskID: existing.ProviderRequestID, InvocationID: existing.ID, Model: aimodelruntime.ModelSummary{Alias: existing.ModelAlias, DeploymentID: existing.DeploymentID, Protocol: resolved.Protocol, RemoteModelID: existing.RemoteModelID}}, nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return aimodelruntime.VideoTaskHandle{}, err
		}
	}
	if err := s.db.WithContext(ctx).Create(row).Error; err != nil {
		return aimodelruntime.VideoTaskHandle{}, err
	}
	taskID, callErr := adapter.Submit(ctx, aimodelruntime.VideoAdapterRequest{Request: req, Model: resolved})
	if callErr == nil && strings.TrimSpace(taskID) == "" {
		callErr = &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorResponseMismatch, Stage: "submit", Message: "video provider returned an empty task id"}
	}
	if callErr != nil {
		return aimodelruntime.VideoTaskHandle{}, errors.Join(callErr, s.finishVideoError(ctx, row, callErr))
	}
	if err := s.db.WithContext(ctx).Model(row).Update("provider_request_id", taskID).Error; err != nil {
		// The bounded, detached error finalizer gets one chance to preserve
		// the accepted task ID, including when the request context expired.
		row.ProviderRequestID = taskID
		return aimodelruntime.VideoTaskHandle{}, errors.Join(err, s.finishVideoError(ctx, row, err))
	}
	return aimodelruntime.VideoTaskHandle{TaskID: taskID, InvocationID: row.ID, Model: aimodelruntime.ModelSummary{Alias: req.ModelAlias, DeploymentID: resolved.DeploymentID, Protocol: resolved.Protocol, RemoteModelID: resolved.RemoteModelID}}, nil
}

func (s *InvocationService) videoHandle(ctx context.Context, handle aimodelruntime.VideoTaskHandle) (aimodelruntime.VideoAdapter, *aimodel.ResolvedModel, *ModelInvocation, error) {
	ac, ok := auth.FromContext(ctx)
	if !ok || !ac.Authenticated || ac.TenantID == "" || ac.PrincipalID == "" {
		return nil, nil, nil, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorPermissionDenied, Stage: "resolve", Message: "video task requires authenticated tenant context"}
	}
	if handle.TaskID == "" || handle.InvocationID == "" {
		return nil, nil, nil, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorInvalidRequest, Stage: "resolve", Message: "invalid video task handle"}
	}
	var row ModelInvocation
	if err := s.db.WithContext(ctx).Where("id=?", handle.InvocationID).First(&row).Error; err != nil {
		return nil, nil, nil, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorModelNotFound, Stage: "resolve", Message: "video invocation is unavailable"}
	}
	if row.Mode != "video" || row.ModelAlias != handle.Model.Alias || row.ProviderRequestID != handle.TaskID {
		return nil, nil, nil, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorInvalidRequest, Stage: "resolve", Message: "video task handle does not match invocation"}
	}
	resolved, err := s.resolver.Resolve(ctx, row.ModelAlias, aimodel.VideoRequirements(row.InputAttachmentCount > 0))
	if err != nil {
		return nil, nil, nil, videoResolveError(err)
	}
	if resolved.DeploymentID != row.DeploymentID || resolved.ProviderID != row.ProviderID {
		return nil, nil, nil, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorModelNotFound, Stage: "resolve", Message: "video deployment changed while task was running"}
	}
	adapter, found := s.videoAdapters.Get(resolved.Protocol)
	if !found {
		return nil, nil, nil, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorModelProtocolUnsupported, Stage: "resolve", Message: "video provider protocol is not supported"}
	}
	return adapter, resolved, &row, nil
}

func (s *InvocationService) PollVideo(ctx context.Context, handle aimodelruntime.VideoTaskHandle) (aimodelruntime.VideoTaskStatus, error) {
	adapter, resolved, row, err := s.videoHandle(ctx, handle)
	if err != nil {
		return aimodelruntime.VideoTaskStatus{}, err
	}
	if row.Status != "running" {
		return aimodelruntime.VideoTaskStatus{}, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorInvalidRequest, Stage: "poll", Message: "video invocation is already terminal"}
	}
	status, callErr := adapter.Poll(ctx, handle.TaskID, resolved)
	if callErr != nil {
		return aimodelruntime.VideoTaskStatus{}, errors.Join(callErr, s.finishVideoError(ctx, row, callErr))
	}
	switch status.State {
	case aimodelruntime.VideoQueued, aimodelruntime.VideoRunning:
		if status.Failure == nil {
			return status, nil
		}
	case aimodelruntime.VideoSucceeded:
		if status.Failure == nil {
			return status, nil
		}
	case aimodelruntime.VideoFailed:
		if status.Failure == nil {
			status.Failure = &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorProviderUnavailable, Stage: "poll", Message: "video task failed"}
		}
	case aimodelruntime.VideoExpired:
		if status.Failure == nil {
			status.Failure = &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorTimeout, Stage: "poll", Message: "video task expired"}
		}
	case aimodelruntime.VideoCancelled:
		if status.Failure == nil {
			status.Failure = &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorCancelled, Stage: "poll", Message: "视频任务已取消，请重新提交。"}
		}
	default:
		status.Failure = &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorResponseMismatch, Stage: "poll", Message: "unknown video task status"}
	}
	if status.Failure != nil {
		return status, errors.Join(status.Failure, s.finishVideoError(ctx, row, status.Failure))
	}
	return status, nil
}

func (s *InvocationService) FetchVideo(ctx context.Context, handle aimodelruntime.VideoTaskHandle) (*aimodelruntime.VideoGenerateResponse, error) {
	adapter, resolved, row, err := s.videoHandle(ctx, handle)
	if err != nil {
		return nil, err
	}
	if row.Status != "running" {
		return nil, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorInvalidRequest, Stage: "fetch", Message: "video invocation is already terminal"}
	}
	response, callErr := adapter.Fetch(ctx, handle.TaskID, resolved)
	if callErr == nil && (response == nil || len(response.Data) == 0 || !strings.HasPrefix(response.MediaType, "video/") || response.Usage.VideoSeconds != nil && *response.Usage.VideoSeconds < 0) {
		callErr = &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorResponseMismatch, Stage: "fetch", Message: "video response is incomplete"}
	}
	if callErr != nil {
		return nil, errors.Join(callErr, s.finishVideoError(ctx, row, callErr))
	}
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.finish(finishCtx, row, &response.Usage, aimodelruntime.FinishCompleted, "", handle.TaskID); err != nil {
		return nil, err
	}
	response.Model = handle.Model
	response.InvocationID = row.ID
	return response, nil
}

func (s *InvocationService) finishVideoError(ctx context.Context, row *ModelInvocation, callErr error) error {
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return s.finishWithSummary(finishCtx, row, nil, aimodelruntime.FinishError, runtimeErrorCategory(callErr), row.ProviderRequestID, runtimeErrorSummary(callErr))
}
