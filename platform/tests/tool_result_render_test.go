package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aiconversation"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/tooling"
)

func TestToolResultRenderAndSavings(t *testing.T) {
	rows := make([]any, 20)
	for i := range rows {
		rows[i] = map[string]any{"id": i + 1, "name": fmt.Sprintf("item-%02d", i+1), "status": "active", "category": "sample"}
	}
	result := &aitool.Result{CallID: "call-1", Status: aitool.ResultStatusCompleted, Summary: "20 items", Data: map[string]any{"items": rows, "meta": map[string]any{"page": 1}}, ResourceRefs: []string{"resource:1"}}
	aitool.SanitizeResult(result, aitool.DefaultResultBudgetBytes)
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := aitool.RenderResultJSON(encoded)
	if err != nil {
		t.Fatal(err)
	}
	again, err := aitool.RenderResult(result)
	if err != nil || rendered != again {
		t.Fatalf("unstable projection: %v %q %q", err, rendered, again)
	}
	for _, required := range []string{"items:\ncategory\tid\tname\tstatus", "meta.page: 1", "refs: resource:1"} {
		if !strings.Contains(rendered, required) {
			t.Fatalf("missing %q: %s", required, rendered)
		}
	}
	if strings.Contains(rendered, "call_id") || strings.Count(rendered, "category") != 1 {
		t.Fatalf("envelope or repeated keys: %s", rendered)
	}
	if len(rendered)*5 > len(encoded)*3 {
		t.Fatalf("list result saved under 40%%: json=%d text=%d", len(encoded), len(rendered))
	}
	tokenizer := aiconversation.JSONTokenizer{}
	jsonTokens, err := tokenizer.Count(context.Background(), json.RawMessage(encoded))
	if err != nil {
		t.Fatal(err)
	}
	textTokens, err := tokenizer.Count(context.Background(), rendered)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("list result: JSON %d bytes / ~%d tokens, compact %d bytes / ~%d tokens; byte saving %.1f%%", len(encoded), jsonTokens, len(rendered), textTokens, 100*float64(len(encoded)-len(rendered))/float64(len(encoded)))
}

func TestToolResultRenderFailureTruncationAndRedaction(t *testing.T) {
	result := &aitool.Result{Status: aitool.ResultStatusCompleted, Data: map[string]any{"nested": map[string]any{"password": "secret-value", "name": "safe"}, "items": []any{map[string]any{"id": 1}}}}
	aitool.SanitizeResult(result, aitool.DefaultResultBudgetBytes)
	output, err := aitool.RenderResult(result)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output, "secret-value") || !strings.Contains(output, "[REDACTED]") || !strings.Contains(output, "nested.name: safe") {
		t.Fatalf("bad redaction: %s", output)
	}
	failed := &aitool.Result{Status: aitool.ResultStatusFailed, ErrorCategory: "invalid_arguments", Summary: "bad input"}
	output, err = aitool.RenderResult(failed)
	if err != nil || output != "error: invalid_arguments bad input" {
		t.Fatalf("bad failure: %s %v", output, err)
	}
	truncated := &aitool.Result{Status: aitool.ResultStatusCompleted, Data: map[string]any{"items": []any{}}, Truncated: true, Truncation: &aitool.Truncation{Entries: []aitool.TruncationEntry{{Path: "$.items", OmittedCount: 12}}}}
	output, err = aitool.RenderResult(truncated)
	if err != nil || !strings.Contains(output, "省略 12 项") || strings.Contains(output, "omitted_count") {
		t.Fatalf("bad truncation: %s %v", output, err)
	}
}

func TestModelSearchErrorProjectionPreservesFailure(t *testing.T) {
	raw := json.RawMessage(`{"status":"failed","error_category":"invalid_arguments","summary":"invalid search filter"}`)
	output, err := aitool.RenderModelSearchJSON(raw)
	if err != nil || output != "error: invalid_arguments invalid search filter" {
		t.Fatalf("search failure was hidden: %q %v", output, err)
	}
}

func TestConfirmationResultSummariesPreserveOutcomeAndGuidance(t *testing.T) {
	for _, category := range []string{"confirmation_rejected", "confirmation_expired", "confirmation_cancelled"} {
		summary := tooling.ConfirmationResultSummary(category)
		if !strings.Contains(summary, "未调用该工具") || !strings.Contains(summary, "替代方案") {
			t.Fatalf("summary for %s lacks outcome guidance: %s", category, summary)
		}
	}
}

type resultBudgetStore struct{ values map[string]map[string]any }

func (s resultBudgetStore) Get(_ context.Context, tenantID, _ string) (*setting.StoredValue, error) {
	if values, ok := s.values[tenantID]; ok {
		return &setting.StoredValue{SchemaVersion: 1, Values: values}, nil
	}
	return nil, nil
}
func (resultBudgetStore) Put(context.Context, string, string, int64, int, map[string]any, string) (*setting.StoredValue, error) {
	return nil, fmt.Errorf("unused")
}
func (resultBudgetStore) Delete(context.Context, string, string, int64) error {
	return fmt.Errorf("unused")
}

func TestToolResultBudgetTenantSetting(t *testing.T) {
	ctx := context.Background()
	registry := setting.NewRegistry()
	if err := registry.RegisterCategory(setting.Category{Key: "ai", Title: "AI", Icon: "mdi:brain", Surface: auth.RealmTenant}); err != nil {
		t.Fatal(err)
	}
	min, max := float64(aitool.MinResultBudgetBytes), float64(aitool.MaxResultBudgetBytes)
	if err := registry.RegisterDefinition(setting.Definition{Key: aitool.SettingKeyResult, CategoryKey: "ai", Title: "Result budget", Scope: setting.ScopeTenant, Surface: auth.RealmTenant, SchemaVersion: 1, Fields: []setting.Field{{Key: aitool.SettingFieldResultBudget, Type: setting.FieldNumber, Label: "Budget", Default: float64(aitool.DefaultResultBudgetBytes), Min: &min, Max: &max}}}); err != nil {
		t.Fatal(err)
	}
	provider := setting.NewProvider(registry, resultBudgetStore{values: map[string]map[string]any{"tenant-a": {aitool.SettingFieldResultBudget: float64(8192)}, "tenant-c": {}}})
	for tenant, want := range map[string]int{"tenant-a": 8192, "tenant-b": aitool.DefaultResultBudgetBytes, "tenant-c": aitool.DefaultResultBudgetBytes} {
		got, err := tooling.ResolveResultBudget(ctx, provider, tenant)
		if err != nil || got != want {
			t.Fatalf("%s budget=%d, want %d, err=%v", tenant, got, want, err)
		}
	}
	for _, value := range []any{float64(0), float64(-1), float64(aitool.MaxResultBudgetBytes + 1), 4096.5, "8192"} {
		if err := tooling.ValidateResultBudgetSetting(ctx, setting.Validation{Values: map[string]any{aitool.SettingFieldResultBudget: value}}); err == nil {
			t.Fatalf("accepted invalid budget %v", value)
		}
	}
	if err := tooling.ValidateResultBudgetSetting(ctx, setting.Validation{Values: map[string]any{aitool.SettingFieldResultBudget: float64(8192)}}); err != nil {
		t.Fatal(err)
	}
}
