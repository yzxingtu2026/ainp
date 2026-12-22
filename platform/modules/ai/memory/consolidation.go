package memory

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/logging"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/revision"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"gorm.io/gorm"
)

const (
	MemoryConsolidationJobType = "ai.memory.consolidate"
	dreamIncremental           = "incremental"
	dreamDeep                  = "deep"
	// Idle is only a debounce tail after events stop; any pending change is
	// consolidated on the event-driven wake without a minimum batch size.
	dreamIdle = 30 * time.Second
)

type MemoryConsolidationService struct {
	db          tenantdata.GuardedDatabase
	invocations MemoryCandidateExtractor
	store       *NativeCoordination
	writer      outbox.Writer
}

func NewMemoryConsolidationService(db *gorm.DB, invocations MemoryCandidateExtractor) *MemoryConsolidationService {
	guarded := tenantdata.GuardedDB(db)
	backend := &NativeBackend{db: guarded, authorizer: TrustedNamespaceAuthorizer{DB: guarded}}
	return &MemoryConsolidationService{db: guarded, invocations: invocations, store: NewNativeCoordination(backend)}
}

func (s *MemoryConsolidationService) SetWriter(w outbox.Writer) { s.writer = w }

type dreamBatch struct {
	namespace  aimemory.Namespace
	lease      aimemory.Lease
	policy     aimemory.Policy
	policyJSON []byte
	mode       string
	facts      []dreamFact
	traces     []dreamTrace
	epoch      uint64
}

func (s *MemoryConsolidationService) Consolidate(ctx context.Context, user string) error {
	return s.consolidate(ctx, user, "manual")
}

func (s *MemoryConsolidationService) consolidate(ctx context.Context, user, trigger string) error {
	if err := s.expire(ctx, user); err != nil {
		return err
	}
	mode := dreamIncremental
	if trigger == dreamDeep {
		mode = dreamDeep
	}
	db := s.db.WithContext(ctx)
	facts, ctrl, err := loadDreamFacts(ctx, db, user, mode, nil)
	if err != nil || !ctrl.Enabled {
		return err
	}
	traces, err := loadDreamTraces(ctx, db, user, mode, nil)
	if err != nil {
		return err
	}
	// Preserve deterministic, oldest-change-first order. A full batch never
	// acknowledges the tail. Different frozen policies may not share a model.
	type dreamGroup struct {
		facts  []dreamFact
		traces []dreamTrace
	}
	groups := map[string]*dreamGroup{}
	var keys []string
	group := func(key string) *dreamGroup {
		g, ok := groups[key]
		if !ok {
			g = &dreamGroup{}
			groups[key] = g
			keys = append(keys, key)
		}
		return g
	}
	for _, f := range facts {
		key := f.namespace().Key() + "\x00" + string(f.PolicyJSON)
		g := group(key)
		g.facts = append(g.facts, f)
	}
	for _, t := range traces {
		key := t.namespace().Key() + "\x00" + string(t.PolicyJSON)
		g := group(key)
		g.traces = append(g.traces, t)
	}
	var batchErrs []error
	for _, key := range keys {
		g := groups[key]
		var pending []dreamFact
		for _, f := range g.facts {
			if f.Source.Hash != f.CursorHash {
				pending = append(pending, f)
			}
		}
		var pendingTraces []dreamTrace
		for _, t := range g.traces {
			if t.Source.Hash != t.CursorHash {
				pendingTraces = append(pendingTraces, t)
			}
		}
		lastChange := time.Time{}
		if len(g.facts) > 0 {
			lastChange = g.facts[len(g.facts)-1].Latest
		}
		if len(g.traces) > 0 && g.traces[len(g.traces)-1].Latest.After(lastChange) {
			lastChange = g.traces[len(g.traces)-1].Latest
		}
		if len(pending)+len(pendingTraces) == 0 || trigger == "idle" && time.Since(lastChange) < dreamIdle {
			continue
		}
		var policy aimemory.Policy
		var policyJSON []byte
		if len(g.facts) > 0 {
			policyJSON = g.facts[0].PolicyJSON
		} else {
			policyJSON = g.traces[0].PolicyJSON
		}
		if err := frozenPolicy(policyJSON, &policy); err != nil {
			logging.Warn(ctx, "dream group skipped: invalid frozen policy", "user", user, "mode", mode, "reason", err.Error())
			continue
		}
		limit := min(24, policy.MaxConsolidationItems)
		if mode == dreamDeep {
			limit = min(48, policy.MaxConsolidationItems)
		}
		traceLimit := min(dreamTraceBatchLimit, policy.MaxConsolidationItems)
		for len(pending) > 0 || len(pendingTraces) > 0 {
			count := min(len(pending), limit)
			traceCount := min(len(pendingTraces), traceLimit)
			namespace := aimemory.Namespace{}
			if count > 0 {
				namespace = pending[0].namespace()
			} else {
				namespace = pendingTraces[0].namespace()
			}
			batch := dreamBatch{namespace: namespace, policy: policy, policyJSON: policyJSON, mode: mode, epoch: ctrl.Epoch,
				facts: append([]dreamFact(nil), pending[:count]...), traces: append([]dreamTrace(nil), pendingTraces[:traceCount]...)}
			err := batch.addContext(ctx, db, limit)
			if err == nil {
				err = batch.addTraceContext(ctx, db, traceLimit)
			}
			if err == nil {
				err = s.runBatch(ctx, batch)
			}
			if err != nil {
				// A failed batch never blocks the rest of the queue; its
				// sources stay unacknowledged and the next wake retries them.
				logging.Warn(ctx, "dream batch skipped", "user", user, "mode", mode, "facts", count, "traces", traceCount, "reason", err.Error())
				batchErrs = append(batchErrs, err)
			}
			pending = pending[count:]
			pendingTraces = pendingTraces[traceCount:]
		}
	}
	return errors.Join(batchErrs...)
}

