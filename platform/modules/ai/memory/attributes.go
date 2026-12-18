package memory

import (
	"encoding/json"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"gorm.io/gorm"
)

func memoryAgent(n aimemory.Namespace, policy aimemory.Policy) *string {
	if policy.AgentSpecificScope || n.ProjectID != nil {
		return n.AgentID
	}
	return nil
}

func factScope(db *gorm.DB, user string, agent, project *string) *gorm.DB {
	return db.Where("user_id=? AND agent_id IS NOT DISTINCT FROM ? AND project_id IS NOT DISTINCT FROM ?", user, agent, project)
}

// Hints are untrusted vocabulary, never sources. Both extraction paths use the
// same write scope. Do not expose file bodies, item IDs or historical versions.
type attributeHint struct {
	Type           aimemory.ItemType `json:"kind"`
	AttributeKey   string            `json:"attribute_key"`
	AttributeValue string            `json:"attribute_value"`
}

func activeAttributes(db *gorm.DB, n aimemory.Namespace, policy aimemory.Policy) ([]attributeHint, error) {
	var rows []MemoryItem
	err := factScope(db, n.UserID, memoryAgent(n, policy), n.ProjectID).
		Select("type", "attribute_key", "attribute_value").
		Where("status='active' AND sensitivity='normal' AND forgotten_at IS NULL AND attribute_key<>'' AND attribute_value<>''").
		Where("(expires_at IS NULL OR expires_at>now()) AND (valid_from IS NULL OR valid_from<=now()) AND (valid_to IS NULL OR valid_to>now())").
		Order("recorded_at DESC,id").Limit(policy.MaxRecallItems).Find(&rows).Error
	if err != nil {
		return nil, err
	}
	hints := make([]attributeHint, 0, len(rows))
	// Use the recall byte estimate, with an independent cap for the JSON array.
	remaining := min(policy.MaxRecallTokens*4, 8192) - 2
	for _, r := range rows {
		if !attributeName.MatchString(r.AttributeKey) || UnsafeMemoryText(r.AttributeKey+"\n"+r.AttributeValue) {
			continue
		}
		h := attributeHint{r.Type, r.AttributeKey, r.AttributeValue}
		encoded, _ := json.Marshal(h)
		if len(encoded)+1 <= remaining {
			hints = append(hints, h)
			remaining -= len(encoded) + 1
		}
	}
	return hints, nil
}

// sameFact compares the assertion only. Callers must first restrict the owner,
// Agent and project. A shared value alone (e.g. "表格") says nothing about
// whether the user is describing reports or progress.
func sameFact(a, b MemoryItem) bool {
	if a.Type != b.Type || a.MemoryClass != b.MemoryClass {
		return false
	}
	if a.AttributeKey == "" || b.AttributeKey == "" {
		return a.AttributeKey == b.AttributeKey && strings.EqualFold(strings.Join(strings.Fields(a.Content), " "), strings.Join(strings.Fields(b.Content), " "))
	}
	av, bv := strings.TrimSpace(a.AttributeValue), strings.TrimSpace(b.AttributeValue)
	sameValue := strings.EqualFold(av, bv)
	if a.AttributeKey == b.AttributeKey && sameValue {
		return true
	}
	// Extraction may include or omit surrounding words in a verbatim span.
	// Never collapse different attributes quoted from the same compound message.
	ac, bc := strings.TrimSpace(a.Content), strings.TrimSpace(b.Content)
	if av == "" || bv == "" {
		return false
	}
	if ac == bc && (sameValue || strings.Contains(av, bv) || strings.Contains(bv, av)) {
		return true
	}
	// One extraction may quote the whole message and another just the
	// relevant clause. Do not match an arbitrary substring across negation.
	return sameValue && (containsClause(ac, bc) || containsClause(bc, ac))
}

func containsClause(text, quote string) bool {
	for _, clause := range strings.FieldsFunc(text, func(r rune) bool {
		return strings.ContainsRune("，,。；;！!?？\n", r)
	}) {
		if strings.TrimSpace(clause) == quote {
			return true
		}
	}
	return false
}

