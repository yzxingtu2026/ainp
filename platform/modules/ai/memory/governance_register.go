package memory

import (
	"context"
	"encoding/json"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aiagentruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
)

type memoryProjectionPayload struct {
	UserID string `json:"user_id"`
}

func RegisterMemoryGovernance(a *app.App, projection *MemoryProjectionService, consolidation *MemoryConsolidationService) error {
	if a.Outbox != nil {
		if err := a.Outbox.RegisterDefinition(outbox.Definition{EventType: MemoryItemChangedEvent, SchemaVersion: 1, Description: "Memory item lifecycle changed"}); err != nil {
			return err
		}
		if err := a.Outbox.RegisterHandler(outbox.HandlerFunc{HandlerName: "ai.enqueue_memory_dream", Types: []string{MemoryItemChangedEvent, aiagentruntime.EventRunTerminal}, Fn: func(ctx context.Context, env outbox.Envelope) error {
			if consolidation == nil || a.Jobs == nil || !a.Jobs.Enabled {
				return nil
			}
			return consolidation.enqueue(ctx, a.Jobs.Enqueuer, env)
		}}); err != nil {
			return err
		}
		if err := a.Outbox.RegisterHandler(outbox.HandlerFunc{HandlerName: "ai.enqueue_memory_projection", Types: []string{MemoryItemChangedEvent, aiagentruntime.EventRunTerminal}, Fn: func(ctx context.Context, env outbox.Envelope) error {
			var p memoryProjectionPayload
			if env.EventType == aiagentruntime.EventRunTerminal {
				// 梦源视图只接纳 run 已 completed 的证据；写入时的重建可能赶在 run 运行中，
				// 终态后补一次重建，纠正/直存的事实才能进入画像。
				var terminal struct {
					Status string `json:"status"`
				}
				if json.Unmarshal(env.Payload, &terminal) != nil || terminal.Status != "completed" || env.ActorID == "" {
					return nil
				}
				p.UserID = env.ActorID
			} else if env.AggregateType == "ai_memory_evidence" || json.Unmarshal(env.Payload, &p) != nil || p.UserID == "" {
				return nil
			}
			if a.Jobs == nil || !a.Jobs.Enabled {
				return nil
			}
			ctx = auth.WithContext(ctx, &auth.Context{TenantID: env.TenantID, Realm: auth.NormalizeRealm(auth.Realm(env.Realm)), PrincipalID: env.ActorID, RequestID: env.CorrelationID, Authenticated: true, Client: "outbox"})
			if _, err := a.Jobs.Enqueuer.Enqueue(ctx, job.EnqueueInput{Type: MemoryProjectionJobType, IdempotencyKey: env.ID + ":" + MemoryProjectionJobType, CausationID: env.ID, Payload: p}); err != nil {
				return err
			}
			return nil
		}}); err != nil {
			return err
		}
	}
	if a.Jobs != nil {
		if err := a.Jobs.Register(job.Definition{Type: MemoryProjectionJobType, SchemaVersion: 1, Queue: job.QueueAI, MaxAttempts: 5, Timeout: 2 * time.Minute, Description: "Rebuild memory day and current profile projections"}, job.HandlerFunc{JobType: MemoryProjectionJobType, Fn: func(ctx context.Context, env job.Envelope, payload json.RawMessage, reporter job.Reporter) error {
			var p memoryProjectionPayload
			if err := json.Unmarshal(payload, &p); err != nil {
				return job.Permanent(err)
			}
			if err := projection.Rebuild(ctx, p.UserID); err != nil {
				return err
			}
			return reporter.SetResultRef(ctx, "ai_memory_profile:"+p.UserID)
		}}); err != nil {
			return err
		}
		return a.Jobs.Register(job.Definition{Type: MemoryConsolidationJobType, SchemaVersion: 1, Queue: job.QueueAI, MaxAttempts: 5, Timeout: 2 * time.Minute, Description: "Consolidate changed memory evidence with Eino Dream"}, job.HandlerFunc{JobType: MemoryConsolidationJobType, Fn: func(ctx context.Context, env job.Envelope, payload json.RawMessage, reporter job.Reporter) error {
			if consolidation == nil {
				return nil
			}
			return consolidation.handle(ctx, payload, reporter)
		}})
	}
	return nil
}