func (s *MemoryConsolidationService) runBatch(ctx context.Context, b dreamBatch) error {
	lease, ok, err := s.store.Acquire(ctx, b.namespace, "dream", uuid.NewString(), 90*time.Second)
	if err != nil {
		return err
	}
	if !ok {
		return aimemory.ErrLeaseUnavailable
	}
	b.lease = lease
	defer func() {
		release, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = s.store.Release(release, b.namespace, lease)
	}()
	// A previous worker may have committed between selection and acquisition.
	if err := b.recheck(ctx, s.db.WithContext(ctx)); err != nil {
		return err
	}
	plan, invocation, err := s.plan(ctx, b)
	if err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockOwner(ctx, tx, b.namespace.UserID); err != nil {
			return err
		}
		if err := b.recheck(ctx, tx); err != nil {
			return err
		}
		if err := b.apply(ctx, tx, plan, invocation); err != nil {
			return err
		}
		// Consume only our own unexpired lease in the publishing transaction.
		// A stale worker rolls back its notes, relations, heads and cursors.
		return revision.CheckUpdateResult(tx.Where("user_id=? AND scope_key=? AND key=? AND owner=? AND expires_at>clock_timestamp()", b.namespace.UserID, scopeKey(b.namespace), "lease:"+lease.Key, lease.Owner).Delete(&MemoryCoordinationRecord{}))
	})
}

func (b dreamBatch) recheck(ctx context.Context, db *gorm.DB) error {
	ids := make([]string, 0, len(b.facts))
	for _, f := range b.facts {
		ids = append(ids, f.ID)
	}
	facts, c, err := loadDreamFacts(ctx, db, b.namespace.UserID, b.mode, ids)
	if err != nil {
		return err
	}
	if !c.Enabled || c.Epoch != b.epoch {
		return aimemory.ErrUnauthorized
	}
	if len(facts) != len(ids) {
		return aimemory.ErrRevisionConflict
	}
	current := make(map[string]dreamFact, len(facts))
	for _, f := range facts {
		current[f.ID] = f
	}
	for _, f := range b.facts {
		latest := current[f.ID]
		if latest.Source.Hash != f.Source.Hash || latest.CursorHash != f.CursorHash {
			return aimemory.ErrRevisionConflict
		}
	}
	traceIDs := make([]string, 0, len(b.traces))
	for _, t := range b.traces {
		traceIDs = append(traceIDs, t.RunID)
	}
	traces, err := loadDreamTraces(ctx, db, b.namespace.UserID, b.mode, traceIDs)
	if err != nil {
		return err
	}
	if len(traces) != len(traceIDs) {
		return aimemory.ErrRevisionConflict
	}
	currentTraces := make(map[string]dreamTrace, len(traces))
	for _, t := range traces {
		currentTraces[t.RunID] = t
	}
	for _, t := range b.traces {
		latest := currentTraces[t.RunID]
		if latest.Source.Hash != t.Source.Hash || latest.CursorHash != t.CursorHash {
			return aimemory.ErrRevisionConflict
		}
	}
	return nil
}

func (s *MemoryConsolidationService) expire(ctx context.Context, user string) error {
	db := s.db.WithContext(ctx)
	c, err := control(ctx, db, user)
	if err != nil || !c.Enabled {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := lockOwner(ctx, tx, user); err != nil {
			return err
		}
		ctrl, err := control(ctx, tx, user)
		if err != nil || !ctrl.Enabled || ctrl.Epoch != c.Epoch {
			return err
		}
		if err := tx.Where("user_id=? AND expires_at<=now()", user).Delete(&MemoryDreamNote{}).Error; err != nil {
			return err
		}
		var items []MemoryItem
		if err := tx.Where("user_id=? AND status IN ('active','observing') AND (expires_at<=now() OR valid_to<=now())", user).Find(&items).Error; err != nil {
			return err
		}
		for _, item := range items {
			if _, err := (TrustedNamespaceAuthorizer{DB: tenantdata.GuardedDB(tx)}).Resolve(ctx, item.AgentID, item.ProjectID); err != nil {
				if errors.Is(err, aimemory.ErrUnauthorized) {
					continue
				}
				return err
			}
			wasActive := item.Status == aimemory.StatusActive
			if err := revision.CheckUpdateResult(tx.Model(&item).Scopes(revision.WithExpectedRevision(int64(item.Revision))).Updates(map[string]any{"status": aimemory.StatusExpired, "revision": gorm.Expr("revision+1")})); err != nil {
				return err
			}
			if wasActive && s.writer != nil {
				if _, err := s.writer.Append(ctx, tx, outbox.AppendInput{EventType: MemoryItemChangedEvent, AggregateType: "ai_memory_item", AggregateID: item.ID, AggregateVersion: int64(item.Revision + 1), Payload: map[string]any{"user_id": user, "item_id": item.ID, "action": "expire", "status": aimemory.StatusExpired}}); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
func asGenerateResponse(value any) (aimodelruntime.GenerateResponse, bool) {
	response, ok := value.(aimodelruntime.GenerateResponse)
	if ok {
		return response, true
	}
	pointer, ok := value.(*aimodelruntime.GenerateResponse)
	if ok && pointer != nil {
		return *pointer, true
	}
	return aimodelruntime.GenerateResponse{}, false
}
