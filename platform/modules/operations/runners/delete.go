package runners

import (
	"context"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/dblock"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	protocol "github.com/yzxingtu2026/ainp/platform/framework/sandboxrunner"
	"gorm.io/gorm"
)

// Delete preserves credentials and job history, but permanently removes the node.
func (s *Service) Delete(ctx context.Context, id string) error {
	return action.AuditedTransaction(ctx, s.db.WithContext(ctx), func(tx *gorm.DB) error {
		var node Runner
		if err := tx.Where("id = ?", id).First(&node).Error; err != nil {
			return lookupError(err)
		}
		// Match withNode's token -> runner lock order. Touch even an already
		// revoked token so every Declare/heartbeat is serialized with deletion.
		now := time.Now().UTC()
		result := tx.Model(&Token{}).Where("id = ?", node.TokenID).
			UpdateColumn("revoked_at", gorm.Expr("COALESCE(revoked_at, ?)", now))
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errs.New(errs.CodeNotFound, "credential not found")
		}
		if err := dblock.LockForTenant(tx, node.TableName(), auth.MustFromContext(ctx).TenantID, id); err != nil {
			return err
		}
		if err := tx.Where("id = ?", id).First(&node).Error; err != nil {
			return lookupError(err)
		}
		if node.RevokedAt == nil && node.LastHeartbeatAt.After(time.Now().Add(-s.ttl)) {
			return errs.NewKey(errs.CodeConflict, "runner.delete_online", "force this runner offline before deleting")
		}
		var active int64
		if err := tx.Model(&Job{}).Where("runner_id = ? AND status IN ?", id, []string{protocol.Queued, protocol.Running}).Count(&active).Error; err != nil {
			return err
		}
		if active != 0 {
			return errs.NewKey(errs.CodeConflict, "runner.delete_active_jobs", "cancel active jobs or wait for them to finish before deleting")
		}
		return tx.Where("id = ?", id).Delete(&Runner{}).Error
	})
}
