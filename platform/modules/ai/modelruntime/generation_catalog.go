package modelruntime

import (
	"context"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
)

// GenerationModels loads the tenant catalog in batches. Reuse Resolve's checks
// once per deployment without returning provider or deployment details.
func (s *Service) GenerationModels(ctx context.Context) ([]aimodelruntime.GenerationModel, error) {
	return modelCatalog(ctx, s, []aimodel.ModelType{aimodel.ModelTypeImage, aimodel.ModelTypeVideo, aimodel.ModelTypeSpeech, aimodel.ModelTypeAudio}, func(d Deployment, p Provider, tid string) (aimodelruntime.GenerationModel, bool) {
		req := aimodel.ImageRequirements(false)
		switch aimodel.ModelType(d.ModelType) {
		case aimodel.ModelTypeSpeech:
			req = aimodel.SpeechRequirements()
		case aimodel.ModelTypeAudio:
			req = aimodel.AudioRequirements()
		case aimodel.ModelTypeVideo:
			req = aimodel.VideoRequirements(false)
		}
		resolved, err := s.resolveDeployment(ctx, tid, d, p, req)
		if err != nil {
			return aimodelruntime.GenerationModel{}, false
		}
		model, _, err := aimodelruntime.ProjectGeneration(resolved)
		model.DisplayName = d.DisplayName
		return model, err == nil
	}, func(m *aimodelruntime.GenerationModel, code string) { m.Alias = code })
}

func (s *Service) WorkflowChatModels(ctx context.Context) ([]aimodelruntime.ChatModelOption, error) {
	return modelCatalog(ctx, s, []aimodel.ModelType{aimodel.ModelTypeChat}, func(d Deployment, p Provider, tid string) (aimodelruntime.ChatModelOption, bool) {
		resolved, err := s.resolveDeployment(ctx, tid, d, p, aimodelruntime.ChatRequirements())
		if err != nil {
			return aimodelruntime.ChatModelOption{}, false
		}
		model, err := aimodelruntime.ProjectChat(resolved)
		model.DisplayName = d.DisplayName
		return model, err == nil
	}, func(m *aimodelruntime.ChatModelOption, code string) { m.Alias = code })
}

func modelCatalog[T any](ctx context.Context, s *Service, kinds []aimodel.ModelType, project func(Deployment, Provider, string) (T, bool), setAlias func(*T, string)) ([]T, error) {
	tid, err := tenant(ctx)
	if err != nil {
		return nil, err
	}
	db := s.db.WithContext(ctx)
	var deployments []Deployment
	if err := db.Where("status=? AND model_type IN ?", enabled, kinds).Find(&deployments).Error; err != nil {
		return nil, err
	}
	var providers []Provider
	if err := db.Where("status=?", enabled).Find(&providers).Error; err != nil {
		return nil, err
	}
	byID := map[string]Provider{}
	for _, p := range providers {
		byID[p.ID] = p
	}
	models := map[string]T{}
	for _, d := range deployments {
		p, ok := byID[d.ProviderID]
		if !ok {
			continue
		}
		if model, ok := project(d, p, tid); ok {
			models[d.ID] = model
		}
	}
	var aliases []Alias
	if err := db.Order("code").Find(&aliases).Error; err != nil {
		return nil, err
	}
	out := []T{}
	for _, a := range aliases {
		if m, ok := models[a.DeploymentID]; ok {
			setAlias(&m, a.Code)
			out = append(out, m)
		}
	}
	return out, nil
}
