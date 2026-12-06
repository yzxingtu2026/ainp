package tests

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
)

type einoInvocationResolver struct{ baseURL string }

func (r einoInvocationResolver) Resolve(_ context.Context, alias string, requirements aimodel.CapabilityRequirements) (*aimodel.ResolvedModel, error) {
	if alias != "tenant-chat" || requirements.ModelType != aimodel.ModelTypeChat {
		return nil, fmt.Errorf("unexpected model resolution")
	}
	return &aimodel.ResolvedModel{
		ProviderID: "provider-fixture", DeploymentID: "deployment-fixture", RemoteModelID: "fixture",
		ModelType: aimodel.ModelTypeChat, Protocol: aimodel.ProtocolOpenAI, BaseURL: r.baseURL,
		Credential: "fixture-secret", Capabilities: aimodel.Capabilities{
			InputModalities: []aimodel.Modality{aimodel.ModalityText}, OutputModalities: []aimodel.Modality{aimodel.ModalityText},
			Features: []aimodel.Feature{aimodel.FeatureStreaming},
		},
	}, nil
}

func TestInvocationServiceUsesEinoForGenerateAndStreamPostgres(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	admin, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "eino_invocation_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if err := admin.Exec(fmt.Sprintf(`CREATE SCHEMA %q`, schema)).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Exec(fmt.Sprintf(`DROP SCHEMA %q CASCADE`, schema)).Error })
	db, err := database.Open(dsn + " search_path=" + schema)
	if err != nil {
		t.Fatal(err)
	}
	if err := ai.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}

	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Path != "/v1/responses" {
			t.Errorf("unexpected provider path %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"safe answer\"}\n\n")
		fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":2,\"output_tokens\":3,\"total_tokens\":5}}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	service := ai.NewInvocationService(db, einoInvocationResolver{baseURL: server.URL}, nil)
	ctx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, TenantID: "tenant-a", PrincipalID: "user-a", Realm: auth.RealmTenant})
	request := einoTestRequest()
	generated, err := service.Generate(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	response := generated.(aimodelruntime.GenerateResponse)
	if response.InvocationID == "" || len(response.Output) != 1 || response.Output[0].Text != "safe answer" {
		t.Fatalf("generate response: %+v", response)
	}
	streamed, err := service.Stream(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	streamResponse, err := aimodelruntime.CollectStream(streamed.(aimodelruntime.ResultStream), nil)
	if err != nil {
		t.Fatal(err)
	}
	if streamResponse.InvocationID == "" || len(streamResponse.Output) != 1 || streamResponse.Output[0].Text != "safe answer" {
		t.Fatalf("stream response: %+v", streamResponse)
	}
	if requests != 2 {
		t.Fatalf("provider requests=%d, want 2", requests)
	}
	tdb, err := tenantdata.TenantDB(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := tenantdata.TenantRaw[ai.ModelInvocation](tdb, `SELECT * FROM ai_model_invocations WHERE tenant_id=? ORDER BY started_at`)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Status != "completed" || rows[1].Status != "completed" || rows[0].Mode != "generate" || rows[1].Mode != "stream" {
		t.Fatalf("Eino invocation ledger: %+v", rows)
	}
	for _, row := range rows {
		if !row.UsageReported || row.TotalTokens == nil || *row.TotalTokens != 5 || row.FinishedAt == nil {
			t.Fatalf("incomplete Eino invocation: %+v", row)
		}
	}
}

func TestInvocationServicePersistsResponsesFailureSummaryPostgres(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	admin, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "responses_failure_" + strings.ReplaceAll(uuid.NewString(), "-", "")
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

	const secret = "sk-private-fixture-token"
	for i, tc := range []struct {
		name   string
		mode   string
		status int
	}{
		{"generate SSE", "generate", http.StatusOK},
		{"generate HTTP 400", "generate", http.StatusBadRequest},
		{"stream SSE", "stream", http.StatusOK},
		{"stream HTTP 400", "stream", http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(tc.status)
				if tc.status == http.StatusOK {
					fmt.Fprintf(w, "data: {\"type\":\"response.failed\",\"response\":{\"error\":{\"code\":\"InvalidParameter\",\"message\":%q}}}\n\n", "Range of max_tokens should be [1, 131072]; key="+secret)
				} else {
					fmt.Fprintf(w, "{\"error\":{\"code\":\"InvalidParameter\",\"message\":%q}}", "Range of max_tokens should be [1, 131072]; key="+secret)
				}
			}))
			defer server.Close()
			tenantID := fmt.Sprintf("tenant-failure-%d", i)
			ctx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, TenantID: tenantID, PrincipalID: "user-a", Realm: auth.RealmTenant})
			service := ai.NewInvocationService(db, einoInvocationResolver{baseURL: server.URL}, nil)
			request := einoTestRequest()
			var invokeErr error
			if tc.mode == "generate" {
				_, invokeErr = service.Generate(ctx, request)
			} else {
				var result any
				result, invokeErr = service.Stream(ctx, request)
				if invokeErr == nil {
					_, invokeErr = aimodelruntime.CollectStream(result.(aimodelruntime.ResultStream), nil)
				}
			}
			var runtimeErr *aimodelruntime.RuntimeError
			if !errors.As(invokeErr, &runtimeErr) || runtimeErr.Category != aimodelruntime.ErrorInvalidRequest || runtimeErr.Retryable || runtimeErr.ProviderCode != "InvalidParameter" {
				t.Fatalf("provider error: %#v (%v)", runtimeErr, invokeErr)
			}
			tdb, err := tenantdata.TenantDB(ctx, db)
			if err != nil {
				t.Fatal(err)
			}
			rows, err := tenantdata.TenantRaw[ai.ModelInvocation](tdb, "SELECT * FROM ai_model_invocations WHERE tenant_id=?")
			if err != nil || len(rows) != 1 {
				t.Fatalf("invocation rows=%d err=%v", len(rows), err)
			}
			row := rows[0]
			if row.Mode != tc.mode || row.Status != "failed" || row.ErrorCategory != string(aimodelruntime.ErrorInvalidRequest) || row.SafeSummary != runtimeErr.Message || row.FinishedAt == nil {
				t.Fatalf("invocation failed diagnostic: %+v", row)
			}
			if !strings.Contains(row.SafeSummary, "InvalidParameter") || !strings.Contains(row.SafeSummary, "max_tokens range [1, 131072]") || strings.Contains(row.SafeSummary, secret) {
				t.Fatalf("unsafe or missing invocation summary: %q", row.SafeSummary)
			}
		})
	}
}
