package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	"github.com/yzxingtu2026/ainp/platform/framework/prompt"
	"github.com/yzxingtu2026/ainp/platform/framework/runtimecontext"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/conversation"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/memory"
)

// Include authorization, parallel SQL routes, hydration and evidence checks.
// Measure cold connections without evicting the server's shared buffer cache.
func TestMemoryEvaluationLatencyPostgres(t *testing.T) {
	db, ctx := memoryFixture0110(t)
	applyTestMigration(t, db, "0108_memory_read.sql")
	applyTestMigration(t, db, "0111_memory_retirement.sql")
	evaluationExec(t, db, `INSERT INTO ai_memory_items(id,tenant_id,user_id,type,status,summary,content,confidence,sensitivity,importance,revision,date_precision,observed_at,recorded_at,created_at,updated_at)
 SELECT 'perf-'||g,'tenant-a','user-a','fact','active','库存流水',CASE WHEN g=1 THEN '青鸟计划采用蓝色方案' ELSE '库存流水'||g END,
 0.9,'normal',CASE WHEN g=1 THEN 1 ELSE 95 END,1,'unknown',now(),now()-interval '1 minute'*(1001-g),now(),now() FROM generate_series(1,1000) g`)
	snap, err := runtimecontext.NewTimeSnapshot(time.Now().UTC(), "Asia/Shanghai", "user_preference")
	if err != nil {
		t.Fatal(err)
	}
	ctx = runtimecontext.WithTrusted(ctx, &runtimecontext.TrustedRuntimeContext{TenantID: "tenant-a", PrincipalID: "user-a", AgentID: "agent-a", RunID: "perf", Time: snap, AutoMemoryEnabled: true})
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(16)
	service := memory.NewMemoryRetrievalService(db, nil)
	for _, phase := range []struct {
		name string
		idle int
	}{{"cold_connections", 0}, {"warm_pool", 16}} {
		pool.SetMaxIdleConns(phase.idle)
		var elapsed [100]time.Duration
		var workers sync.WaitGroup
		for worker := range 4 {
			workers.Go(func() {
				for i := worker; i < len(elapsed); i += 4 {
					start := time.Now()
					got, err := service.Retrieve(ctx, memory.MemoryRecallRequest{AgentID: "agent-a", Query: "青鸟计划", Limit: 5, MaxTokens: recallBudget, NormalOnly: true})
					elapsed[i] = time.Since(start)
					if err != nil || len(got.Items) != 1 || got.Items[0].ID != "perf-1" || got.Degraded && got.DegradeReason != "vector_index_unavailable" {
						t.Errorf("SAMPLE %s/%d missing target or unexpected degradation: %s %T", phase.name, i, got.DegradeReason, err)
					}
				}
			})
		}
		workers.Wait()
		p95 := memoryP95(elapsed[:])
		t.Logf("METRIC db=%s n=100 rows=1000 concurrent=4 top_k=5 p95_us=%d", phase.name, p95.Microseconds())
		if p95 > 300*time.Millisecond {
			t.Errorf("%s exceeds database recall budget", phase.name)
		}
	}
}

type evaluationEmbedding struct {
	adapter aimodelruntime.EmbeddingAdapter
	model   *aimodel.ResolvedModel
}

