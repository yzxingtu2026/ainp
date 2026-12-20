package memory

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aiagentruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
)

type dreamPayload struct {
	UserID  string `json:"user_id"`
	Trigger string `json:"trigger"`
}

func (s *MemoryConsolidationService) enqueue(ctx context.Context, q job.Enqueuer, env outbox.Envelope) error {
	if env.ActorID == "" || env.TenantID == "" || env.Realm != auth.RealmTenant {
		return nil
	}
	ctx = auth.WithContext(ctx, &auth.Context{TenantID: env.TenantID, Realm: env.Realm, PrincipalID: env.ActorID, Authenticated: true, RequestID: env.CorrelationID, Client: "outbox"})
	var p struct {
		UserID string `json:"user_id"`
		ItemID string `json:"item_id"`
		Status string `json:"status"`
	}
	if json.Unmarshal(env.Payload, &p) != nil {
		return nil
	}
	if env.EventType == aiagentruntime.EventRunTerminal {
		// Immediate writes may have been evaluated while the Run was still
		// running. Wake their space again once the result is committed. A
		// completed task with tool activity also wakes consolidation so its
		// full trajectory can be judged even without an extracted fact.
		if p.Status != "completed" {
			return nil
		}
		var count int64
		if err := s.db.WithContext(ctx).Model(&MemoryEvidence{}).Where("user_id=? AND run_id=? AND revoked_at IS NULL", env.ActorID, env.AggregateID).Count(&count).Error; err != nil || count == 0 {
			if err != nil {
				return err
			}
			tdb, err := s.db.Tenant(ctx)
			if err != nil {
				return err
			}
			rows, err := tenantdata.TenantRaw[struct{ Count int64 }](tdb, `SELECT count(*) AS count FROM ai_tool_invocations WHERE tenant_id=? AND agent_run_id=? AND principal_id=?`, env.AggregateID, env.ActorID)
			if err != nil || len(rows) != 1 || rows[0].Count == 0 {
				return err
			}
		}
	} else if p.UserID != env.ActorID {
		return nil
	}
	now := time.Now().In(time.FixedZone("UTC+8", 8*60*60))
	enqueue := func(trigger, key string, delay time.Duration) error {
		_, err := q.Enqueue(ctx, job.EnqueueInput{Type: MemoryConsolidationJobType, IdempotencyKey: "dream:" + key, CausationID: env.ID, ProcessIn: delay, Payload: dreamPayload{UserID: env.ActorID, Trigger: trigger}})
		return err
	}
	if p.ItemID != "" {
		var item MemoryItem
		res := s.db.WithContext(ctx).Where("user_id=? AND id=?", env.ActorID, p.ItemID).Limit(1).Find(&item)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 0 {
			for i, at := range []*time.Time{item.ExpiresAt, item.ValidTo, item.ValidFrom} {
				if at != nil && at.After(now) {
					if err := enqueue("boundary", env.ID+":"+[]string{"expiry", "end", "start"}[i], at.Sub(now)+time.Second); err != nil {
						return err
					}
				}
			}
			if item.Status == aimemory.StatusObserving {
				return nil
			}
		}
	}
	if err := enqueue("threshold", env.ID+":threshold", 0); err != nil {
		return err
	}
	if err := enqueue("idle", env.ID+":idle", dreamIdle+time.Second); err != nil {
		return err
	}
	// One durable low-traffic wake-up per account/day. Each stream keeps its
	// own acknowledged source hashes, including on redelivery after a crash.
	next := time.Date(now.Year(), now.Month(), now.Day(), 2, 0, 0, 0, now.Location())
	if !now.Before(next) {
		next = next.AddDate(0, 0, 1)
	}
	return enqueue(dreamDeep, aimemory.ContentHash(env.TenantID+"\x00"+env.ActorID)+":"+next.Format("20060102"), next.Sub(now))
}

func (s *MemoryConsolidationService) handle(ctx context.Context, payload json.RawMessage, reporter job.Reporter) error {
	var p dreamPayload
	if json.Unmarshal(payload, &p) != nil || p.UserID == "" {
		return job.Permanent(aimemory.ErrInvalidMemory)
	}
	switch p.Trigger {
	case "", "threshold", "idle", "boundary", dreamDeep:
	default:
		return job.Permanent(aimemory.ErrInvalidMemory)
	}
	if err := s.consolidate(ctx, p.UserID, p.Trigger); err != nil {
		if errors.Is(err, aimemory.ErrUnauthorized) {
			return nil
		}
		if ctx.Err() != nil {
			return job.Retryable(ctx.Err())
		}
		category := "dream_processing"
		switch {
		case errors.Is(err, aimemory.ErrLeaseUnavailable):
			category = "dream_busy"
		case errors.Is(err, aimemory.ErrRevisionConflict):
			category = "dream_changed"
		case errors.Is(err, errInvalidPlan):
			// Temperature 0 with an unchanged batch reproduces the same invalid
			// plan on every attempt; retrying in-job only burns tokens. The next
			// scheduled wake (event-driven or daily deep) retries fresh.
			return job.ClassifiedPermanent("dream_invalid_plan", "consolidation", "memory dream did not commit: "+err.Error(), err)
		}
		return job.ClassifiedRetryable(category, "consolidation", "memory dream did not commit", nil)
	}
	return reporter.SetResultRef(ctx, "ai_memory_consolidation:"+p.UserID)
}
