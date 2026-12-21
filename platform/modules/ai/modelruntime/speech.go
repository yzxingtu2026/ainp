package modelruntime

import (
	"context"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
)

func (s *InvocationService) GenerateSpeech(ctx context.Context, req aimodelruntime.SpeechGenerateRequest) (*aimodelruntime.SpeechGenerateResponse, error) {
	model, err := s.resolveAudio(ctx, req.ModelAlias, req.Text, req.Target, aimodel.SpeechRequirements())
	if err != nil {
		return nil, err
	}
	adapter, ok := s.speechAdapters.Get(model.Protocol)
	if !ok {
		return nil, unsupportedAudioProtocol()
	}
	return s.invokeAudio(ctx, model, req.ModelAlias, req.Metadata, req.TimeoutMS, func(runCtx context.Context) (*aimodelruntime.AudioGenerateResponse, error) {
		return adapter.Generate(runCtx, aimodelruntime.SpeechAdapterRequest{Request: req, Model: model})
	})
}
