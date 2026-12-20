package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/logging"
	"github.com/yzxingtu2026/ainp/platform/framework/runtimecontext"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"gorm.io/gorm"
)

func clampScore(value float64) float64 {
	if value < 0 {
		return 0
	}
	if value > 1 {
		return 1
	}
	return value
}

type MemoryRecallRequest struct {
	Query            string
	Automatic        bool
	Revisions        map[string]uint64
	ToolCallIDs      []string
	SelectTopics     func(context.Context) ([]aimemory.File, error)
	AgentID          string
	Types            []aimemory.ItemType
	DateFrom, DateTo *time.Time
	Limit, MaxTokens int
	NormalOnly       bool
}
type MemoryProvenanceRef struct {
	ItemID       string           `json:"item_id"`
	ItemRevision uint64           `json:"item_revision"`
	EvidenceIDs  []string         `json:"evidence_ids"`
	TraceRefs    []MemoryTraceRef `json:"trace_refs,omitempty"`
}

// MemoryTraceRef points at the acknowledged trajectory snapshot of one Run.
// It carries identifiers and hashes only, never tool arguments or results.
type MemoryTraceRef struct {
	RunID    string `json:"run_id"`
	Revision uint64 `json:"revision"`
	Hash     string `json:"hash"`
}
type MemoryRecallItem struct {
	Inferred         bool                   `json:"inferred"`
	MemoryClass      string                 `json:"memory_class"`
	ID               string                 `json:"id"`
	Type             aimemory.ItemType      `json:"type"`
	Summary          string                 `json:"summary"`
	Content          string                 `json:"content"`
	Score            float64                `json:"score"`
	OccurredAt       *time.Time             `json:"occurred_at,omitempty"`
	OccurredEndAt    *time.Time             `json:"occurred_end_at,omitempty"`
	OccurredTimezone string                 `json:"occurred_timezone"`
	LocalDate        *time.Time             `json:"local_date,omitempty"`
	DatePrecision    aimemory.DatePrecision `json:"date_precision"`
	ObservedAt       time.Time              `json:"observed_at"`
	ValidFrom        *time.Time             `json:"valid_from,omitempty"`
	ValidTo          *time.Time             `json:"valid_to,omitempty"`
	Current          bool                   `json:"is_current"`
	Provenance       MemoryProvenanceRef    `json:"provenance"`
}
type MemoryRecallResponse struct {
	Items          []MemoryRecallItem `json:"items"`
	ElapsedMS      int64              `json:"elapsed_ms"`
	CandidateCount int                `json:"candidate_count"`
	ReturnedCount  int                `json:"returned_count"`
	TokenEstimate  int                `json:"token_estimate"`
	Degraded       bool               `json:"degraded"`
	DegradeReason  string             `json:"degrade_reason,omitempty"`
}

type MemoryRetrievalService struct {
	db         tenantdata.GuardedDatabase
	embeddings aimodelruntime.EmbeddingRuntime
}

func NewMemoryRetrievalService(db *gorm.DB, e aimodelruntime.EmbeddingRuntime) *MemoryRetrievalService {
	return &MemoryRetrievalService{db: tenantdata.GuardedDB(db), embeddings: e}
}

// Each route ranks the entire authorized set before limiting its output.
// Only IDs and revisions cross the candidate boundary. Final hydration is a
// fresh, scoped read, including after slow external calls.
type recallHit struct {
	ID       string
	Revision uint64
	Score    float64
}

type recallRoute struct {
	name   string
	search func() ([]recallHit, error)
}

