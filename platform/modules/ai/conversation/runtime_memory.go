package conversation

import (
	"context"
	"encoding/json"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	"github.com/yzxingtu2026/ainp/platform/framework/logging"
	"github.com/yzxingtu2026/ainp/platform/framework/prompt"
	"github.com/yzxingtu2026/ainp/platform/framework/runtimecontext"
	agentpkg "github.com/yzxingtu2026/ainp/platform/modules/ai/agent"
)

// Use the outer request context, before ADK attaches its session event sink.
// The injected section is transient, so every turn re-renders the full authorized
// set (prior receipts plus the latest tool batch) instead of skipping prior refs.
func (s *AgentRuntimeService) memoryView(ctx context.Context, run *AgentRun, version agentpkg.AgentVersion, model einoadapter.RuntimeModel, messages []aimodelruntime.Message, remaining int) func(context.Context, string) (string, error) {
	trusted, ok := runtimecontext.FromContext(ctx)
	var policy aimemory.Policy
	if !ok || !trusted.AutoMemoryEnabled || s.memoryRetriever == nil || json.Unmarshal(version.MemoryPolicy, &policy) != nil || !policy.Enabled || policy.Validate() != nil {
		return nil
	}
	budget := min(policy.MaxRecallTokens, remaining-32)
	if budget <= 0 {
		return nil
	}
	var calls []string
	for i := len(messages) - 1; i >= 0 && messages[i].Role == aimodelruntime.RoleTool; i-- {
		for _, part := range messages[i].Content {
			if part.Type == aimodelruntime.PartToolResult {
				calls = append(calls, part.ToolCallID)
			}
		}
	}
	automatic := run.ModelCalls == 0 && len(calls) == 0 && len(run.MemoryRecallRefs) <= 2
	if !automatic && len(calls) == 0 {
		return nil
	}
	used := false
	return func(_ context.Context, query string) (string, error) {
		if used {
			return "", nil
		}
		used = true
		bounded, cancel := context.WithTimeout(ctx, 6*time.Second)
		defer cancel()
		var prior []MemoryProvenanceRef
		if len(run.MemoryRecallRefs) > 0 && json.Unmarshal(run.MemoryRecallRefs, &prior) != nil {
			return "", nil
		}
		priorRevisions := map[string]uint64{}
		for _, ref := range prior {
			if ref.ItemID != "" && ref.ItemRevision > priorRevisions[ref.ItemID] {
				priorRevisions[ref.ItemID] = ref.ItemRevision
			}
		}
		req := MemoryRecallRequest{Automatic: automatic, IncludeExperience: true, AgentID: trusted.AgentID, Types: []aimemory.ItemType{aimemory.TypePreference, aimemory.TypeFact, aimemory.TypeEvent}, Limit: policy.MaxRecallItems, MaxTokens: budget, NormalOnly: true}
		var items []MemoryRecallItem
		if automatic {
			req.Query = query
			if s.nativeMemory != nil && s.nativeMemoryStore != nil && s.nativeMemoryAuth != nil {
				req.SelectTopics = func(c context.Context) ([]aimemory.File, error) {
					c, stop := context.WithTimeout(c, 4*time.Second)
					defer stop()
					agent := trusted.AgentID
					n, err := s.nativeMemoryAuth.Resolve(c, &agent, trusted.MemoryProjectID)
					if err != nil {
						return nil, err
					}
					return einoadapter.SelectMemoryTopics(c, einoadapter.NativeMemoryConfig{Backend: s.nativeMemory, Store: s.nativeMemoryStore, Namespace: n, SessionID: run.ConversationID, Model: model.EinoModel()}, query, policy.MaxRecallItems)
				}
			}
			response, err := s.memoryRetriever(bounded, req)
			if err != nil {
				logging.Warn(ctx, "memory recall unavailable", "run_id", run.ID)
				return "", nil
			}
			items = response.Items
			// The view is transient, so re-hydrate prior authorizations every turn
			// rather than relying on them surviving in canonical history.
			if len(priorRevisions) > 0 {
				req.Query, req.SelectTopics, req.Revisions, req.Automatic = "", nil, priorRevisions, false
				req.Limit = max(policy.MaxRecallItems, len(priorRevisions))
				if extra, err := s.memoryRetriever(bounded, req); err == nil {
					items = append(items, extra.Items...)
				}
			}
		} else {
			req.Revisions, req.ToolCallIDs = priorRevisions, calls
			req.Limit = max(policy.MaxRecallItems, len(priorRevisions)+len(calls))
			response, err := s.memoryRetriever(bounded, req)
			if err != nil {
				logging.Warn(ctx, "memory recall unavailable", "run_id", run.ID)
				return "", nil
			}
			items = response.Items
		}
		section, refs := ComposeMemoryView(items, prior, budget)
		if section == "" {
			return "", nil
		}
		body, _ := json.Marshal(refs)
		previous := run.MemoryRecallRefs
		if len(previous) == 0 {
			previous = json.RawMessage("[]")
		}
		// One durable compare-and-swap also covers duplicate callbacks, recovery
		// and confirmation resumes. Never send an unaccounted reference.
		res := s.db.WithContext(bounded).Model(&AgentRun{}).Where("id=? AND user_id=? AND status='running' AND lease_owner=? AND memory_recall_refs=?::jsonb", run.ID, run.UserID, run.LeaseOwner, string(previous)).UpdateColumn("memory_recall_refs", json.RawMessage(body))
		if res.Error != nil || res.RowsAffected != 1 {
			logging.Warn(ctx, "memory receipt unavailable", "run_id", run.ID)
			return "", nil
		}
		run.MemoryRecallRefs = body
		if run.ContextSnapshotID != nil {
			if err := s.attachMemoryRecallRefs(bounded, *run.ContextSnapshotID, body); err != nil {
				logging.Warn(ctx, "memory snapshot references unavailable", "run_id", run.ID)
			}
		}
		logging.Info(ctx, "memory reference injected", "run_id", run.ID, "items", len(refs), "extra_tokens_estimate", (len(section)+3)/4)
		return section, nil
	}
}