func (e evaluationEmbedding) Embed(ctx context.Context, r aimodelruntime.EmbeddingRequest) (*aimodelruntime.EmbeddingResponse, error) {
	return e.adapter.Embed(ctx, aimodelruntime.EmbeddingAdapterRequest{Model: e.model, Request: r})
}
func TestMemoryEvaluationEmbeddingLive(t *testing.T) {
	cfg, ok := liveLLMFromEnv("AINP_TEST_EMBEDDING_", aimodel.ProtocolOpenAICompatible)
	if !ok {
		t.Skip("live embedding variables are incomplete")
	}
	db, ctx := memoryFixture0110(t)
	applyTestMigration(t, db, "0108_memory_read.sql")
	applyTestMigration(t, db, "0111_memory_retirement.sql")
	e := evaluationEmbedding{aimodelruntime.NewOpenAICompatibleEmbeddingAdapter(nil), &aimodel.ResolvedModel{ModelType: aimodel.ModelTypeEmbedding, Protocol: cfg.protocol, DeploymentID: "evaluation", RemoteModelID: cfg.model, Credential: cfg.apiKey, BaseURL: cfg.baseURL}}
	bounded, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	const text = "林间步道的维护记录"
	start := time.Now()
	response, err := e.Embed(bounded, aimodelruntime.EmbeddingRequest{ModelAlias: "default", Inputs: []aimodelruntime.EmbeddingItem{{ID: "vector", Text: text}}, Purpose: aimodelruntime.EmbeddingPurposeMemory, Preprocessing: aimodelruntime.EmbeddingPreprocessingCosineNorm})
	if err != nil {
		t.Fatal(liveErrorDiagnostic(err))
	}
	vector, err := json.Marshal(response.Vectors[0].Vector)
	if err != nil {
		t.Fatal(err)
	}
	usage, _ := json.Marshal(response.Usage)
	t.Logf("USAGE embedding=%q dimensions=%d latency_ms=%d usage=%s", cfg.model, response.Dimensions, time.Since(start).Milliseconds(), usage)
	// The paraphrase shares no bigrams with the canonical embedding input.
	evaluationExec(t, db, `INSERT INTO ai_memory_items(id,tenant_id,user_id,type,status,summary,content,confidence,sensitivity,importance,revision,date_precision,observed_at,recorded_at,created_at,updated_at)
 VALUES('trail','tenant-a','user-a','fact','active',?,?,1,'normal',50,1,'unknown',now(),now(),now(),now())`, text, text)
	evaluationExec(t, db, `INSERT INTO ai_memory_projections(id,tenant_id,user_id,item_id,kind,status,item_revision,content_hash,model_alias,deployment_id,dimensions,vector_json,created_at,updated_at)
 SELECT 'vector',tenant_id,user_id,id,'vector','ready',revision,encode(sha256(convert_to(summary||chr(10)||content,'UTF8')),'hex'),'default','evaluation',?,?,now(),now() FROM ai_memory_items WHERE id='trail'`, response.Dimensions, string(vector))
	snap, err := runtimecontext.NewTimeSnapshot(time.Now().UTC(), "Asia/Shanghai", "user_preference")
	if err != nil {
		t.Fatal(err)
	}
	trusted := runtimecontext.WithTrusted(bounded, &runtimecontext.TrustedRuntimeContext{TenantID: "tenant-a", PrincipalID: "user-a", AgentID: "agent-a", RunID: "embedding", Time: snap, AutoMemoryEnabled: true})
	req := memory.MemoryRecallRequest{AgentID: "agent-a", Query: "森林小径养护日志", Limit: 5, NormalOnly: true}
	negative, err := memory.NewMemoryRetrievalService(db, nil).Retrieve(trusted, req)
	if err != nil || len(negative.Items) != 0 {
		t.Fatal("negative lexical control failed")
	}
	result, err := memory.NewMemoryRetrievalService(db, e).Retrieve(trusted, req)
	if err != nil || result.Degraded || len(result.Items) != 1 || result.Items[0].ID != "trail" {
		t.Fatalf("live vector recall: %s %s", liveErrorDiagnostic(err), result.DegradeReason)
	}
}

func TestMemoryEvaluationStreamsLive(t *testing.T) {
	if err := prompt.LoadDir("../prompts"); err != nil {
		t.Fatal(err)
	}
	for _, spec := range []struct{ name, prefix, protocol string }{
		{"compatible", "AINP_TEST_LLM_", aimodel.ProtocolOpenAICompatible},
		{"anthropic", "AINP_TEST_LLM_RESPONSES_", aimodel.ProtocolAnthropic},
		{"responses", "AINP_TEST_LLM_OPENAI_RESPONSES_", aimodel.ProtocolOpenAI},
	} {
		t.Run(spec.name, func(t *testing.T) {
			cfg, ok := liveLLMFromEnv(spec.prefix, spec.protocol)
			if !ok {
				t.Skip("live stream variables are incomplete")
			}
			m := newObservedLiveModel(t, cfg)
			view, refs := conversation.RenderMemoryView([]conversation.MemoryRecallItem{{Content: "我的项目代号是 cedar-513", Provenance: conversation.MemoryProvenanceRef{ItemID: "project", ItemRevision: 1}}}, nil, recallBudget)
			if len(refs) != 1 {
				t.Fatal("missing memory view")
			}
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			calls, finished := 0, 0
			start := time.Now()
			var answer strings.Builder
			_, err := einoadapter.RunAgentTurn(ctx, m, aimodelruntime.GenerateRequest{ModelAlias: "live-regression", Messages: []aimodelruntime.Message{liveText(aimodelruntime.RoleUser, "我的项目代号是什么？只回答代号。")}}, nil, einoadapter.MiddlewareConfig{ContextWindowTokens: 8192, MemoryRecall: func(context.Context, string) (string, error) { calls++; return view, nil }}, einoadapter.TurnCallbacks{
				AfterModel: func(_ context.Context, r aimodelruntime.GenerateResponse) error {
					if r.FinishReason == aimodelruntime.FinishCompleted {
						finished++
					}
					for _, o := range r.Output {
						if o.Type == aimodelruntime.PartOutputText {
							answer.WriteString(o.Text)
						}
					}
					usage, _ := json.Marshal(r.Usage)
					t.Logf("USAGE protocol=%s model=%q turn_ms=%d usage=%s", spec.protocol, cfg.model, time.Since(start).Milliseconds(), usage)
					return nil
				}, ExecuteTool: func(context.Context, aimodelruntime.OutputItem) error { return fmt.Errorf("unexpected tool") }})
			if err != nil || calls != 1 || finished != 1 || !strings.Contains(answer.String(), "cedar-513") {
				t.Fatalf("memory stream calls=%d completed=%d err=%s", calls, finished, liveErrorDiagnostic(err))
			}
		})
	}
}