type factMatch struct {
	duplicate *MemoryItem
	previous  []*MemoryItem
	blocked   bool
}

// Only use a literal replacement when a stable key is missing. Merely
// mentioning another preference in the same message is not a correction.
func replacesValue(text, old, next string) bool {
	if old == "" || next == "" || old == next {
		return false
	}
	for _, link := range []string{"改为", "改成", "换成", "换为", "改用"} {
		if strings.Contains(text, old+link+next) {
			return true
		}
	}
	text = strings.ToLower(text)
	old, next = strings.ToLower(old), strings.ToLower(next)
	return strings.Contains(text, "from "+old+" to "+next) || strings.Contains(text, "replace "+old+" with "+next)
}

// matchHistory runs after the owner lock, independently of the bounded hints
// sent to the model. The same matching rules apply to revoked source cutoffs.
func matchHistory(tx *gorm.DB, item MemoryItem, strong bool) (factMatch, error) {
	var match factMatch
	scope := func() *gorm.DB {
		return factScope(tx, item.UserID, item.AgentID, item.ProjectID).
			Where("type=? AND memory_class=? AND sensitivity='normal'", item.Type, item.MemoryClass).
			Where("forgotten_at>=? OR (forgotten_at IS NULL AND status IN ('active','observing') AND (valid_to IS NULL OR valid_to>?) AND (expires_at IS NULL OR expires_at>?))", item.ObservedAt, item.RecordedAt, item.RecordedAt)
	}
	q := scope()
	if item.AttributeKey == "" {
		q = q.Where("attribute_key=''")
	} else {
		q = q.Where("attribute_key<>'' AND (attribute_key=? OR content=? OR attribute_value=? OR (? AND attribute_value<>'' AND strpos(?,attribute_value)>0))",
			item.AttributeKey, item.Content, item.AttributeValue, strong, item.Content)
	}
	var history []MemoryItem
	if err := q.Order("recorded_at DESC,id").Find(&history).Error; err != nil {
		return match, err
	}
	var replacement *MemoryItem
	ambiguous := false
	for i := range history {
		old := &history[i]
		same := sameFact(*old, item)
		keyed := item.AttributeKey != "" && item.AttributeKey == old.AttributeKey
		replaces := strong && item.AttributeKey != "" && replacesValue(item.Content, old.AttributeValue, item.AttributeValue)
		if old.ForgottenAt != nil {
			if same || keyed || replaces {
				return factMatch{blocked: true}, nil
			}
			continue
		}
		if same {
			if match.duplicate == nil || match.duplicate.Status == aimemory.StatusObserving && old.Status == aimemory.StatusActive {
				match.duplicate = old
			}
		} else if old.Status == aimemory.StatusActive {
			if keyed {
				match.previous = append(match.previous, old)
			} else if replaces {
				if replacement != nil && !sameFact(*replacement, *old) {
					ambiguous = true
				}
				// Newest first. Prefer the original key among equivalent aliases.
				replacement = old
			}
		}
	}
	if match.duplicate != nil && match.duplicate.Status == aimemory.StatusActive {
		// A verbatim repeat must not replace an unrelated fact whose key the
		// model happened to select.
		match.previous = nil
		return match, nil
	}
	if len(match.previous) == 0 && replacement != nil {
		if ambiguous {
			return factMatch{blocked: true}, nil
		}
		match.previous = append(match.previous, replacement)
	}
	if len(match.previous) == 0 {
		return match, nil
	}
	// Older writers could publish the same quote under several keys. Close
	// those aliases in the correction transaction and link every predecessor.
	anchor := match.previous[0]
	var aliases []MemoryItem
	err := scope().Where("status='active' AND forgotten_at IS NULL AND attribute_key<>'' AND attribute_key<>? AND (content=? OR attribute_value=?)",
		anchor.AttributeKey, anchor.Content, anchor.AttributeValue).Order("recorded_at DESC,id").Find(&aliases).Error
	if err != nil {
		return match, err
	}
	for i := range aliases {
		if sameFact(*anchor, aliases[i]) {
			match.previous = append(match.previous, &aliases[i])
		}
	}
	return match, nil
}