func (s *MemoryRetrievalService) Retrieve(ctx context.Context, req MemoryRecallRequest) (out MemoryRecallResponse, err error) {
	start := time.Now()
	defer func() {
		out.ElapsedMS = time.Since(start).Milliseconds()
		logging.Info(ctx, "memory recall", "elapsed_ms", out.ElapsedMS, "candidates", out.CandidateCount, "returned", out.ReturnedCount, "estimated_tokens", out.TokenEstimate, "degraded", out.Degraded, "reason", out.DegradeReason, "failed", err != nil)
	}()
	defer func() {
		if err == nil && req.Automatic {
			out, err = s.contextReferences(ctx, req, out)
		}
	}()
	trusted, ok := runtimecontext.FromContext(ctx)
	if !ok || trusted.AgentID != req.AgentID || trusted.Time.Validate() != nil {
		return out, aimemory.ErrUnauthorized
	}
	n, err := checkRuntime(ctx, s.db.WithContext(ctx))
	if err != nil {
		return out, err
	}
	if req.Limit <= 0 {
		req.Limit = 5
	}
	req.Limit = min(req.Limit, 20)
	if req.MaxTokens <= 0 {
		req.MaxTokens = 2000
	}
	req.MaxTokens = min(req.MaxTokens, 10000)
	req.Query = strings.TrimSpace(req.Query)
	if len(req.Query) > 4096 || len(req.Revisions) > 20 || strings.ContainsRune(req.Query, 0) {
		return out, aimemory.ErrInvalidMemory
	}
	db, err := s.db.Tenant(ctx)
	if err != nil {
		return out, err
	}
	if len(req.ToolCallIDs) > 0 {
		var resolved map[string]uint64
		resolved, err = toolReferences(db, trusted, req.ToolCallIDs)
		if err != nil {
			return out, err
		}
		// Union with caller-supplied revisions so already-authorized memories are
		// re-hydrated alongside the newest tool batch instead of being replaced.
		if req.Revisions == nil {
			req.Revisions = map[string]uint64{}
		}
		for id, rev := range resolved {
			if rev > req.Revisions[id] {
				req.Revisions[id] = rev
			}
		}
		if len(req.Revisions) == 0 {
			return out, nil
		}
		req.Query = ""
		req.Limit = min(req.Limit, len(req.Revisions))
	}
	plan := planRecall(req, n, trusted.Time)
	routes := plan.routes(ctx, s, db, req)
	results := make([][]recallHit, len(routes))
	failures := make([]error, len(routes))
	var wg sync.WaitGroup
	for i, r := range routes {
		wg.Go(func() { results[i], failures[i] = r.search() })
	}
	wg.Wait()
	type key struct {
		id       string
		revision uint64
	}
	scores := map[key]float64{}
	for i, hits := range results {
		if failures[i] != nil {
			out.Degraded = true
			reason := routes[i].name
			if errors.Is(failures[i], errEmbeddingProvenance) {
				reason = "embedding_provenance"
			}
			if out.DegradeReason == "" {
				out.DegradeReason = reason
			}
			continue
		}
		for rank, h := range hits {
			k := key{h.ID, h.Revision}
			scores[k] += h.Score + 0.1/float64(rank+1)
		}
	}
	if len(routes) > 0 && len(scores) == 0 {
		for i, err := range failures {
			if err == nil || routes[i].name == "vector_index_unavailable" || routes[i].name == "topic_selection" {
				continue
			}
			return out, fmt.Errorf("memory recall route %s: %w", routes[i].name, err)
		}
		return out, nil
	}
	ids := make([]string, 0, len(scores))
	for k := range scores {
		ids = append(ids, k.id)
	}
	if len(ids) == 0 {
		return out, nil
	}
	out.CandidateCount = len(ids)
	rows, err := tenantdata.TenantRaw[MemoryItem](db, plan.sql+" SELECT * FROM visible WHERE id IN ?", plan.args(ids)...)
	if err != nil {
		return out, err
	}
	now := trusted.Time.EvaluatedAtUTC
	score := func(i MemoryItem) float64 {
		age := max(0, now.Sub(i.ObservedAt).Hours()/24)
		return scores[key{i.ID, i.Revision}] + 0.04/(1+age/365) + .03*clampScore(i.Confidence) + .02*clampScore(float64(i.Importance)/100)
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := score(rows[i]), score(rows[j])
		if a == b {
			return rows[i].ID < rows[j].ID
		}
		return a > b
	})
	seen := map[string]bool{}
	for _, row := range rows {
		if len(out.Items) >= req.Limit {
			break
		}
		if scores[key{row.ID, row.Revision}] == 0 {
			continue
		}
		text := strings.Join(strings.Fields(row.Content), " ")
		if text == "" {
			text = row.Summary
		}
		if seen[text] {
			continue
		}
		estimate := (len(row.Summary) + len(row.Content) + 3) / 4
		if estimate+out.TokenEstimate > req.MaxTokens {
			continue
		}
		seen[text] = true
		out.TokenEstimate += estimate
		out.Items = append(out.Items, MemoryRecallItem{ID: row.ID, Inferred: row.Inferred, MemoryClass: row.MemoryClass, Type: row.Type, Summary: row.Summary, Content: row.Content, Score: score(row), OccurredAt: row.OccurredAt, OccurredEndAt: row.OccurredEndAt, OccurredTimezone: row.OccurredTimezone, LocalDate: row.LocalDate, DatePrecision: row.DatePrecision, ObservedAt: row.ObservedAt, ValidFrom: row.ValidFrom, ValidTo: row.ValidTo, Current: true, Provenance: MemoryProvenanceRef{ItemID: row.ID, ItemRevision: row.Revision}})
	}
	out.ReturnedCount = len(out.Items)
	if len(out.Items) == 0 {
		return out, nil
	}
	if err := plan.loadEvidence(db, out.Items); err != nil {
		return MemoryRecallResponse{}, err
	}
	if fresh, err := checkRuntime(ctx, s.db.WithContext(ctx)); err != nil || fresh.Key() != n.Key() {
		return MemoryRecallResponse{}, aimemory.ErrUnauthorized
	}
	return out, nil
}

func (p recallPlan) loadEvidence(db tenantdata.TenantDatabase, items []MemoryRecallItem) error {
	ids := make([]string, len(items))
	for i, item := range items {
		ids[i] = item.ID
	}
	rows, err := tenantdata.TenantRaw[struct {
		ID       string
		Revision uint64
		Evidence []byte
	}](db, p.sql+`
 SELECT v.id,v.revision,coalesce((SELECT jsonb_agg(e.id ORDER BY e.created_at,e.id) FROM
 (SELECT id,created_at FROM ai_memory_evidence WHERE tenant_id=v.tenant_id AND user_id=v.user_id AND item_id=v.id AND revoked_at IS NULL ORDER BY created_at DESC,id LIMIT 8) e),'[]'::jsonb) evidence
 FROM visible v WHERE v.id IN ?`, p.args(ids)...)
	if err != nil {
		return err
	}
	if len(rows) != len(items) {
		return aimemory.ErrRevisionConflict
	}
	for i := range items {
		ref := &items[i].Provenance
		for _, r := range rows {
			if r.ID == ref.ItemID {
				if r.Revision != ref.ItemRevision {
					return aimemory.ErrRevisionConflict
				}
				if err := json.Unmarshal(r.Evidence, &ref.EvidenceIDs); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
