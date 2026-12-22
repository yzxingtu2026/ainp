package memory

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/runtimecontext"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
)

type recallPlan struct {
	sql     string
	filters []any
	dated   bool
	n       aimemory.Namespace
}

func (p recallPlan) args(extra ...any) []any {
	return append(p.filters[:len(p.filters):len(p.filters)], extra...)
}

func planRecall(r MemoryRecallRequest, n aimemory.Namespace, snapshot runtimecontext.TimeSnapshot) recallPlan {
	// No status or expiry gate: every non-forgotten, normal-sensitivity memory
	// is recallable and carries status/expired metadata for the model to weigh.
	// User deletion/clear (forgotten_at) and privacy (sensitivity) still apply.
	p := recallPlan{n: n, sql: `WITH visible AS (SELECT i.* FROM ai_memory_items i
 WHERE i.tenant_id=? AND i.user_id=? AND i.forgotten_at IS NULL AND i.sensitivity='normal'
 AND (i.agent_id IS NULL OR i.agent_id=?) AND i.project_id IS NOT DISTINCT FROM ?`,
		filters: []any{n.UserID, n.AgentID, n.ProjectID}}
	if n.ProjectID != nil {
		p.sql += ` AND EXISTS (SELECT 1 FROM ai_memory_project_grants g
        WHERE g.tenant_id=i.tenant_id AND g.user_id=i.user_id AND g.project_id=i.project_id AND g.revoked_at IS NULL)`
	}
	if len(r.Types) > 0 {
		p.sql += " AND i.type IN ?"
		p.filters = append(p.filters, r.Types)
	}
	if r.DateFrom == nil && r.DateTo == nil {
		for _, word := range []string{"昨天", "上个月", "上月", "yesterday", "last month"} {
			if strings.Contains(strings.ToLower(r.Query), word) {
				d, err := runtimecontext.ResolveRelativeDate(snapshot, strings.ReplaceAll(word, " ", "_"))
				if err == nil {
					r.DateFrom, r.DateTo = &d.StartUTC, &d.EndUTC
				}
				break
			}
		}
	}
	loc, _ := time.LoadLocation(snapshot.Timezone)
	// Day precision is a civil date. Exact times and ranges are UTC instants.
	if r.DateFrom != nil {
		p.sql += ` AND (CASE WHEN i.occurred_at IS NOT NULL AND i.date_precision IN ('exact_time','range') THEN coalesce(i.occurred_end_at,i.occurred_at)>=? ELSE i.local_date>=?::date END)`
		p.filters = append(p.filters, r.DateFrom, r.DateFrom.In(loc).Format(time.DateOnly))
	}
	if r.DateTo != nil {
		p.sql += ` AND (CASE WHEN i.occurred_at IS NOT NULL AND i.date_precision IN ('exact_time','range') THEN i.occurred_at<? ELSE i.local_date<?::date END)`
		p.filters = append(p.filters, r.DateTo, r.DateTo.In(loc).Format(time.DateOnly))
	}
	p.dated = r.DateFrom != nil || r.DateTo != nil
	p.sql += ")"
	return p
}

// Use the platform Han bigram tokenizer only. Query semantics belong to the
// model (agent reformulation, topic selection, embeddings), not a domain
// vocabulary baked into the platform.
func recallTerms(query string) string {
	b, _ := json.Marshal(aitool.LexicalTerms(query))
	return string(b)
}

