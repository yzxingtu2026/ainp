package tooling

import (
	"context"
	"encoding/json"
	"fmt"
	"math"

	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
)

func parseResultBudget(value any) (int, error) {
	if value == nil || value == "" {
		return aitool.DefaultResultBudgetBytes, nil
	}
	var number float64
	switch v := value.(type) {
	case int:
		number = float64(v)
	case float64:
		number = v
	case json.Number:
		parsed, err := v.Float64()
		if err != nil {
			return 0, fmt.Errorf("invalid tool result budget")
		}
		number = parsed
	default:
		return 0, fmt.Errorf("invalid tool result budget")
	}
	if math.IsNaN(number) || math.IsInf(number, 0) || number != math.Trunc(number) || number < aitool.MinResultBudgetBytes || number > aitool.MaxResultBudgetBytes {
		return 0, fmt.Errorf("tool result budget must be an integer between %d and %d bytes", aitool.MinResultBudgetBytes, aitool.MaxResultBudgetBytes)
	}
	return int(number), nil
}

// ValidateResultBudgetSetting rejects malformed values even if a client bypasses
// the dynamic form's min/max/step constraints.
func ValidateResultBudgetSetting(_ context.Context, validation setting.Validation) error {
	value, exists := validation.Values[aitool.SettingFieldResultBudget]
	if !exists || value == nil || value == "" {
		return nil
	}
	_, err := parseResultBudget(value)
	return err
}

// ResolveResultBudget reads the tenant override or returns the package default.
func ResolveResultBudget(ctx context.Context, provider *setting.Provider, tenantID string) (int, error) {
	if provider == nil {
		return aitool.DefaultResultBudgetBytes, nil
	}
	effective, err := provider.Get(ctx, tenantID, aitool.SettingKeyResult)
	if err != nil {
		return 0, err
	}
	return parseResultBudget(effective.Values[aitool.SettingFieldResultBudget])
}

func (s *ToolService) resultBudget(ctx context.Context, tenantID string) (int, error) {
	return ResolveResultBudget(ctx, s.settings, tenantID)
}
