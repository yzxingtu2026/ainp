package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

func invalidPlan(reason string) error { return fmt.Errorf("%w: %s", errInvalidPlan, reason) }

// clampDreamPlan applies resource soft caps only, guarding against oversized
// model output. Semantic constraints (real changed sources, legal kinds,
// correct ordinals, topic/stage coverage) live in the consolidation prompt;
// operations the apply layer cannot safely resolve are skipped individually,
// never rejected as a whole plan.
func clampDreamPlan(plan dreamPlan) dreamPlan {
	if len(plan.Operations) > 100 {
		plan.Operations = plan.Operations[:100]
	}
	for i := range plan.Operations {
		op := &plan.Operations[i]
		if utf8.RuneCountInString(op.Title) > 128 {
			op.Title = string([]rune(op.Title)[:128])
		}
		if utf8.RuneCountInString(op.Summary) > 1024 {
			op.Summary = string([]rune(op.Summary)[:1024])
		}
	}
	return plan
}

func validDreamKind(kind string) bool {
	switch kind {
	case "topic", "stage", "progress", "decision", "profile", "preference", "success", "failure":
		return true
	}
	return false
}

// resolveOpSources keeps only in-range, distinct source ordinals. Hallucinated
// or duplicated references drop out per operation; they never panic and never
// reject the rest of the plan.
func (b dreamBatch) resolveOpSources(sources []int) ([]dreamFact, []dreamTrace) {
	total := len(b.facts) + len(b.traces)
	seen := map[int]bool{}
	var facts []dreamFact
	var traces []dreamTrace
	for _, idx := range sources {
		if idx < 1 || idx > total || seen[idx] {
			continue
		}
		seen[idx] = true
		if idx > len(b.facts) {
			traces = append(traces, b.traces[idx-len(b.facts)-1])
		} else {
			facts = append(facts, b.facts[idx-1])
		}
	}
	return facts, traces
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
			return "", invalidPlan("model response did not complete")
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
		if !errors.Is(err, errInvalidPlan) {
			err = errors.New("dream invocation failed")
		}
	} else if len(body) > maxNativeTopicBytes {
		err = invalidPlan("plan exceeds size budget")
	} else if strictJSON([]byte(body), &plan) != nil {
		err = invalidPlan("plan is not strict schema JSON")
	} else {
		plan = clampDreamPlan(plan)
	}
	usage, _ := json.Marshal(response.Usage)
	attrs := []any{"mode", b.mode, "items", len(b.facts), "traces", len(b.traces), "elapsed_ms", time.Since(started).Milliseconds(), "failed", err != nil, "invocation_id", response.InvocationID, "usage", string(usage)}
	if err != nil {
		attrs = append(attrs, "reason", err.Error())
	}
	logging.Info(ctx, "memory dream invocation", attrs...)
	return plan, response.InvocationID, err
}

func (b dreamBatch) note(op dreamOperation, facts []dreamFact, traces []dreamTrace, invocation string, now time.Time) MemoryDreamNote {
	refs := make([]DreamSource, 0, len(facts)+len(traces))
	corroborated := true
	hasFact := len(facts) > 0
	last := time.Time{}
	for _, t := range traces {
		refs = append(refs, t.Source)
		if t.Latest.After(last) {
			last = t.Latest
		}
		// A trajectory is process evidence, not an independent user
		// session; it neither adds nor removes corroboration.
	}
	for _, f := range facts {
		refs = append(refs, f.Source)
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
		ttl := b.policy.ExperienceTTL()
		if !hasFact {
			// Self-reflection grounded only in a trajectory stays derived and
			// expires; the user can review or delete it, and later user
			// feedback re-grounds the lesson at higher confidence.
			n.Confidence = "derived"
			expires := last.Add(ttl)
			n.ExpiresAt = &expires
		} else {
			n.Confidence = "observed"
			if corroborated {
				n.Confidence = "confirmed"
			} else {
				expires := last.Add(ttl)
				n.ExpiresAt = &expires
			}
		}
	}
	return n
}