func (p recallPlan) routes(ctx context.Context, s *MemoryRetrievalService, db tenantdata.TenantDatabase, r MemoryRecallRequest) []recallRoute {
	var routes []recallRoute
	add := func(name, sql string, args ...any) {
		routes = append(routes, recallRoute{name, func() ([]recallHit, error) {
			return tenantdata.TenantRaw[recallHit](db, p.sql+sql, p.args(args...)...)
		}})
	}
	expAllowed := false
	if r.IncludeExperience || r.ExperienceOnly || r.Revisions != nil {
		if t, ok := runtimecontext.FromContext(ctx); ok {
			expAllowed = experienceVisible(ctx, s.db.WithContext(ctx), t.PrincipalID, p.n, t)
		}
	}
	if r.Revisions != nil {
		itemRefs := map[string]uint64{}
		dreamWant := map[string]bool{}
		for id, rev := range r.Revisions {
			if strings.HasPrefix(id, dreamRefPrefix) {
				dreamWant[id] = true
			} else {
				itemRefs[id] = rev
			}
		}
		refs, _ := json.Marshal(itemRefs)
		add("references", ` SELECT id,revision,1 AS score FROM visible JOIN jsonb_each_text(?::jsonb) ref ON id=ref.key AND (ref.value='0' OR revision=ref.value::bigint)`, string(refs))
		if len(dreamWant) > 0 && expAllowed {
			routes = append(routes, recallRoute{"experience_references", func() ([]recallHit, error) {
				notes, err := experienceNotes(ctx, s.db.WithContext(ctx), p.n)
				if err != nil {
					return nil, err
				}
				var hits []recallHit
				for _, note := range notes {
					if id := dreamRefID(note); dreamWant[id] {
						hits = append(hits, recallHit{ID: id, Revision: 1, Score: 1})
					}
				}
				return hits, nil
			}})
		}
		return routes
	}
	if r.ExperienceOnly {
		if expAllowed {
			routes = append(routes, recallRoute{"experience", func() ([]recallHit, error) {
				return experienceHits(ctx, s.db.WithContext(ctx), p.n, r.Query)
			}})
		}
		return routes
	}
	q := strings.ToLower(r.Query)
	if q == "" || p.dated {
		add("date", ` SELECT id,revision,0.35 AS score FROM visible ORDER BY local_date DESC NULLS LAST,occurred_at DESC NULLS LAST,recorded_at DESC,id LIMIT 64`)
		if q == "" {
			return routes
		}
	}
	terms := recallTerms(q)
	add("attribute", `, terms AS (SELECT DISTINCT jsonb_array_elements_text(?::jsonb) term)
 SELECT id,revision,CASE WHEN lower(attribute_key)=? OR lower(attribute_value)=? THEN 1.2 ELSE 0.85 END score
 FROM visible WHERE attribute_key<>'' AND (lower(attribute_key) IN (SELECT term FROM terms) OR lower(attribute_value) IN (SELECT term FROM terms)
 OR (? AND type='preference' AND (attribute_key IN ('preferred_address','nickname','response_style','answer_style','language','response_language','tone') OR attribute_key ~ '(^|[_.])(address|style|tone|language|verbosity)$')))
 ORDER BY score DESC,recorded_at DESC,id LIMIT 64`, terms, q, q, r.Automatic && !p.dated)
	add("lexical", `, terms AS (SELECT DISTINCT jsonb_array_elements_text(?::jsonb) term),
 ranked AS (SELECT id,revision,
 CASE WHEN strpos(lower(summary||' '||content),?)>0 THEN 1.0 ELSE 0 END +
 ts_rank_cd(to_tsvector('simple',summary||' '||content),plainto_tsquery('simple',?),32) +
 (SELECT least(0.8,count(*)*0.20) FROM terms WHERE length(term)>1 AND strpos(lower(summary||' '||content),term)>0) score
 FROM visible)
 SELECT * FROM ranked WHERE score>0 ORDER BY score DESC,id LIMIT 64`, terms, q, q)
	// Missing or stale projections cannot disable the canonical lexical route.
	add("fts", `, words AS (SELECT DISTINCT plainto_tsquery('simple',term) q FROM jsonb_array_elements_text(?::jsonb) term WHERE length(term)>1)
 SELECT v.id,v.revision,least(0.8,sum(ts_rank_cd(to_tsvector('simple',f.search_text),words.q,32))) AS score
 FROM words JOIN ai_memory_projections f ON to_tsvector('simple',f.search_text) @@ words.q
 JOIN visible v ON f.tenant_id=v.tenant_id AND f.user_id=v.user_id AND f.item_id=v.id AND f.item_revision=v.revision
 WHERE f.kind='fts' AND f.status='ready' AND f.content_hash=encode(sha256(convert_to(v.summary||chr(10)||v.content,'UTF8')),'hex')
 GROUP BY v.id,v.revision ORDER BY score DESC,v.id LIMIT 64`, terms)
	add("entity", ` SELECT id,revision,0.7 AS score FROM visible
 WHERE length(attribute_value)>=2 AND strpos(?,lower(attribute_value))>0
 OR EXISTS (SELECT 1 FROM regexp_matches(?, '[a-z0-9][a-z0-9_.-]{1,63}', 'g') m
 WHERE strpos(lower(summary||' '||content),m[1])>0)
 ORDER BY length(attribute_value) DESC,id LIMIT 64`, q, q)
	routes = append(routes, recallRoute{"vector_index_unavailable", func() ([]recallHit, error) { return p.vector(ctx, s, db, r.Query) }})
	if r.IncludeExperience && expAllowed {
		routes = append(routes, recallRoute{"experience", func() ([]recallHit, error) {
			return experienceHits(ctx, s.db.WithContext(ctx), p.n, r.Query)
		}})
	}
	if r.SelectTopics != nil {
		routes = append(routes, recallRoute{"topic_selection", func() ([]recallHit, error) {
			files, err := r.SelectTopics(ctx)
			var hits []recallHit
			for _, f := range files {
				if f.ItemID != "" && f.ItemRevision > 0 {
					hits = append(hits, recallHit{f.ItemID, f.ItemRevision, 0.95})
				}
			}
			return hits, err
		}})
	}
	return routes
}

