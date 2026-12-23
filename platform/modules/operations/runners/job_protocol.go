package runners

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	protocol "github.com/yzxingtu2026/ainp/platform/framework/sandboxrunner"
	"gorm.io/gorm"
)

func (s *Service) withJobNode(ctx context.Context, req protocol.Heartbeat, fn func(*gorm.DB, *Runner, time.Time) error) error {
	return s.withNode(ctx, req.Handshake, func(tx *gorm.DB, b binding, now time.Time) error {
		r := tx.Model(&Runner{}).Where("id = ? AND token_id = ? AND revoked_at IS NULL AND status = ? AND last_heartbeat_at > ?", req.RunnerID, b.TokenID, protocol.Online, now.Add(-s.ttl)).UpdateColumn("capacity", gorm.Expr("capacity"))
		if r.Error != nil {
			return r.Error
		}
		if r.RowsAffected != 1 {
			return unavailable()
		}
		var node Runner
		if err := tx.Where("id = ?", req.RunnerID).First(&node).Error; err != nil {
			return err
		}
		return fn(tx, &node, now)
	})
}
func (s *Service) Poll(ctx context.Context, req protocol.Poll) (protocol.PollResult, error) {
	timeout := time.NewTimer(s.jobs.Config.PollDuration())
	defer timeout.Stop()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		result := protocol.PollResult{JobIDs: []string{}}
		err := s.withJobNode(ctx, req.Heartbeat, func(tx *gorm.DB, node *Runner, now time.Time) error {
			var jobs []Job
			if err := tx.Select("id").Where("runner_id = ? AND status = ? AND deadline > ?", node.ID, protocol.Queued, now).Order("created_at, id").Limit(min(node.Capacity, 100)).Find(&jobs).Error; err != nil {
				return err
			}
			for _, job := range jobs {
				result.JobIDs = append(result.JobIDs, job.ID)
			}
			return nil
		})
		if err != nil || len(result.JobIDs) > 0 {
			return result, err
		}
		select {
		case <-ctx.Done():
			return result, ctx.Err()
		case <-timeout.C:
			return result, nil
		case <-ticker.C:
		}
	}
}
func lockJob(tx *gorm.DB, id string) (*Job, error) {
	r := tx.Model(&Job{}).Where("id = ?", id).UpdateColumn("last_sequence", gorm.Expr("last_sequence"))
	if r.Error != nil {
		return nil, r.Error
	}
	if r.RowsAffected != 1 {
		return nil, jobError(protocol.JobNotFound)
	}
	var row Job
	if err := tx.Omit("stdout_full", "stderr_full").Where("id = ?", id).First(&row).Error; err != nil {
		return nil, err
	}
	return &row, nil
}
func (s *Service) Claim(ctx context.Context, req protocol.Claim) (protocol.ClaimedJob, error) {
	var result protocol.ClaimedJob
	err := s.withJobNode(ctx, req.Heartbeat, func(tx *gorm.DB, node *Runner, now time.Time) error {
		row, err := lockJob(tx, req.JobID)
		if err != nil {
			return err
		}
		if row.RunnerID != node.ID {
			return jobError(protocol.JobNotFound)
		}
		if row.Status != protocol.Queued {
			return jobError(protocol.LeaseConflict)
		}
		if !row.Deadline.After(now) {
			return jobError(protocol.JobTimeout)
		}
		var active int64
		if err = tx.Model(&Job{}).Where("runner_id = ? AND status = ?", node.ID, protocol.Running).Count(&active).Error; err != nil {
			return err
		}
		if active >= int64(node.Capacity) {
			return jobError(protocol.LeaseConflict)
		}
		payload, err := s.payload(ctx, row)
		if err != nil {
			return err
		}
		if payload.UserID == "" || row.TenantID == "" {
			return errs.New(errs.CodeForbidden, "无法确认沙箱作业的工作目录归属")
		}
		if !payload.Scoped {
			payload.Env = map[string]string{}
		}
		row.LeaseID = uuid.NewString()
		row.LeaseOwner = node.ID
		row.Status = protocol.Running
		row.StartedAt = &now
		expires := minTime(now.Add(s.jobs.Config.LeaseDuration()), row.Deadline)
		row.LeaseExpiresAt = &expires
		if err = tx.Model(row).Select("lease_id", "lease_owner", "status", "started_at", "lease_expires_at").Updates(row).Error; err != nil {
			return err
		}
		result = protocol.ClaimedJob{
			JobID: row.ID, LeaseID: row.LeaseID, LeaseExpiresAt: expires, Deadline: row.Deadline,
			TenantID: row.TenantID, UserID: payload.UserID,
			Command: payload.Command, Workdir: payload.Workdir, Env: payload.Env,
		}
		return nil
	})
	return result, err
}
func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
func checkLease(row *Job, req protocol.Lease, now time.Time) error {
	if row.RunnerID != req.RunnerID {
		return jobError(protocol.JobNotFound)
	}
	if row.LeaseID != req.LeaseID || row.LeaseOwner != req.RunnerID {
		return jobError(protocol.LeaseConflict)
	}
	if row.Status != protocol.Running || row.LeaseExpiresAt == nil || !row.LeaseExpiresAt.After(now) {
		return jobError(protocol.LeaseExpired)
	}
	if !row.Deadline.After(now) {
		return jobError(protocol.JobTimeout)
	}
	return nil
}
func (s *Service) Chunk(ctx context.Context, req protocol.Chunk) (protocol.StreamAck, error) {
	var ack protocol.StreamAck
	err := s.withJobNode(ctx, req.Heartbeat, func(tx *gorm.DB, node *Runner, now time.Time) error {
		row, err := lockJob(tx, req.JobID)
		if err != nil {
			return err
		}
		if err = checkLease(row, req.Lease, now); err != nil {
			return err
		}
		if req.Sequence != row.LastSequence+1 {
			return jobError(protocol.InvalidSequence)
		}
		if req.Stream != "stdout" && req.Stream != "stderr" || len(req.Data) > 32768 {
			return jobError(protocol.InvalidSequence)
		}
		if row.OutputBytes+len(req.Data) > maxOutputBytes {
			// Commit the failure before returning the terminal receipt to the runner.
			return s.finish(ctx, tx, row, protocol.Failed, protocol.OutputLimit, nil, now)
		}
		if err = s.acceptOutput(ctx, tx, row, req.Stream, req.Data, false); err != nil {
			return err
		}
		row.LastSequence = req.Sequence
		row.OutputBytes += len(req.Data)
		expires := minTime(now.Add(s.jobs.Config.LeaseDuration()), row.Deadline)
		row.LeaseExpiresAt = &expires
		updates := map[string]any{"last_sequence": req.Sequence, "output_bytes": row.OutputBytes, "lease_expires_at": expires}
		// Append the original frame with the sequence acknowledgement. PostgreSQL
		// keeps NULL for legacy rows, whose earlier frames exist only as events.
		if req.Data != "" {
			if req.Stream == "stdout" {
				updates["stdout_full"] = gorm.Expr("stdout_full || ?::bytea", []byte(req.Data))
			} else {
				updates["stderr_full"] = gorm.Expr("stderr_full || ?::bytea", []byte(req.Data))
			}
		}
		if err = tx.Model(row).Updates(updates).Error; err != nil {
			return err
		}
		ack = protocol.StreamAck{Sequence: req.Sequence, LeaseExpiresAt: expires}
		return nil
	})
	if err == nil && ack.Sequence == 0 {
		return ack, jobError(protocol.OutputLimit)
	}
	return ack, err
}
func (s *Service) Terminal(ctx context.Context, req protocol.Terminal) (protocol.StreamAck, error) {
	var ack protocol.StreamAck
	err := s.withJobNode(ctx, req.Heartbeat, func(tx *gorm.DB, node *Runner, now time.Time) error {
		row, err := lockJob(tx, req.JobID)
		if err != nil {
			return err
		}
		// A lost HTTP response may repeat a terminal frame, never the execution.
		if row.IsTerminal() && row.LeaseID == req.LeaseID && row.LeaseOwner == req.RunnerID && row.LastSequence == req.Sequence && row.ExitCode != nil && *row.ExitCode == req.ExitCode {
			ack.Sequence = req.Sequence
			return nil
		}
		if err = checkLease(row, req.Lease, now); err != nil {
			return err
		}
		if req.Sequence != row.LastSequence+1 {
			return jobError(protocol.InvalidSequence)
		}
		row.LastSequence = req.Sequence
		if err = tx.Model(row).Update("last_sequence", req.Sequence).Error; err != nil {
			return err
		}
		status, category := protocol.Completed, ""
		if req.ExitCode != 0 {
			status, category = protocol.Failed, protocol.ExecutionFailed
		}
		if err = s.finish(ctx, tx, row, status, category, &req.ExitCode, now); err != nil {
			return err
		}
		ack.Sequence = req.Sequence
		return nil
	})
	return ack, err
}
