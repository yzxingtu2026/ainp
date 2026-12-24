package runners

import (
	"context"
	"time"

	protocol "github.com/yzxingtu2026/ainp/platform/framework/sandboxrunner"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
)

type CredentialSummary struct {
	Prefix    string     `json:"prefix"`
	RevokedAt *time.Time `json:"revoked_at"`
}

type JobStats struct {
	Total             int64      `json:"total"`
	SuccessRate       *float64   `json:"success_rate"`
	Failed            int64      `json:"failed"`
	Running           int64      `json:"running"`
	Queued            int64      `json:"queued"`
	AverageDurationMS *float64   `json:"average_duration_ms"`
	LastStartedAt     *time.Time `json:"last_started_at"`
}

type NodeDetail struct {
	Runner
	CurrentProtocolVersion int               `json:"current_protocol_version"`
	Credential             CredentialSummary `json:"credential"`
	Stats                  JobStats          `json:"stats"`
}

func (r *Runner) applyHeartbeatCutoff(cutoff time.Time) {
	if r.RevokedAt != nil || !r.LastHeartbeatAt.After(cutoff) {
		r.Status = protocol.Offline
	}
}

func (s *Service) Node(ctx context.Context, id string) (NodeDetail, error) {
	db, err := s.db.Tenant(ctx)
	if err != nil {
		return NodeDetail{}, err
	}
	nodes, err := tenant.NewTenantRepository[Runner](db)
	if err != nil {
		return NodeDetail{}, err
	}
	node, err := nodes.GetByID(id)
	if err != nil {
		return NodeDetail{}, lookupError(err)
	}
	node.applyHeartbeatCutoff(time.Now().Add(-s.ttl))
	detail := NodeDetail{Runner: node, CurrentProtocolVersion: protocol.ProtocolVersion}
	var token Token
	if err := s.db.WithContext(ctx).Select("prefix", "revoked_at").Where("id = ?", node.TokenID).First(&token).Error; err != nil {
		return NodeDetail{}, lookupError(err)
	}
	detail.Credential = CredentialSummary{Prefix: token.Prefix, RevokedAt: token.RevokedAt}

	// Only completed and failed jobs have a success/failure outcome. Preserve
	// NULL when there is no outcome or no measured execution interval yet.
	stats, err := tenant.TenantRaw[JobStats](db, `
		WITH jobs AS (SELECT status, started_at, finished_at FROM sandbox_jobs WHERE tenant_id = ? AND runner_id = ?)
		SELECT count(*) AS total,
		       100.0 * count(*) FILTER (WHERE status = ?) / NULLIF(count(*) FILTER (WHERE status IN (?, ?)), 0) AS success_rate,
		       count(*) FILTER (WHERE status = ?) AS failed,
		       count(*) FILTER (WHERE status = ?) AS running,
		       count(*) FILTER (WHERE status = ?) AS queued,
		       avg(extract(epoch FROM finished_at - started_at) * 1000) FILTER (WHERE finished_at >= started_at) AS average_duration_ms,
		       max(started_at) AS last_started_at
		FROM jobs`,
		id, protocol.Completed, protocol.Completed, protocol.Failed, protocol.Failed, protocol.Running, protocol.Queued)
	if err != nil {
		return NodeDetail{}, err
	}
	detail.Stats = stats[0]
	return detail, nil
}
