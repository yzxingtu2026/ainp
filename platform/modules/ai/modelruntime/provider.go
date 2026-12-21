package modelruntime

import (
	"context"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
)

func (s *Service) providerProtocols(values []string) ([]string, error) {
	seen := make(map[string]bool)
	var protocols []string
	for _, value := range values {
		protocol := strings.TrimSpace(value)
		if _, ok := s.types.Get(protocol); !ok {
			return nil, errs.ValidationKey("ai.provider.invalid_protocols", "select registered provider protocols")
		}
		if !seen[protocol] {
			seen[protocol] = true
			protocols = append(protocols, protocol)
		}
	}
	if len(protocols) == 0 {
		return nil, errs.ValidationKey("ai.provider.invalid_protocols", "select registered provider protocols")
	}
	return protocols, nil
}

func (s *Service) providerConfig(protocols []string, config map[string]any) error {
	fields := map[string]aimodel.ConfigField{}
	for _, protocol := range protocols {
		pt, _ := s.types.Get(protocol)
		for _, field := range pt.ConfigSchema {
			fields[field.Key] = field
		}
	}
	for key := range config {
		if _, ok := fields[key]; !ok {
			return errs.ValidationKey("ai.provider.invalid_config", "invalid configuration for selected protocols")
		}
	}
	for key, field := range fields {
		if _, ok := config[key]; field.Required && !ok {
			return errs.ValidationKey("ai.provider.invalid_config", "invalid configuration for selected protocols")
		}
	}
	return nil
}

func (s *Service) DeleteProvider(ctx context.Context, r IDRequest) (any, error) {
	err := s.withProviders(ctx, []string{r.ID}, func(scoped *Service, providers map[string]Provider) error {
		if providers[r.ID].Status != "disabled" {
			return errs.NewKey(errs.CodeConflict, "ai.provider.disable_first", "disable the provider before deleting it")
		}
		var count int64
		if err := scoped.db.WithContext(ctx).Model(&Deployment{}).Where("provider_id=?", r.ID).Count(&count).Error; err != nil {
			return dbError(err, "check provider deployments")
		}
		if count > 0 {
			return errs.NewKey(errs.CodeConflict, "ai.provider.clear_deployments", "remove all deployments before deleting the provider")
		}
		res := scoped.db.WithContext(ctx).Where("id=? AND status=?", r.ID, "disabled").Delete(&Provider{})
		if res.Error != nil {
			return dbError(res.Error, "delete provider")
		}
		if res.RowsAffected == 0 {
			return errs.New(errs.CodeNotFound, "provider not found")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	auth.MustFromContext(ctx).SetAuditResource("ai_provider", r.ID)
	return map[string]any{"deleted": true}, nil
}
