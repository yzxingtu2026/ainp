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
)

// ImageRuntime wraps InvocationService because its chat Generate method has a
// different request and response contract.
type ImageRuntime struct{ Invocations *InvocationService }

var _ aimodelruntime.ImageRuntime = ImageRuntime{}

func (r ImageRuntime) Generate(ctx context.Context, req aimodelruntime.ImageGenerateRequest) (*aimodelruntime.ImageGenerateResponse, error) {
	return r.Invocations.GenerateImage(ctx, req)
}

func (s *InvocationService) GenerateImage(ctx context.Context, req aimodelruntime.ImageGenerateRequest) (*aimodelruntime.ImageGenerateResponse, error) {
	req.Normalize()
	if err := req.Validate(ctx); err != nil {
		return nil, err
	}
	if s.imageAdapters == nil {
		return nil, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorCapabilityNotSupported, Stage: "resolve", Message: "image adapter registry is not configured"}
	}
	resolved, err := s.resolver.Resolve(ctx, req.ModelAlias, aimodel.ImageRequirements(len(req.References) > 0))
	if err != nil {
		category := aimodelruntime.ErrorInvalidRequest
		if appErr, ok := errs.AsAppError(err); ok && appErr.Code == errs.CodeValidation {
			category = aimodelruntime.ErrorCapabilityNotSupported
		}
		return nil, &aimodelruntime.RuntimeError{Category: category, Stage: "resolve", Message: "image model configuration is unavailable", Cause: err}
	}
	if err := req.Target.Check(resolved); err != nil {
		return nil, err
	}
	if resolved.Limits.MaxInputImages > 0 && int64(len(req.References)) > resolved.Limits.MaxInputImages {
		return nil, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorInputTooLarge, Stage: "resolve", Message: "reference count exceeds deployment max_input_images"}
	}
	if resolved.Protocol != aimodel.ProtocolOpenRouterImage && len(req.References) > 4 {
		return nil, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorInputTooLarge, Stage: "resolve", Message: "reference count exceeds protocol limit of 4"}
	}
	if resolved.Protocol != aimodel.ProtocolOpenRouterImage && req.N > 4 {
		return nil, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorCapabilityNotSupported, Stage: "resolve", Message: "image count exceeds protocol limit of 4"}
	}
	adapter, ok := s.imageAdapters.Get(resolved.Protocol)
	if !ok {
		return nil, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorModelProtocolUnsupported, Stage: "resolve", Message: "image provider protocol is not supported"}
	}
	ac := auth.MustFromContext(ctx)
	if !ac.Authenticated || ac.TenantID == "" || ac.PrincipalID == "" {
		return nil, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorPermissionDenied, Stage: "resolve", Message: "authenticated tenant context is required"}
	}
	modalities := []aimodel.Modality{aimodel.ModalityText}
	if len(req.References) > 0 {
		modalities = append(modalities, aimodel.ModalityImage)
	}
	modalitiesJSON, _ := json.Marshal(modalities)
	var imageBytes int64
	for _, ref := range req.References {
		imageBytes += int64(len(ref.Data)) + int64(len(ref.DataURL))*3/4
	}
	row := &ModelInvocation{ID: uuid.NewString(), TenantID: ac.TenantID, UserID: ac.PrincipalID, SessionID: ac.SessionID, ModelAlias: req.ModelAlias, ProviderID: resolved.ProviderID, DeploymentID: resolved.DeploymentID, RemoteModelID: resolved.RemoteModelID, Mode: "image", Status: "running", StartedAt: time.Now().UTC(), RequestID: ac.RequestID, TraceID: ac.TraceID, InputModalitiesJSON: modalitiesJSON, InputAttachmentCount: len(req.References), InputAttachmentBytes: imageBytes}
	if v := strings.TrimSpace(req.Metadata["agent_id"]); v != "" {
		row.AgentID = &v
	}
	if v := strings.TrimSpace(req.Metadata["agent_run_id"]); v != "" {
		row.AgentRunID = &v
	}
	if err := s.db.WithContext(ctx).Create(row).Error; err != nil {
		return nil, err
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(req.TimeoutMS)*time.Millisecond)
	response, callErr := adapter.Generate(runCtx, aimodelruntime.ImageAdapterRequest{Request: req, Model: resolved})
	cancel()
	if callErr == nil && (response == nil || len(response.Images) != req.N) {
		callErr = &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorResponseMismatch, Stage: "response", Message: "image response count mismatch"}
	}
	finishCtx, finishCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer finishCancel()
	if callErr != nil {
		finishErr := s.finishWithSummary(finishCtx, row, nil, aimodelruntime.FinishError, runtimeErrorCategory(callErr), "", runtimeErrorSummary(callErr))
		return nil, errors.Join(callErr, finishErr)
	}
	if err := s.finish(finishCtx, row, &response.Usage, aimodelruntime.FinishCompleted, "", response.ProviderRequestID); err != nil {
		return nil, err
	}
	response.InvocationID = row.ID
	return response, nil
}