// ComposeMemoryView renders the whole authorized set into the current (transient)
// view on every turn, while the durable receipt only unions provenance refs.
// Cross-turn skipping would hide memories from the final answer turn because the
// injected section never enters canonical history.
func ComposeMemoryView(items []MemoryRecallItem, prior []MemoryProvenanceRef, budget int) (string, []MemoryProvenanceRef) {
	section, refs := RenderMemoryView(items, nil, budget)
	return section, mergeMemoryRefs(prior, refs)
}

func mergeMemoryRefs(prior, next []MemoryProvenanceRef) []MemoryProvenanceRef {
	merged := append([]MemoryProvenanceRef(nil), prior...)
	index := make(map[string]int, len(merged))
	for i, ref := range merged {
		index[ref.ItemID] = i
	}
	for _, ref := range next {
		if i, ok := index[ref.ItemID]; ok {
			if ref.ItemRevision > merged[i].ItemRevision {
				merged[i] = ref
			}
			continue
		}
		index[ref.ItemID] = len(merged)
		merged = append(merged, ref)
	}
	return merged
}

func (s *AgentRuntimeService) attachMemoryRecallRefs(ctx context.Context, id string, refs json.RawMessage) error {
	return s.db.WithContext(ctx).Model(&ContextSnapshot{}).Where("id=? AND memory_recall_refs <@ ?::jsonb", id, string(refs)).UpdateColumn("memory_recall_refs", refs).Error
}

// RenderMemoryView includes the wrapper and JSON overhead in the same token
// budget as the payload. The full evidence list remains in the receipt only.
func RenderMemoryView(items []MemoryRecallItem, prior []MemoryProvenanceRef, budget int) (string, []MemoryProvenanceRef) {
	seen := map[string]uint64{}
	for _, ref := range prior {
		seen[ref.ItemID] = ref.ItemRevision
	}
	var payload, expPayload []map[string]any
	var refs []MemoryProvenanceRef
	var section, expSection string
	for _, item := range items {
		ref := item.Provenance
		if ref.ItemID == "" || ref.ItemRevision <= seen[ref.ItemID] {
			continue
		}
		entry := map[string]any{"id": ref.ItemID, "revision": ref.ItemRevision, "type": item.Type, "inferred": item.Inferred, "memory_class": item.MemoryClass, "content": item.Content}
		if item.Status != "" {
			entry["status"] = item.Status
		}
		if item.Expired {
			entry["expired"] = true
		}
		if item.ValidFrom != nil {
			entry["valid_from"] = item.ValidFrom
		}
		if item.Summary != item.Content {
			entry["summary"] = item.Summary
		}
		if item.Confidence != "" {
			entry["confidence"] = item.Confidence
		}
		if item.LocalDate != nil {
			entry["local_date"] = item.LocalDate.Format(time.DateOnly)
		}
		if item.OccurredAt != nil {
			entry["occurred_at"] = item.OccurredAt
			entry["occurred_end_at"] = item.OccurredEndAt
			entry["occurred_timezone"] = item.OccurredTimezone
		}
		entry["date_precision"] = item.DatePrecision
		experience := item.MemoryClass == "experience"
		template, candidate := "ai/untrusted-user-memory", append(payload, entry)
		other := expSection
		if experience {
			template, candidate = "ai/personal-experience-memory", append(expPayload, entry)
			other = section
		}
		body, _ := json.Marshal(candidate)
		rendered := prompt.Render(template, map[string]any{"Payload": string(body)})
		if (len(other)+len(rendered)+3)/4 > budget {
			continue
		}
		if experience {
			expPayload, expSection = candidate, rendered
		} else {
			payload, section = candidate, rendered
		}
		seen[ref.ItemID] = ref.ItemRevision
		refs = append(refs, ref)
	}
	return expSection + section, refs
}
