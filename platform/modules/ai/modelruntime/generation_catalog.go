package modelruntime

import (
	"context"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
)

// GenerationModels loads the tenant catalog in batches. Reuse Resolve's checks
// once per deployment without returning provider or deployment details.
func (s *Service) GenerationModels(ctx context.Context) ([]aimodelruntime.GenerationModel, error) {
	tid, err := tenant(ctx)
	if err != nil {
		return nil, err
	}
	db := s.db.WithContext(ctx)
	var deployments []Deployment
	if err := db.Where("status=? AND model_type IN ?", enabled, []aimodel.ModelType{aimodel.ModelTypeImage, aimodel.ModelTypeVideo}).Find(&deployments).Error; err != nil {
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
	models := map[string]aimodelruntime.GenerationModel{}
	for _, d := range deployments {
		p, ok := byID[d.ProviderID]
		if !ok {
			continue
		}
		req := aimodel.ImageRequirements(false)
		if d.ModelType == string(aimodel.ModelTypeVideo) {
			req = aimodel.VideoRequirements(false)
		}
		resolved, err := s.resolveDeployment(ctx, tid, d, p, req)
		if err != nil {
			continue
		}
		model, _, err := aimodelruntime.ProjectGeneration(resolved)
		if err != nil {
			continue
		}
		model.DisplayName = d.DisplayName
		models[d.ID] = model
	}
	var aliases []Alias
	if err := db.Order("code").Find(&aliases).Error; err != nil {
		return nil, err
	}
	out := []aimodelruntime.GenerationModel{}
	for _, a := range aliases {
		if m, ok := models[a.DeploymentID]; ok {
			m.Alias = a.Code
			out = append(out, m)
		}
	}
	return out, nil
}
