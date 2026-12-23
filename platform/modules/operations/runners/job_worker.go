package runners

import (
	"context"
	"fmt"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	protocol "github.com/yzxingtu2026/ainp/platform/framework/sandboxrunner"
	"github.com/yzxingtu2026/ainp/platform/framework/status"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// SweepJobs runs in ai-worker. Only PostgreSQL facts may restore a tenant scope;
// no tenant ID from an untrusted queue envelope is used here.
func (s *Service) SweepJobs(ctx context.Context) error {
	db, err := s.system(ctx)
	if err != nil {
		return err
	}
	repo, err := tenant.NewSystemRepository[Job](db)
	if err != nil {
		return err
	}
	rows, err := repo.Clauses(clause.Select{Columns: []clause.Column{{Name: "id"}, {Name: "tenant_id"}}}).
		Where("status IN ? OR event_sequence > forwarded_sequence", []string{protocol.Queued, protocol.Running}).Order("created_at, id").Find(nil)
	if err != nil {
		return err
	}
	for _, row := range rows {
		scoped := auth.WithContext(ctx, &auth.Context{Authenticated: true, Realm: auth.RealmTenant, TenantID: row.TenantID, PrincipalID: "system:sandbox-jobs", IsSystemOperator: true, Client: "ai-worker"})
		if err = s.expireJob(scoped, row.ID); err != nil {
			return err
		}
		if err = s.forwardJob(scoped, row.ID); err != nil {
			return err
		}
	}
	return nil
}
func (s *Service) expireJob(ctx context.Context, id string) error {
	sys, err := s.system(ctx)
	if err != nil {
		return err
	}
	tenants, err := tenant.NewSystemRepository[tenant.Tenant](sys)
	if err != nil {
		return err
	}
	owner, err := tenants.GetByID(auth.MustFromContext(ctx).TenantID)
	if err != nil {
		return err
	}

	return s.jobTx(ctx, id, func(tx *gorm.DB, row *Job, now time.Time) error {
		if row.IsTerminal() {
			return nil
		}
		category := ""
		if !row.Deadline.After(now) {
			category = protocol.JobTimeout
		} else if row.Status == protocol.Running && (row.LeaseExpiresAt == nil || !row.LeaseExpiresAt.After(now)) {
			category = protocol.LeaseExpired
		} else {
			// Recheck node and credential in the job transaction, without escaping
			// to the root DB handle while a job row is locked.
			var node Runner
			if err := tx.Where("id = ?", row.RunnerID).First(&node).Error; err != nil {
				return err
			}
			var token Token
			if err := tx.Where("id = ?", node.TokenID).First(&token).Error; err != nil {
				return err
			}

			if owner.Status != status.ActivationEnabled || node.RevokedAt != nil || token.RevokedAt != nil || node.Status != protocol.Online || !node.LastHeartbeatAt.After(now.Add(-s.ttl)) {
				category = protocol.RunnerDisconnected
			}
		}
		if category == "" {
			return nil
		}
		return s.finish(ctx, tx, row, protocol.Failed, category, nil, now)
	})
}
func (s *Service) forwardJob(ctx context.Context, id string) error {
	// Hold the job row while advancing its delivery cursor. The sink deduplicates
	// (job,sequence), covering a worker crash between delivery and cursor commit.
	return s.jobTx(ctx, id, func(tx *gorm.DB, row *Job, _ time.Time) error {
		var events []JobEvent
		if err := tx.Where("job_id = ? AND sequence > ?", id, row.ForwardedSequence).Order("sequence").Limit(128).Find(&events).Error; err != nil {
			return err
		}
		sink := s.events(row.OwnerType)
		if len(events) > 0 && sink == nil {
			return fmt.Errorf("sandbox events unavailable for %s", row.OwnerType)
		}
		for _, event := range events {
			ev := protocol.Event{WorkflowRunID: row.WorkflowRunID, NodeRunID: row.NodeRunID, JobID: id, RunID: row.RunID, InvocationID: row.InvocationID, Sequence: event.Sequence, Stream: event.Stream, Data: event.Data, Status: event.Status, Summary: event.Summary, FailureCategory: event.FailureCategory}
			var err error
			if transactional, ok := sink.(interface {
				DeliverJobEventTx(context.Context, *gorm.DB, protocol.Event) error
			}); ok {
				err = transactional.DeliverJobEventTx(ctx, tx, ev)
			} else {
				err = sink.DeliverJobEvent(ctx, ev)
			}
			if err != nil {
				return err
			}
			row.ForwardedSequence = event.Sequence
		}
		return tx.Model(row).Update("forwarded_sequence", row.ForwardedSequence).Error
	})
}
