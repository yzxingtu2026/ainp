package memory

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// DreamResult is a private, untrusted reference for downstream tasks. It is
// never accepted by extraction, permission resolution or Skill registration.
type DreamResult struct {
	Kind       string        `json:"kind"`
	Title      string        `json:"title"`
	Summary    string        `json:"summary"`
	Confidence string        `json:"confidence"`
	Sources    []DreamSource `json:"sources"`
	ExpiresAt  *time.Time    `json:"expires_at,omitempty"`
	CreatedAt  time.Time     `json:"created_at,omitempty"`
}

func (s *MemoryConsolidationService) Results(ctx context.Context, n aimemory.Namespace) ([]DreamResult, error) {
	if _, _, err := s.store.scoped(ctx, n); err != nil {
		return nil, err
	}
	ctrl, err := control(ctx, s.db.WithContext(ctx), n.UserID)
	if err != nil || !ctrl.ExperienceEnabled {
		return nil, err
	}
	return readDreamResults(ctx, s.db.WithContext(ctx), n.UserID, &n)
}

// Callers supply either the currently authorized runtime namespace or the signed-in owner.
func readDreamResults(ctx context.Context, db *gorm.DB, user string, n *aimemory.Namespace) ([]DreamResult, error) {
	var notes []MemoryDreamNote
	query := db.Where("user_id=? AND (expires_at IS NULL OR expires_at>now())", user)
	if n != nil {
		query = query.Where("scope_key=?", scopeKey(*n))
	} else {
		query = query.Where("kind IN ?", []string{"success", "failure"})
	}
	if err := query.Order("created_at DESC,id").Limit(200).Find(&notes).Error; err != nil {
		return nil, err
	}
	var results []DreamResult
	ids := []string{}
	traceIDs := []string{}
	for _, note := range notes {
		var refs []DreamSource
		if json.Unmarshal(note.Sources, &refs) != nil || len(refs) == 0 || aimemory.ContentHash(note.Title+"\x00"+note.Summary) != note.ContentHash {
			continue
		}
		for _, ref := range refs {
			if ref.Trace {
				traceIDs = append(traceIDs, ref.ID)
			} else {
				ids = append(ids, ref.ID)
			}
		}
		results = append(results, DreamResult{Kind: note.Kind, Title: note.Title, Summary: note.Summary, Confidence: note.Confidence, Sources: refs, ExpiresAt: note.ExpiresAt, CreatedAt: note.CreatedAt})
	}
	facts, err := readDreamFacts(ctx, db, user, dreamIncremental, ids)
	if err != nil {
		return nil, err
	}
	allowed := map[string]DreamSource{}
	for _, f := range facts {
		if n == nil || f.namespace().Key() == n.Key() {
			allowed[f.ID] = f.Source
		}
	}
	allowedTraces, err := liveTraceRefs(ctx, db, user, traceIDs)
	if err != nil {
		return nil, err
	}
	visible := results[:0]
	for _, result := range results {
		valid := true
		for i, ref := range result.Sources {
			if ref.Trace {
				live := DreamSource{}
				ok := false
				for _, candidate := range allowedTraces[ref.ID] {
					if candidate.Hash == ref.Hash && candidate.Revision == ref.Revision {
						live, ok = candidate, true
						break
					}
				}
				if !ok {
					valid = false
					break
				}
				live.Calls = ref.Calls
				result.Sources[i] = live
				continue
			}
			live, ok := allowed[ref.ID]
			if !ok || live.Hash != ref.Hash || live.Revision != ref.Revision {
				valid = false
				break
			}
			result.Sources[i] = live
		}
		if valid {
			visible = append(visible, result)
		}
	}
	return visible, nil
}

// Read paths fence a trajectory ref by its acknowledged snapshot under the
// live run-source view, the same contract as the native topic index. The
// publishing transaction rebuilds the full trace before acknowledging it.
func liveTraceRefs(ctx context.Context, db *gorm.DB, user string, ids []string) (map[string][]DreamSource, error) {
	allowed := map[string][]DreamSource{}
	if len(ids) == 0 {
		return allowed, nil
	}
	tdb, err := tenantdata.TenantDB(ctx, db)
	if err != nil {
		return nil, err
	}
	rows, err := tenantdata.TenantRaw[struct {
		RunID    string
		Revision uint64
		Hash     string
	}](tdb, `WITH trusted AS (SELECT ?::text tenant_id)
 SELECT src.run_id,r.conversation_revision AS revision,cur.trace_hash AS hash
 FROM ai_memory_dream_run_sources src
 JOIN ai_agent_runs r ON r.tenant_id=src.tenant_id AND r.id=src.run_id AND r.user_id=src.user_id AND r.status='completed'
 JOIN ai_memory_dream_run_cursors cur ON cur.tenant_id=src.tenant_id AND cur.user_id=src.user_id AND cur.run_id=src.run_id
 WHERE src.tenant_id=(SELECT tenant_id FROM trusted) AND src.user_id=? AND src.run_id IN ?`, user, ids)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		allowed[row.RunID] = append(allowed[row.RunID], DreamSource{ID: row.RunID, Revision: row.Revision, Hash: row.Hash, Trace: true})
	}
	return allowed, nil
}

