package memory

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/runtimecontext"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"gorm.io/gorm"
)

// Additional references are resolved on the initial model view only. They
// never enter a tool result, canonical message or subsequent extraction.
func (s *MemoryRetrievalService) contextReferences(ctx context.Context, request MemoryRecallRequest, facts MemoryRecallResponse) (MemoryRecallResponse, error) {
	t, ok := runtimecontext.FromContext(ctx)
	if !ok || t.ConversationID == "" || !request.Automatic {
		return facts, nil
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockOwner(ctx, tx, t.PrincipalID); err != nil {
			return err
		}
		n, err := checkRuntime(ctx, tx)
		if err != nil {
			return err
		}
		ctrl, err := control(ctx, tx, n.UserID)
		if err != nil {
			return err
		}
		db, err := tenantdata.TenantDB(ctx, tx)
		if err != nil {
			return err
		}
		rows, err := tenantdata.TenantRaw[struct{ MemoryPolicy []byte }](db, `SELECT memory_policy FROM ai_agent_versions WHERE tenant_id=? AND id=? AND agent_id=?`, t.AgentVersionID, t.AgentID)
		if err != nil {
			return err
		}
		if len(rows) != 1 {
			return aimemory.ErrUnauthorized
		}
		var policy aimemory.Policy
		if err := json.Unmarshal(rows[0].MemoryPolicy, &policy); err != nil {
			return err
		}
		if len(facts.Items) > 0 {
			if err := planRecall(request, n, t.Time).loadEvidence(db, facts.Items); err != nil {
				return err
			}
		}
		var extra []MemoryRecallItem
		if ctrl.HistoryEnabled && !policy.DisableHistoryReference {
			messages, err := tenantdata.TenantRaw[ConversationMessage](db, `SELECT m.* FROM ai_messages m JOIN ai_conversations c ON (c.tenant_id,c.id)=(m.tenant_id,m.conversation_id)
   JOIN ai_agent_versions v ON (v.tenant_id,v.id,v.agent_id)=(c.tenant_id,c.agent_version_id,c.agent_id)
   WHERE m.tenant_id=? AND c.owner_user_id=? AND c.id<>? AND c.agent_id=? AND c.memory_project_id IS NOT DISTINCT FROM ?
   AND NOT c.temporary AND c.purpose='workspace' AND c.status='active' AND v.memory_policy->>'enabled'='true'
   AND NOT coalesce((v.memory_policy->>'disable_history_reference')::boolean,false)
   AND m.role='user' AND m.status='committed' AND (m.author_user_id IS NULL OR m.author_user_id=c.owner_user_id)
   AND NOT EXISTS (SELECT 1 FROM ai_agent_runs r JOIN ai_memory_forget_receipts f
     ON (f.tenant_id,f.user_id,f.run_id)=(r.tenant_id,r.user_id,r.id)
     WHERE (r.tenant_id,r.user_id,r.trigger_message_id)=(m.tenant_id,c.owner_user_id,m.id))
   AND m.committed_at>coalesce(?::timestamptz,'-infinity') ORDER BY m.committed_at DESC,m.id LIMIT 6`, n.UserID, t.ConversationID, t.AgentID, n.ProjectID, ctrl.HistoryCutoff)
			if err != nil {
				return err
			}
			// Rank authorized history by the current query, without a trigger vocabulary.
			terms := aitool.LexicalTerms(request.Query)
			best := 0
			var match MemoryRecallItem
			for _, m := range messages {
				quote, ok := eligibleText(m, aimodelruntime.PartInputText)
				if !ok || !aimemory.HistoryTextAllowed(quote) {
					continue
				}
				if len([]rune(quote)) > 400 {
					quote = string([]rune(quote)[:400])
				}
				score := 0
				text := strings.ToLower(quote)
				for _, term := range terms {
					if strings.Contains(text, term) {
						score++
					}
				}
				if score <= best {
					continue
				}
				best = score
				match = MemoryRecallItem{MemoryClass: "conversation_history", Type: aimemory.TypeContext, Content: quote, Provenance: MemoryProvenanceRef{ItemID: "message:" + m.ID, ItemRevision: 1}}
			}
			if best > 0 {
				extra = append(extra, match)
			}
		}
		if !policy.DisableExperience && ctrl.ExperienceEnabled {
			scopes := []aimemory.Namespace{n}
			if n.AgentID != nil {
				global := n
				global.AgentID = nil
				scopes = append(scopes, global)
			}
			// Rank experiences by the current task semantics, without a
			// trigger vocabulary. The most relevant note wins; with no
			// lexical overlap the newest applicable note keeps the legacy
			// behavior instead of silently dropping all experience.
			terms := aitool.LexicalTerms(request.Query)
			var chosen *DreamResult
			chosenScore := 0
			for _, scope := range scopes {
				notes, err := readDreamResults(ctx, tx, n.UserID, &scope)
				if err != nil {
					return err
				}
				for i, note := range notes {
					if note.Kind != "success" && note.Kind != "failure" {
						continue
					}
					score := 0
					text := strings.ToLower(note.Title + "\n" + note.Summary)
					for _, term := range terms {
						if strings.Contains(text, term) {
							score++
						}
					}
					if chosen == nil || score > chosenScore {
						chosen, chosenScore = &notes[i], score
					}
				}
			}
			if chosen != nil {
				ref := MemoryProvenanceRef{ItemID: "dream:" + aimemory.ContentHash(chosen.Title+"\x00"+chosen.Summary), ItemRevision: 1}
				for _, source := range chosen.Sources {
					if source.Trace {
						ref.TraceRefs = append(ref.TraceRefs, MemoryTraceRef{RunID: source.ID, Revision: source.Revision, Hash: source.Hash})
						continue
					}
					for _, e := range source.Evidence {
						ref.EvidenceIDs = append(ref.EvidenceIDs, e.ID)
					}
				}
				extra = append(extra, MemoryRecallItem{Type: aimemory.TypeFact, MemoryClass: "experience", Inferred: true, Summary: chosen.Title, Content: chosen.Summary, Provenance: ref})
			}
		}
		items := append(extra, facts.Items...)
		facts.Items = nil
		facts.TokenEstimate = 0
		for _, item := range items {
			tokens := (len(item.Summary) + len(item.Content) + 3) / 4
			if facts.TokenEstimate+tokens > request.MaxTokens {
				continue
			}
			facts.Items = append(facts.Items, item)
			facts.TokenEstimate += tokens
			if len(facts.Items) >= request.Limit {
				break
			}
		}
		facts.ReturnedCount = len(facts.Items)
		return nil
	})
	if err != nil {
		return MemoryRecallResponse{}, err
	}
	return facts, nil
}
