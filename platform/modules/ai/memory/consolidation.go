package memory

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/revision"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"gorm.io/gorm"
)

const (
	MemoryConsolidationJobType = "ai.memory.consolidate"
	dreamIncremental           = "incremental"
	dreamDeep                  = "deep"
	dreamIdle                  = 5 * time.Minute
	dreamThreshold             = 5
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
	namespace aimemory.Namespace
	lease     aimemory.Lease
	policy    aimemory.Policy
	mode      string
	facts     []dreamFact
	epoch     uint64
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
	// Preserve deterministic, oldest-change-first order. A full batch never
	// acknowledges the tail. Different frozen policies may not share a model.
	groups := map[string][]dreamFact{}
	var keys []string
	for _, f := range facts {
		key := f.namespace().Key() + "\x00" + string(f.PolicyJSON)
		if _, ok := groups[key]; !ok {
			keys = append(keys, key)
		}
		groups[key] = append(groups[key], f)
	}
	for _, key := range keys {
		group := groups[key]
		var pending []dreamFact
		for _, f := range group {
			if f.Source.Hash != f.CursorHash {
				pending = append(pending, f)
			}
		}
		if len(pending) == 0 || trigger == "threshold" && len(pending) < dreamThreshold || trigger == "idle" && time.Since(group[len(group)-1].Latest) < dreamIdle {
			continue
		}
		var policy aimemory.Policy
		if err := strictJSON(group[0].PolicyJSON, &policy); err != nil {
			return err
		}
		limit := min(24, policy.MaxConsolidationItems)
		if mode == dreamDeep {
			limit = min(48, policy.MaxConsolidationItems)
		}
		for len(pending) > 0 {
			count := min(len(pending), limit)
			batch := dreamBatch{namespace: pending[0].namespace(), policy: policy, mode: mode, epoch: ctrl.Epoch, facts: append([]dreamFact(nil), pending[:count]...)}
			if err := batch.addContext(ctx, db, limit); err != nil {
				return err
			}
			if err := s.runBatch(ctx, batch); err != nil {
				return err
			}
			pending = pending[count:]
		}
	}
	return nil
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
