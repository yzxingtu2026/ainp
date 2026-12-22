package memory

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/runtimecontext"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"gorm.io/gorm"
)

const dreamRefPrefix = "dream:"

func experienceScopes(n aimemory.Namespace) []aimemory.Namespace {
	scopes := []aimemory.Namespace{n}
	if n.AgentID != nil {
		global := n
		global.AgentID = nil
		scopes = append(scopes, global)
	}
	return scopes
}

// experienceVisible is the single governance gate for every experience route:
// tenant control plus the live agent version policy. Outside a Run the agent's
// current version applies, so management and index reads honor the same switch.
func experienceVisible(ctx context.Context, db *gorm.DB, user string, n aimemory.Namespace, t *runtimecontext.TrustedRuntimeContext) bool {
	ctrl, err := control(ctx, db, user)
	if err != nil || !ctrl.ExperienceEnabled {
		return false
	}
	tdb, err := tenantdata.TenantDB(ctx, db)
	if err != nil {
		return false
	}
	versionID, agentID := "", ""
	if t != nil {
		versionID, agentID = t.AgentVersionID, t.AgentID
	}
	if versionID == "" && n.AgentID != nil {
		agentID = *n.AgentID
		versions, err := tenantdata.TenantRaw[struct{ ID string }](tdb, `SELECT v.id FROM ai_agent_versions v JOIN ai_agents a ON a.tenant_id=v.tenant_id AND a.current_version=v.version WHERE v.tenant_id=? AND v.agent_id=?`, agentID)
		if err != nil || len(versions) != 1 {
			return false
		}
		versionID = versions[0].ID
	}
	if versionID == "" {
		return true
	}
	rows, err := tenantdata.TenantRaw[struct{ MemoryPolicy []byte }](tdb, `SELECT memory_policy FROM ai_agent_versions WHERE tenant_id=? AND id=? AND agent_id=?`, versionID, agentID)
	if err != nil || len(rows) != 1 {
		return false
	}
	var policy aimemory.Policy
	if json.Unmarshal(rows[0].MemoryPolicy, &policy) != nil {
		return false
	}
	return !policy.DisableExperience
}

func dreamRefID(note DreamResult) string {
	return dreamRefPrefix + aimemory.ContentHash(note.Title+"\x00"+note.Summary)
}

// experienceNotes unions the authorized scopes and keeps only lesson kinds.
// Source validation stays in readDreamResults, so revoked evidence hides notes.
func experienceNotes(ctx context.Context, db *gorm.DB, n aimemory.Namespace) ([]DreamResult, error) {
	seen := map[string]bool{}
	var notes []DreamResult
	for _, scope := range experienceScopes(n) {
		results, err := readDreamResults(ctx, db, n.UserID, &scope)
		if err != nil {
			return nil, err
		}
		for _, note := range results {
			if note.Kind != "success" && note.Kind != "failure" {
				continue
			}
			id := dreamRefID(note)
			if seen[id] {
				continue
			}
			seen[id] = true
			notes = append(notes, note)
		}
	}
	return notes, nil
}

func experienceHits(ctx context.Context, db *gorm.DB, n aimemory.Namespace, query string) ([]recallHit, error) {
	notes, err := experienceNotes(ctx, db, n)
	if err != nil {
		return nil, err
	}
	terms := aitool.LexicalTerms(strings.ToLower(query))
	hits := make([]recallHit, 0, len(notes))
	for _, note := range notes {
		text := strings.ToLower(note.Title + "\n" + note.Summary)
		score := 0.0
		for _, term := range terms {
			if strings.Contains(text, term) {
				score++
			}
		}
		hits = append(hits, recallHit{ID: dreamRefID(note), Revision: 1, Score: score})
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].ID < hits[j].ID
	})
	if len(hits) > 64 {
		hits = hits[:64]
	}
	return hits, nil
}

func dreamProvenance(note DreamResult) MemoryProvenanceRef {
	ref := MemoryProvenanceRef{ItemID: dreamRefID(note), ItemRevision: 1}
	for _, source := range note.Sources {
		if source.Trace {
			ref.TraceRefs = append(ref.TraceRefs, MemoryTraceRef{RunID: source.ID, Revision: source.Revision, Hash: source.Hash})
			continue
		}
		for _, e := range source.Evidence {
			ref.EvidenceIDs = append(ref.EvidenceIDs, e.ID)
		}
	}
	return ref
}

func hydrateDreamItems(ctx context.Context, db *gorm.DB, n aimemory.Namespace, ids []string) ([]MemoryRecallItem, error) {
	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	notes, err := experienceNotes(ctx, db, n)
	if err != nil {
		return nil, err
	}
	var items []MemoryRecallItem
	for _, note := range notes {
		id := dreamRefID(note)
		if !want[id] {
			continue
		}
		items = append(items, MemoryRecallItem{
			ID: id, Type: aimemory.TypeFact, MemoryClass: "experience", Inferred: true,
			Summary: note.Title, Content: note.Summary, Confidence: note.Confidence,
			ObservedAt: note.CreatedAt, Provenance: dreamProvenance(note),
		})
	}
	return items, nil
}