func (b dreamBatch) apply(ctx context.Context, tx *gorm.DB, plan dreamPlan, invocation string) error {
	db, err := tenantdata.TenantDB(ctx, tx)
	if err != nil {
		return err
	}
	key := scopeKey(b.namespace)
	now := time.Now().UTC()
	for _, f := range b.facts {
		if f.Source.Hash == f.CursorHash {
			continue
		}
		if err := tenantdata.TenantExec(db, `INSERT INTO ai_memory_dream_cursors(tenant_id,user_id,scope_key,mode,item_id,item_revision,source_hash)
   VALUES(?,?,?,?,?,?,?) ON CONFLICT(tenant_id,user_id,item_id,mode)
   DO UPDATE SET scope_key=EXCLUDED.scope_key,item_revision=EXCLUDED.item_revision,source_hash=EXCLUDED.source_hash,processed_at=now()`, f.UserID, key, b.mode, f.ID, f.Revision, f.Source.Hash); err != nil {
			return err
		}
	}
	for _, t := range b.traces {
		if t.Source.Hash == t.CursorHash {
			continue
		}
		if err := ensureNativeNamespace(db, b.namespace, key); err != nil {
			return err
		}
		if err := tenantdata.TenantExec(db, `INSERT INTO ai_memory_dream_run_cursors(tenant_id,user_id,scope_key,mode,run_id,run_revision,trace_hash)
   VALUES(?,?,?,?,?,?,?) ON CONFLICT(tenant_id,user_id,run_id,mode)
   DO UPDATE SET scope_key=EXCLUDED.scope_key,run_revision=EXCLUDED.run_revision,trace_hash=EXCLUDED.trace_hash,processed_at=now()`, t.UserID, key, b.mode, t.RunID, t.Revision, t.Source.Hash); err != nil {
			return err
		}
	}
	seen := map[string]bool{}
	for _, op := range plan.Operations {
		// Lenient apply: each operation stands on its own. Unresolvable
		// sources, unknown kinds/operations and duplicate/conflict pairs
		// without two fact sources skip the operation, keeping the rest.
		facts, traces := b.resolveOpSources(op.Sources)
		switch op.Operation {
		case "summary":
			if len(facts)+len(traces) == 0 || strings.TrimSpace(op.Title) == "" || strings.TrimSpace(op.Summary) == "" || !validDreamKind(op.Kind) {
				continue
			}
			note := b.note(op, facts, traces, invocation, now)
			if seen[note.ID] {
				continue
			}
			seen[note.ID] = true
			if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "tenant_id"}, {Name: "id"}}, DoNothing: true}).Create(&note).Error; err != nil {
				return err
			}
		case "duplicate", "conflict":
			if len(facts) < 2 {
				continue
			}
			if err := recordRelation(tx, facts[0], facts[1], op.Operation); err != nil {
				return err
			}
		}
	}
	return nil
}

func recordRelation(tx *gorm.DB, a, b dreamFact, kind string) error {
	if a.ID > b.ID {
		a, b = b, a
	}
	row := MemoryRelation{ID: uuid.NewString(), UserID: a.UserID, FromItemID: a.ID, ToItemID: b.ID, Kind: kind, CreatedAt: time.Now().UTC()}
	return tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "tenant_id"}, {Name: "from_item_id"}, {Name: "to_item_id"}, {Name: "kind"}}, DoNothing: true}).Create(&row).Error
}

// Day/profile projections merge only deterministic equivalents. Model
// suggestions alone cannot hide an assertion or replace its value.
func uniqueAssertions(items []MemoryItem) []MemoryItem {
	groups := map[string][]MemoryItem{}
	var result []MemoryItem
	for _, item := range items {
		k := string(item.Type) + "|" + item.MemoryClass
		if item.AttributeKey == "" {
			k += "|" + strings.ToLower(strings.Join(strings.Fields(item.Content), " "))
		}
		duplicate := false
		for _, old := range groups[k] {
			if sameFact(old, item) {
				duplicate = true
				break
			}
		}
		if !duplicate {
			groups[k] = append(groups[k], item)
			result = append(result, item)
		}
	}
	return result
}
func dayDigest(items []MemoryItem) string {
	var lines []string
	for _, item := range uniqueAssertions(items) {
		text := strings.TrimSpace(item.Summary)
		if text != "" && !UnsafeMemoryText(text) {
			lines = append(lines, "- "+text)
		}
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}
