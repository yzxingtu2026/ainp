package tests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	einomodel "github.com/yzxingtu2026/ainp/platform/framework/einoadapter/model"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/modelruntime"
)

type invocationRecorderFake struct {
	mu        sync.Mutex
	starts    []einoadapter.InvocationStart
	results   []einoadapter.InvocationResult
	done      chan einoadapter.InvocationResult
	startErr  error
	finishErr error
}

func (r *invocationRecorderFake) StartEinoInvocation(_ context.Context, start einoadapter.InvocationStart) (einoadapter.InvocationRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.starts = append(r.starts, start)
	if r.startErr != nil {
		return nil, r.startErr
	}
	return r, nil
}

func (r *invocationRecorderFake) Finish(_ context.Context, result einoadapter.InvocationResult) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.results = append(r.results, result)
	if r.done != nil {
		r.done <- result
	}
	return r.finishErr
}

func TestEinoInvocationCallbackUsageAndFailure(t *testing.T) {
	failed := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		if failed {
			fmt.Fprint(w, "data: {\"type\":\"response.failed\"}\n\n")
			return
		}
		fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"hello\"}\n\n")
		fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":7,\"output_tokens\":2,\"total_tokens\":9}}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()
	recorder := &invocationRecorderFake{}
	resolver := &modelResolverFake{model: &aimodel.ResolvedModel{ProviderID: "provider-1", Protocol: aimodel.ProtocolOpenAI, BaseURL: server.URL, RemoteModelID: "fixture", Credential: "fixture-key", ModelType: aimodel.ModelTypeChat, DeploymentID: "deployment-1"}}
	model, err := (einomodel.Factory{Recorder: recorder}).Resolve(context.Background(), resolver, "tenant-chat")
	if err != nil {
		t.Fatal(err)
	}
	request := einoTestRequest()
	request.Metadata = map[string]string{"agent_run_id": "run-1"}
	if _, err := model.Generate(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	stream, err := model.Stream(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	for {
		_, err := stream.Recv(context.Background())
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	stream.Close()
	failed = true
	if _, err := model.Generate(context.Background(), request); err == nil {
		t.Fatal("provider failure should be returned")
	}
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	if len(recorder.starts) != 3 || len(recorder.results) != 3 {
		t.Fatalf("expected three complete invocation facts: starts=%d results=%d", len(recorder.starts), len(recorder.results))
	}
	for i, mode := range []string{"generate", "stream", "generate"} {
		start := recorder.starts[i]
		if start.Mode != mode || start.ModelAlias != "tenant-chat" || start.ProviderID != "provider-1" || start.Metadata["agent_run_id"] != "run-1" {
			t.Fatalf("invocation %d lost model/run association: %+v", i, start)
		}
	}
	for i := 0; i < 2; i++ {
		usage := recorder.results[i].Usage
		if usage == nil || !usage.Reported || *usage.InputTokens != 7 || *usage.OutputTokens != 2 || *usage.TotalTokens != 9 {
			t.Fatalf("invocation %d lost provider usage: %+v", i, usage)
		}
	}
	if recorder.results[2].ErrorCategory != aimodelruntime.ErrorProviderUnavailable {
		t.Fatalf("failed call was not recorded: %+v", recorder.results[2])
	}
}

func TestEinoInvocationStreamOutcomeMatchesConsumer(t *testing.T) {
	response := `{"wrong":true}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":%q}\n\n", response)
		fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":11,\"output_tokens\":3,\"total_tokens\":14}}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()
	recorder := &invocationRecorderFake{}
	resolved := &aimodel.ResolvedModel{ProviderID: "provider-1", DeploymentID: "deployment-1", Protocol: aimodel.ProtocolOpenAI, BaseURL: server.URL, RemoteModelID: "fixture", Credential: "fixture-key", ModelType: aimodel.ModelTypeChat, Capabilities: aimodel.Capabilities{Features: []aimodel.Feature{aimodel.FeatureStructuredOutput}, StructuredOutputStrategies: []aimodel.StructuredOutputStrategy{aimodel.StructuredOutputOpenAIJSONSchema}}}
	model, err := (einomodel.Factory{Recorder: recorder}).New(context.Background(), einoadapter.ChatModelConfig{Model: resolved, ModelAlias: "tenant-chat"})
	if err != nil {
		t.Fatal(err)
	}
	request := einoTestRequest()
	request.StructuredOutput = &aimodelruntime.StructuredOutput{Name: "result", Schema: json.RawMessage(`{"type":"object","required":["ok"],"properties":{"ok":{"type":"boolean"}}}`), Strict: true}
	for i, want := range []struct {
		response string
		category aimodelruntime.ErrorCategory
		reason   aimodelruntime.FinishReason
	}{
		{`{"wrong":true}`, aimodelruntime.ErrorResponseMismatch, aimodelruntime.FinishError},
		{`{"ok":true}`, "", aimodelruntime.FinishCompleted},
	} {
		response = want.response
		stream, err := model.Stream(context.Background(), request)
		if err != nil {
			t.Fatal(err)
		}
		var consumerErr error
		for {
			_, consumerErr = stream.Recv(context.Background())
			if consumerErr != nil {
				break
			}
		}
		stream.Close()
		var runtimeErr *aimodelruntime.RuntimeError
		if want.category == "" {
			if consumerErr != io.EOF {
				t.Fatalf("case %d: expected clean stream, got %v", i, consumerErr)
			}
		} else if !errors.As(consumerErr, &runtimeErr) || runtimeErr.Category != want.category {
			t.Fatalf("case %d: consumer category = %v, want %s", i, consumerErr, want.category)
		}
		recorder.mu.Lock()
		if len(recorder.results) != i+1 || recorder.results[i].ErrorCategory != want.category || recorder.results[i].FinishReason != want.reason || recorder.results[i].Usage == nil || *recorder.results[i].Usage.TotalTokens != 14 {
			t.Fatalf("case %d: invocation outcome disagrees with consumer: %+v", i, recorder.results)
		}
		recorder.mu.Unlock()
	}
}

func TestEinoInvocationRecorderPersistsTenantTraceAndUsage(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	admin, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "ainp_eino_usage_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if err := admin.Exec(fmt.Sprintf(`CREATE SCHEMA %q`, schema)).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Exec(fmt.Sprintf(`DROP SCHEMA %q CASCADE`, schema)).Error })
	db, err := database.Open(dsn + " search_path=" + schema)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&ai.ModelInvocation{}); err != nil {
		t.Fatal(err)
	}
	service := modelruntime.NewInvocationService(db, nil, nil, nil)
	ctx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, Realm: auth.RealmTenant, TenantID: "tenant-eino-a", PrincipalID: "user-eino-a", SessionID: "session-eino-a", RequestID: "request-eino-a", TraceID: "trace-eino-a"})
	record, err := service.StartEinoInvocation(ctx, einoadapter.InvocationStart{ModelAlias: "tenant-chat", Mode: "stream", Metadata: map[string]string{"agent_run_id": "run-eino-a"}, ProviderID: "provider-a", DeploymentID: "deployment-a", RemoteModelID: "remote-a"})
	if err != nil {
		t.Fatal(err)
	}
	in, out, total := int64(11), int64(3), int64(14)
	first := time.Now().UTC()
	if err := record.Finish(ctx, einoadapter.InvocationResult{Usage: &aimodelruntime.Usage{InputTokens: &in, OutputTokens: &out, TotalTokens: &total, Reported: true}, FinishReason: aimodelruntime.FinishCompleted, FirstTokenAt: &first}); err != nil {
		t.Fatal(err)
	}
	tdb, err := tenantdata.TenantDB(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := tenantdata.TenantRaw[ai.ModelInvocation](tdb, "SELECT * FROM ai_model_invocations WHERE tenant_id=? AND agent_run_id=?", "run-eino-a")
	if err != nil || len(rows) != 1 {
		t.Fatalf("invocation rows=%d err=%v", len(rows), err)
	}
	row := rows[0]
	if row.Status != "completed" || row.ProviderID != "provider-a" || row.DeploymentID != "deployment-a" || row.RemoteModelID != "remote-a" || row.ModelAlias != "tenant-chat" || row.Mode != "stream" || row.RequestID != "request-eino-a" || row.TraceID != "trace-eino-a" || row.TenantID != "tenant-eino-a" || row.FirstTokenAt == nil || row.FinishedAt == nil || !row.UsageReported || *row.InputTokens != in || *row.OutputTokens != out || *row.TotalTokens != total {
		t.Fatalf("invocation fact mismatch: %+v", row)
	}
	other := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, Realm: auth.RealmTenant, TenantID: "tenant-eino-b", PrincipalID: "user-eino-b"})
	otherDB, err := tenantdata.TenantDB(other, db)
	if err != nil {
		t.Fatal(err)
	}
	otherRows, err := tenantdata.TenantRaw[ai.ModelInvocation](otherDB, "SELECT * FROM ai_model_invocations WHERE tenant_id=? AND id=?", row.ID)
	if err != nil || len(otherRows) != 0 {
		t.Fatalf("cross-tenant invocation leaked: rows=%d err=%v", len(otherRows), err)
	}
}

func TestEinoInvocationCallbackRecordsInterruptedStream(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"partial\"}\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	recorder := &invocationRecorderFake{done: make(chan einoadapter.InvocationResult, 1)}
	resolver := &modelResolverFake{model: &aimodel.ResolvedModel{ProviderID: "provider-1", Protocol: aimodel.ProtocolOpenAI, BaseURL: server.URL, RemoteModelID: "fixture", Credential: "fixture-key", ModelType: aimodel.ModelTypeChat, DeploymentID: "deployment-1"}}
	model, err := (einomodel.Factory{Recorder: recorder}).Resolve(context.Background(), resolver, "tenant-chat")
	if err != nil {
		t.Fatal(err)
	}
	stream, err := model.Stream(context.Background(), einoTestRequest())
	if err != nil {
		t.Fatal(err)
	}
	for {
		event, err := stream.Recv(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if event.Type == aimodelruntime.EventOutputTextDelta {
			break
		}
	}
	stream.Close()
	select {
	case result := <-recorder.done:
		if result.ErrorCategory != aimodelruntime.ErrorCancelled || result.FinishReason != aimodelruntime.FinishError || result.FirstTokenAt == nil {
			t.Fatalf("interrupted stream fact mismatch: %+v", result)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("interrupted stream did not finish its invocation")
	}
}

func TestEinoInvocationCallbackRealProviderUsage(t *testing.T) {
	for _, tc := range []struct{ name, prefix, protocol string }{
		{"openai_compatible", "AINP_TEST_LLM_", aimodel.ProtocolOpenAICompatible},
		{"anthropic", "AINP_TEST_LLM_RESPONSES_", aimodel.ProtocolAnthropic},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base, modelName, key := os.Getenv(tc.prefix+"BASE_URL"), os.Getenv(tc.prefix+"MODEL"), os.Getenv(tc.prefix+"API_KEY")
			if base == "" || modelName == "" || key == "" {
				t.Skip("provider variables are incomplete")
			}
			recorder := &invocationRecorderFake{}
			resolved := &aimodel.ResolvedModel{ProviderID: "live-provider", DeploymentID: "live-deployment", Protocol: tc.protocol, BaseURL: base, RemoteModelID: modelName, Credential: key, ModelType: aimodel.ModelTypeChat}
			model, err := (einomodel.Factory{Recorder: recorder}).New(context.Background(), einoadapter.ChatModelConfig{Model: resolved, ModelAlias: "tenant-chat"})
			if err != nil {
				t.Fatal(err)
			}
			request := einoTestRequest()
			maxTokens := int64(64)
			request.MaxOutputTokens = &maxTokens
			stream, err := model.Stream(context.Background(), request)
			if err != nil {
				t.Fatal(err)
			}
			events := collectEinoEvents(t, stream)
			var reported *aimodelruntime.Usage
			for _, event := range events {
				if event.Usage != nil && event.Usage.Reported {
					reported = event.Usage
				}
			}
			if reported == nil {
				t.Skip("provider did not report stream usage")
			}
			recorder.mu.Lock()
			defer recorder.mu.Unlock()
			if len(recorder.results) != 1 || recorder.results[0].Usage == nil || !recorder.results[0].Usage.Reported {
				t.Fatalf("callback did not record reported usage: %+v", recorder.results)
			}
			actual := recorder.results[0].Usage
			if *actual.InputTokens != *reported.InputTokens || *actual.OutputTokens != *reported.OutputTokens || *actual.TotalTokens != *reported.TotalTokens {
				t.Fatalf("callback usage differs from provider stream usage: callback=%+v provider=%+v", actual, reported)
			}
		})
	}
}

func TestEinoInvocationCallbackFailsClosedWhenLedgerUnavailable(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":1,\"output_tokens\":1,\"total_tokens\":2}}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()
	ledgerErr := errors.New("ledger unavailable")
	recorder := &invocationRecorderFake{startErr: ledgerErr}
	resolver := &modelResolverFake{model: &aimodel.ResolvedModel{ProviderID: "provider-1", Protocol: aimodel.ProtocolOpenAI, BaseURL: server.URL, RemoteModelID: "fixture", Credential: "fixture-key", ModelType: aimodel.ModelTypeChat, DeploymentID: "deployment-1"}}
	model, err := (einomodel.Factory{Recorder: recorder}).Resolve(context.Background(), resolver, "tenant-chat")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := model.Generate(context.Background(), einoTestRequest()); err == nil || requests.Load() != 0 {
		t.Fatalf("model ran without a ledger start: err=%v requests=%d", err, requests.Load())
	}
	recorder.startErr = nil
	recorder.finishErr = ledgerErr
	if _, err := model.Generate(context.Background(), einoTestRequest()); err == nil || requests.Load() != 1 {
		t.Fatalf("model returned success after ledger finish failure: err=%v requests=%d", err, requests.Load())
	}
}
