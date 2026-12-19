package memory

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	"github.com/yzxingtu2026/ainp/platform/framework/logging"
	"github.com/yzxingtu2026/ainp/platform/framework/prompt"
)

type dreamPlan struct {
	Operations []dreamOperation `json:"operations"`
}
type dreamOperation struct {
	Operation string `json:"operation"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Summary   string `json:"summary"`
	Sources   []int  `json:"sources"`
}

func consolidationPlanSchema() json.RawMessage {
	return json.RawMessage(`{"type":"object","additionalProperties":false,"required":["operations"],"properties":{"operations":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["operation","kind","title","summary","sources"],"properties":{"operation":{"type":"string","enum":["summary","duplicate","conflict"]},"kind":{"type":"string","enum":["topic","stage","progress","decision","profile","preference","success","failure"]},"title":{"type":"string"},"summary":{"type":"string"},"sources":{"type":"array","items":{"type":"integer"}}}}}}}`)
}

var errInvalidPlan = errors.New("invalid dream plan")

func validateDreamPlan(plan dreamPlan, facts []dreamFact, traces []dreamTrace) error {
	if len(plan.Operations) > 100 {
		return errInvalidPlan
	}
	total := len(facts) + len(traces)
	var stage, topic bool
	for _, op := range plan.Operations {
		if strings.TrimSpace(op.Title) == "" || strings.TrimSpace(op.Summary) == "" || utf8.RuneCountInString(op.Title) > 128 || utf8.RuneCountInString(op.Summary) > 1024 || UnsafeMemoryText(op.Title+"\n"+op.Summary) || len(op.Sources) == 0 || len(op.Sources) > total {
			return errInvalidPlan
		}
		seen := map[int]bool{}
		changed := false
		factRefs := 0
		for _, idx := range op.Sources {
			if idx < 1 || idx > total || seen[idx] {
				return errInvalidPlan
			}
			seen[idx] = true
			if idx > len(facts) {
				t := traces[idx-len(facts)-1]
				changed = changed || t.Source.Hash != t.CursorHash
				switch op.Kind {
				case "success", "failure", "stage", "topic", "progress", "decision":
				default:
					// Personal preferences and profile traits require the
					// user's own statements, never a trajectory alone.
					return errInvalidPlan
				}
				continue
			}
			factRefs++
			f := facts[idx-1]
			changed = changed || f.Source.Hash != f.CursorHash
			switch op.Kind {
			case "success", "failure":
			case "preference", "profile":
				if f.Type != aimemory.TypePreference && f.SupersedesItemID == nil {
					return errInvalidPlan
				}
			case "stage", "topic", "progress", "decision":
			default:
				return errInvalidPlan
			}
		}
		if (op.Kind == "success" || op.Kind == "failure") && factRefs == 0 {
			// Success and failure experiences must stay grounded in the
			// user's own feedback; a trajectory alone is process evidence.
			return errInvalidPlan
		}
		if !changed {
			return errInvalidPlan
		}
		switch op.Operation {
		case "summary":
			// A topic summarizes cross-session facts and stays anchored to
			// at least one of them; a lone trajectory is a stage, not a topic.
			if op.Kind == "topic" && factRefs == 0 {
				return errInvalidPlan
			}
			topic = topic || op.Kind == "topic"
			stage = stage || op.Kind == "stage"
		case "duplicate", "conflict":
			if len(op.Sources) != 2 || op.Kind != "topic" || factRefs != 2 {
				return errInvalidPlan
			}
		default:
			return errInvalidPlan
		}
	}
	if !stage || len(facts) > 0 && !topic {
		return errInvalidPlan
	}
	return nil
}

func dreamInput(facts []dreamFact, traces []dreamTrace, mode string, now time.Time) string {
	rows := make([]map[string]any, 0, len(facts)+len(traces))
	for i, f := range facts {
		rows = append(rows, map[string]any{"source": i + 1, "changed": f.Source.Hash != f.CursorHash, "kind": f.Type, "class": f.MemoryClass, "summary": f.Summary, "quote": f.Content, "attribute": f.AttributeKey, "value": f.AttributeValue, "correction": f.SupersedesItemID != nil, "inferred": f.Inferred, "day": dayGroupKey(f.MemoryItem), "weight": dreamWeight(f, now), "evidence_count": len(f.Source.Evidence)})
	}
	for i, t := range traces {
		row := map[string]any{"source": len(facts) + i + 1, "type": "task_trace", "changed": t.Source.Hash != t.CursorHash}
		for key, value := range t.Payload {
			row[key] = value
		}
		rows = append(rows, row)
	}
	input, _ := json.Marshal(map[string]any{"mode": mode, "trace_only": len(facts) == 0, "items": rows})
	return string(input)
}

func (s *MemoryConsolidationService) plan(ctx context.Context, b dreamBatch) (dreamPlan, string, error) {
	input := dreamInput(b.facts, b.traces, b.mode, time.Now().UTC())
	alias := b.policy.ConsolidationModelAlias
	if alias == "" {
		alias = b.policy.ExtractionModelAlias
	}
	maxTokens := int64(b.policy.MaxRecallTokens)
	temp := float64(0)
	cfg := einoadapter.NativeMemoryConfig{Backend: s.store.backend.TopicReader(), Namespace: b.namespace, Store: s.store, SessionID: b.lease.Owner}
	started := time.Now()
	var response aimodelruntime.GenerateResponse
	var plan dreamPlan
	body, err := einoadapter.RunDreamPlan(ctx, cfg, func(ctx context.Context, instructions string) (string, error) {
		value, err := s.invocations.Generate(ctx, aimodelruntime.GenerateRequest{
			ModelAlias: alias, Instructions: instructions + "\n" + prompt.MustGet("ai/memory-consolidation"),
			Messages:         []aimodelruntime.Message{{Role: aimodelruntime.RoleUser, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: input}}}},
			StructuredOutput: &aimodelruntime.StructuredOutput{Name: "memory_consolidation_plan", Strict: true, Schema: consolidationPlanSchema()},
			TimeoutMS:        60000, MaxOutputTokens: &maxTokens, Temperature: &temp, Metadata: map[string]string{"purpose": "memory_consolidation", "policy_version": b.policy.PolicyVersion, "mode": b.mode},
		})
		if err != nil {
			return "", errors.New("dream invocation failed")
		}
		var ok bool
		response, ok = asGenerateResponse(value)
		if !ok || response.FinishReason != aimodelruntime.FinishCompleted {
			return "", errInvalidPlan
		}
		var out strings.Builder
		for _, part := range response.Output {
			if part.Type == aimodelruntime.PartOutputText {
				out.WriteString(part.Text)
			}
		}
		return out.String(), nil
	})
	if err != nil {
		err = errors.New("dream invocation failed")
	} else if len(body) > maxNativeTopicBytes || strictJSON([]byte(body), &plan) != nil || validateDreamPlan(plan, b.facts, b.traces) != nil {
		err = errInvalidPlan
	}
	usage, _ := json.Marshal(response.Usage)
	logging.Info(ctx, "memory dream invocation", "mode", b.mode, "items", len(b.facts), "traces", len(b.traces), "elapsed_ms", time.Since(started).Milliseconds(), "failed", err != nil, "invocation_id", response.InvocationID, "usage", string(usage))
	return plan, response.InvocationID, err
}

func (b dreamBatch) note(op dreamOperation, invocation string, now time.Time) MemoryDreamNote {
	refs := make([]DreamSource, 0, len(op.Sources))
	corroborated := true
	hasFact := false
	last := time.Time{}
	for _, idx := range op.Sources {
		if idx > len(b.facts) {
			t := b.traces[idx-len(b.facts)-1]
			refs = append(refs, t.Source)
			if t.Latest.After(last) {
				last = t.Latest
			}
			// A trajectory is process evidence, not an independent user
			// session; it neither adds nor removes corroboration.
			continue
		}
		f := b.facts[idx-1]
		refs = append(refs, f.Source)
		hasFact = true
		if f.Latest.After(last) {
			last = f.Latest
		}
		sessions := map[string]bool{}
		for _, e := range f.Source.Evidence {
			if e.Conversation != "" {
				sessions[e.Conversation] = true
			}
		}
		// Different assertions must not corroborate each other merely because
		// the model grouped unrelated conversations into a single suggestion.
		if len(sessions) < 2 && !(op.Kind == "preference" && f.SupersedesItemID != nil) {
			corroborated = false
		}
	}
	if !hasFact {
		corroborated = false
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].ID < refs[j].ID })
	raw, _ := json.Marshal(refs)
	n := MemoryDreamNote{
		ID:     aimemory.ContentHash(op.Kind + "\x00" + op.Title + "\x00" + string(raw)),
		UserID: b.namespace.UserID, ScopeKey: scopeKey(b.namespace), Kind: op.Kind,
		Title: op.Title, Summary: op.Summary, Sources: raw, Confidence: "derived",
		PolicyVersion: b.policy.PolicyVersion, ContentHash: aimemory.ContentHash(op.Title + "\x00" + op.Summary),
		InvocationID: nullable(invocation), CreatedAt: now,
	}
	switch n.Kind {
	case "preference", "success", "failure":
		n.Confidence = "observed"
		if corroborated {
			n.Confidence = "confirmed"
		} else {
			expires := last.Add(14 * 24 * time.Hour)
			n.ExpiresAt = &expires
		}
	}
	return n
}
