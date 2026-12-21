package modelruntime

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
)

func (s *InvocationService) SetAudioAdapters(speech *aimodelruntime.SpeechAdapterRegistry, audio *aimodelruntime.AudioAdapterRegistry, settings *setting.Provider) {
	s.speechAdapters, s.audioAdapters, s.audioSettings = speech, audio, settings
}

func (s *InvocationService) GenerateAudio(ctx context.Context, req aimodelruntime.AudioGenerateRequest) (*aimodelruntime.AudioGenerateResponse, error) {
	model, err := s.resolveAudio(ctx, req.ModelAlias, req.Prompt, req.Target, aimodel.AudioRequirements())
	if err != nil {
		return nil, err
	}
	adapter, ok := s.audioAdapters.Get(model.Protocol)
	if !ok {
		return nil, unsupportedAudioProtocol()
	}
	return s.invokeAudio(ctx, model, req.ModelAlias, req.Metadata, req.TimeoutMS, func(runCtx context.Context) (*aimodelruntime.AudioGenerateResponse, error) {
		return adapter.Generate(runCtx, aimodelruntime.AudioAdapterRequest{Request: req, Model: model})
	})
}

func unsupportedAudioProtocol() error {
	return &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorModelProtocolUnsupported, Stage: "resolve", Message: "音频模型协议不可用。"}
}

func (s *InvocationService) resolveAudio(ctx context.Context, alias, text string, target *aimodelruntime.GenerationTarget, req aimodel.CapabilityRequirements) (*aimodel.ResolvedModel, error) {
	ac := auth.MustFromContext(ctx)
	if !ac.Authenticated || ac.Realm != auth.RealmTenant || ac.TenantID == "" || ac.PrincipalID == "" {
		return nil, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorPermissionDenied, Stage: "resolve", Message: "请使用已认证的租户身份。"}
	}
	if strings.TrimSpace(alias) == "" || strings.TrimSpace(text) == "" {
		return nil, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorInvalidRequest, Stage: "request", Message: "请指定模型别名和生成文本。"}
	}
	m, err := s.resolver.Resolve(ctx, alias, req)
	if err != nil {
		category := aimodelruntime.ErrorInvalidRequest
		if e, ok := errs.AsAppError(err); ok && e.Code == errs.CodeValidation {
			category = aimodelruntime.ErrorCapabilityNotSupported
		}
		return nil, &aimodelruntime.RuntimeError{Category: category, Stage: "resolve", Message: "音频模型配置不可用，请检查模型类型和能力。", Cause: err}
	}
	if m == nil || m.ModelType != req.ModelType || !aimodel.Satisfies(m.Capabilities, req) {
		return nil, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorCapabilityNotSupported, Stage: "resolve", Message: "模型缺少所需的音频生成能力。"}
	}
	if err := target.Check(m); err != nil {
		return nil, err
	}
	return m, nil
}

func (s *InvocationService) invokeAudio(ctx context.Context, m *aimodel.ResolvedModel, alias string, metadata map[string]string, timeoutMS int64, generate func(context.Context) (*aimodelruntime.AudioGenerateResponse, error)) (*aimodelruntime.AudioGenerateResponse, error) {
	ac := auth.MustFromContext(ctx)
	if timeoutMS == 0 {
		timeoutMS = aimodelruntime.AudioTimeoutMS(ctx, s.audioSettings, ac.TenantID)
	}
	if timeoutMS < 1000 || timeoutMS > aimodelruntime.MaxAudioTimeoutSeconds*1000 {
		return nil, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorInvalidRequest, Stage: "request", Message: "音频请求超时须在 1 至 1800 秒之间。"}
	}
	row := &ModelInvocation{
		ID: uuid.NewString(), TenantID: ac.TenantID, UserID: ac.PrincipalID, SessionID: ac.SessionID,
		ModelAlias: alias, ProviderID: m.ProviderID, DeploymentID: m.DeploymentID, RemoteModelID: m.RemoteModelID,
		Mode: string(m.ModelType), Status: "running", StartedAt: time.Now().UTC(), RequestID: ac.RequestID, TraceID: ac.TraceID,
		InputModalitiesJSON: marshal([]aimodel.Modality{aimodel.ModalityText}),
	}
	if id := strings.TrimSpace(metadata["agent_id"]); id != "" {
		row.AgentID = &id
	}
	if id := strings.TrimSpace(ac.AgentRunID); id != "" {
		row.AgentRunID = &id
	} else if id := strings.TrimSpace(metadata["agent_run_id"]); id != "" {
		row.AgentRunID = &id
	}
	if err := s.db.WithContext(ctx).Create(row).Error; err != nil {
		return nil, err
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutMS)*time.Millisecond)
	response, callErr := generate(runCtx)
	cancel()
	finishCtx, finishCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer finishCancel()
	if callErr == nil && (response == nil || len(response.Data) == 0 || !strings.HasPrefix(response.MediaType, "audio/")) {
		callErr = &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorResponseMismatch, Stage: "response", Message: "未返回有效音频。"}
	}
	if callErr != nil {
		var usage *aimodelruntime.Usage
		if response != nil {
			row.ProviderRequestID = response.ProviderRequestID
			usage = &response.Usage
		}
		return nil, errors.Join(callErr, s.finishMediaErrorWithUsage(finishCtx, row, callErr, usage))
	}
	if err := s.finish(finishCtx, row, &response.Usage, aimodelruntime.FinishCompleted, "", response.ProviderRequestID); err != nil {
		return nil, err
	}
	response.InvocationID = row.ID
	return response, nil
}