var errEmbeddingProvenance = errors.New("embedding_provenance")

func (p recallPlan) vector(ctx context.Context, s *MemoryRetrievalService, db tenantdata.TenantDatabase, query string) ([]recallHit, error) {
	const projections = ` FROM visible v JOIN ai_memory_projections p ON p.tenant_id=v.tenant_id AND p.user_id=v.user_id
 AND p.item_id=v.id AND p.item_revision=v.revision AND p.kind='vector' AND p.status='ready'
 WHERE p.model_alias=? AND p.deployment_id<>'' AND p.dimensions>0 AND p.vector_json IS NOT NULL`
	meta, err := tenantdata.TenantRaw[MemoryProjection](db, p.sql+" SELECT p.model_alias,p.deployment_id,p.dimensions"+projections+" ORDER BY p.updated_at DESC,p.id LIMIT 1", p.args(memoryEmbeddingAlias)...)
	if err != nil || len(meta) == 0 || s.embeddings == nil {
		return nil, errors.New("no usable vector index")
	}
	m := meta[0]
	bounded, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	resp, err := s.embeddings.Embed(bounded, aimodelruntime.EmbeddingRequest{ModelAlias: m.ModelAlias, Dimensions: &m.Dimensions, Inputs: []aimodelruntime.EmbeddingItem{{ID: "query", Text: query}}, Purpose: aimodelruntime.EmbeddingPurposeMemory, Preprocessing: aimodelruntime.EmbeddingPreprocessingCosineNorm, TimeoutMS: 2000})
	if err != nil || resp == nil || resp.Model.Alias != m.ModelAlias || resp.Model.DeploymentID != m.DeploymentID || resp.Dimensions != m.Dimensions || len(resp.Vectors) != 1 || resp.Vectors[0].ID != "query" || len(resp.Vectors[0].Vector) != m.Dimensions {
		return nil, errEmbeddingProvenance
	}
	return tenantdata.TenantRaw[recallHit](db, p.sql+`, vectors AS MATERIALIZED (SELECT v.id,v.revision,p.vector_json`+projections+`
 AND p.deployment_id=? AND p.dimensions=? AND jsonb_array_length(p.vector_json)=p.dimensions
 AND p.content_hash=encode(sha256(convert_to(v.summary||chr(10)||v.content,'UTF8')),'hex')),
 ranked AS (SELECT id,revision,1-(vector_json::text::public.vector OPERATOR(public.<=>) ?::public.vector) score FROM vectors)
 SELECT * FROM ranked WHERE score BETWEEN 0.68 AND 1.00001 ORDER BY score DESC,id LIMIT 64`, p.args(memoryEmbeddingAlias, m.DeploymentID, m.Dimensions, database.PGVector(resp.Vectors[0].Vector))...)
}
