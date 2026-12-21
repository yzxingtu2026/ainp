package modelruntime

import (
	"context"
	"errors"
	"sync"

	"github.com/yzxingtu2026/ainp/platform/framework/dblock"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/revision"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"gorm.io/gorm"
)

var modelCatalogRegistration struct {
	sync.Once
	err error
}

func registerModelCatalogTenantModels() error {
	modelCatalogRegistration.Do(func() {
		for _, model := range []any{Provider{}, Deployment{}, Alias{}} {
			if err := tenantdata.DefaultRegistry.Register(model, tenantdata.ModelOptions{Kind: tenantdata.TenantOwned, InjectOnCreate: true, SystemAccess: true}); err != nil {
				modelCatalogRegistration.err = err
				return
			}
		}
	})
	return modelCatalogRegistration.err
}

// withProviders serializes protocol removal and deletion with pins, including
// multi-provider imports. Lock in stable ID order, then read the latest values.
func (s *Service) withProviders(ctx context.Context, ids []string, fn func(*Service, map[string]Provider) error) error {
	tid, err := tenant(ctx)
	if err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := dblock.LockRowsForUpdate(tx, (Provider{}).TableName(), tid, ids); err != nil {
			return dbError(err, "lock providers")
		}
		var rows []Provider
		if err := tx.Select("id", "protocols_json", "status", "revision").Where("id IN ?", ids).Find(&rows).Error; err != nil {
			return dbError(err, "load providers")
		}
		providers := make(map[string]Provider, len(rows))
		for _, p := range rows {
			providers[p.ID] = p
		}
		for _, id := range ids {
			if _, ok := providers[id]; !ok {
				return errs.New(errs.CodeNotFound, "provider not found")
			}
		}
		scoped := *s
		scoped.db = tenantdata.GuardedDB(tx)
		return fn(&scoped, providers)
	})
}

// ProviderID is immutable. Re-read the deployment after acquiring the parent
// lock so status changes and protocol edits validate the same snapshot.
func (s *Service) withDeployment(ctx context.Context, id string, fn func(*Service, Provider, Deployment) error) error {
	var ref Deployment
	if err := s.db.WithContext(ctx).Select("provider_id").Where("id=?", id).First(&ref).Error; err != nil {
		return catalogReadError(err, "deployment")
	}
	return s.withProviders(ctx, []string{ref.ProviderID}, func(scoped *Service, providers map[string]Provider) error {
		var current Deployment
		if err := scoped.db.WithContext(ctx).Where("id=? AND provider_id=?", id, ref.ProviderID).First(&current).Error; err != nil {
			return catalogReadError(err, "deployment")
		}
		return fn(scoped, providers[ref.ProviderID], current)
	})
}

func catalogReadError(err error, resource string) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return errs.New(errs.CodeNotFound, resource+" not found")
	}
	return dbError(err, "read "+resource)
}

func updateCatalogRow(db *gorm.DB, id string, expected int64, updates map[string]any, resource string) error {
	updates["revision"] = gorm.Expr("revision + 1")
	res := db.Where("id=?", id).Scopes(revision.WithExpectedRevision(expected)).Updates(updates)
	if err := revision.CheckUpdateResult(res); err != nil {
		if errors.Is(err, revision.ErrRevisionConflict) {
			return errs.New(errs.CodeRevisionConflict, "catalog revision conflict")
		}
		return dbError(err, "update "+resource)
	}
	return nil
}
