package memory

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"gorm.io/gorm"
)

// A source is one assertion, regardless of how many times it was extracted.
// Evidence IDs, revisions and hashes remain server-side. The model sees only
// ordinal references, not credentials for reading arbitrary items.
type DreamSource struct {
	ID       string          `json:"id"`
	Revision uint64          `json:"revision"`
	Hash     string          `json:"hash"`
	Evidence []DreamEvidence `json:"evidence,omitempty"`
	// Trace marks a complete task trajectory source. ID is then the Run ID
	// and Calls keep the durable invocation/result links for that trajectory.
	Trace bool           `json:"trace,omitempty"`
	Calls []DreamCallRef `json:"calls,omitempty"`
}
type DreamEvidence struct {
	ID           string `json:"id"`
	Revision     uint64 `json:"revision"`
	Hash         string `json:"hash"`
	Conversation string `json:"conversation,omitempty"`
}
type dreamFact struct {
	MemoryItem   `gorm:"embedded"`
	EvidenceJSON []byte
	Latest       time.Time
	CursorHash   string
	Source       DreamSource `gorm:"-"`
}

// Both initial selection and the commit/read fences use this query. Check
// every contributing Run, including the originating Agent of a global fact.
// A management correction has no Run and must have its own signed-in decision.
const dreamSourceSQL = `WITH trusted AS (SELECT ?::text tenant_id) SELECT i.*,src.evidence_json,src.latest,coalesce(cur.source_hash,'') cursor_hash
 FROM ai_memory_items i JOIN ai_memory_dream_sources src ON (src.tenant_id,src.user_id,src.item_id)=(i.tenant_id,i.user_id,i.id)
 LEFT JOIN ai_memory_dream_cursors cur ON cur.tenant_id=i.tenant_id AND cur.user_id=i.user_id AND cur.item_id=i.id AND cur.mode=?
 WHERE i.tenant_id=(SELECT tenant_id FROM trusted) AND i.user_id=? AND i.policy_json IS NOT NULL %s
 ORDER BY src.latest,i.id`

func loadDreamFacts(ctx context.Context, db *gorm.DB, user, mode string, ids []string) ([]dreamFact, aimemory.Control, error) {
	c, err := control(ctx, db, user)
	if err != nil || !c.Enabled || !c.ExperienceEnabled {
		return nil, c, err
	}
	facts, err := readDreamFacts(ctx, db, user, mode, ids)
	return facts, c, err
}

func readDreamFacts(ctx context.Context, db *gorm.DB, user, mode string, ids []string) ([]dreamFact, error) {
	tdb, err := tenantdata.TenantDB(ctx, db)
	if err != nil {
		return nil, err
	}
	filter := ""
	args := []any{mode, user}
	if ids == nil {
		filter = `AND NOT EXISTS (SELECT 1 FROM ai_memory_dream_cursors ack WHERE ack.tenant_id=i.tenant_id AND ack.user_id=i.user_id AND ack.item_id=i.id AND ack.mode=? AND ack.item_revision=i.revision)`
		args = append(args, mode)
	} else {
		if len(ids) == 0 {
			return nil, nil
		}
		filter = "AND i.id IN ?"
		args = append(args, ids)
	}
	rows, err := tenantdata.TenantRaw[dreamFact](tdb, strings.Replace(dreamSourceSQL, "%s", filter, 1), args...)
	if err != nil {
		return nil, err
	}
	facts := rows[:0]
	for _, f := range rows {
		var p aimemory.Policy
		if strictJSON(f.PolicyJSON, &p) != nil || !p.Enabled || p.DisableExperience || p.Validate() != nil || UnsafeMemoryText(f.Summary+"\n"+f.Content+"\n"+f.AttributeValue) {
			continue
		}
		if json.Unmarshal(f.EvidenceJSON, &f.Source.Evidence) != nil || len(f.Source.Evidence) == 0 {
			return nil, errors.New("invalid dream provenance")
		}
		f.Source.ID, f.Source.Revision = f.ID, f.Revision
		raw, _ := json.Marshal([]any{f.ID, f.Revision, f.Summary, f.Content, f.AttributeKey, f.AttributeValue, f.PolicyJSON, f.Source.Evidence, f.AgentID, f.ProjectID, f.ValidFrom, f.ValidTo, f.ExpiresAt, f.SupersedesItemID, f.ExplicitUserIntent, f.Inferred, f.MemoryClass, f.Type, dayGroupKey(f.MemoryItem)})
		f.Source.Hash = sha256Hex(raw)
		facts = append(facts, f)
	}
	return facts, nil
}

func (f dreamFact) namespace() aimemory.Namespace {
	return aimemory.Namespace{TenantID: f.TenantID, UserID: f.UserID, AgentID: f.AgentID, ProjectID: f.ProjectID}
}

func dreamWeight(f dreamFact, now time.Time) float64 {
	age := max(0., now.Sub(f.Latest).Hours()/24)
	strength := f.Confidence * (1 + math.Log2(float64(len(f.Source.Evidence)))) * math.Exp2(-age/90)
	if f.ExplicitUserIntent {
		strength = max(strength, f.Confidence)
	}
	return math.Round(strength*1000) / 1000
}

// Only hydrate comparison context for a space with an actual change. The
// remaining account history never enters the Go process or the model.
func (b *dreamBatch) addContext(ctx context.Context, db *gorm.DB, limit int) error {
	limit = min(6, limit-len(b.facts))
	if limit <= 0 {
		return nil
	}
	var cursors []MemoryDreamCursor
	if err := db.Where("user_id=? AND scope_key=? AND mode=?", b.namespace.UserID, scopeKey(b.namespace), b.mode).Order("processed_at DESC,item_id").Limit(limit).Find(&cursors).Error; err != nil {
		return err
	}
	ids := make([]string, 0, len(cursors))
	for _, c := range cursors {
		ids = append(ids, c.ItemID)
	}
	if len(ids) == 0 {
		return nil
	}
	facts, _, err := loadDreamFacts(ctx, db, b.namespace.UserID, b.mode, ids)
	if err != nil {
		return err
	}
	for _, f := range facts {
		if f.Source.Hash == f.CursorHash && f.namespace().Key() == b.namespace.Key() && string(f.PolicyJSON) == string(b.policyJSON) {
			b.facts = append(b.facts, f)
		}
	}
	return nil
}

// Recent acknowledged trajectories join a fact batch as unchanged comparison
// context, so later user feedback can still cite the original task process.
func (b *dreamBatch) addTraceContext(ctx context.Context, db *gorm.DB, limit int) error {
	limit = min(dreamTraceContext, limit-len(b.traces))
	if limit <= 0 {
		return nil
	}
	var cursors []MemoryDreamRunCursor
	if err := db.Where("user_id=? AND scope_key=? AND mode=?", b.namespace.UserID, scopeKey(b.namespace), b.mode).Order("processed_at DESC,run_id").Limit(limit).Find(&cursors).Error; err != nil {
		return err
	}
	ids := make([]string, 0, len(cursors))
	for _, c := range cursors {
		ids = append(ids, c.RunID)
	}
	if len(ids) == 0 {
		return nil
	}
	traces, err := loadDreamTraces(ctx, db, b.namespace.UserID, b.mode, ids)
	if err != nil {
		return err
	}
	for _, t := range traces {
		if t.Source.Hash == t.CursorHash && t.namespace().Key() == b.namespace.Key() && string(t.PolicyJSON) == string(b.policyJSON) {
			b.traces = append(b.traces, t)
		}
	}
	return nil
}
