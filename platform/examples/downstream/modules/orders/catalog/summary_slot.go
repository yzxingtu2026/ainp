package catalog

import (
	"context"
	"encoding/json"

	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
)

const SummaryToolID = "plugin:orders.summary"

// SummarySlot is a read-only example. Production slots should query their own
// authorized service using the trusted RuntimeScope, never model arguments.
type SummarySlot struct{}

func (SummarySlot) Definition() aitool.Definition {
	return aitool.Definition{
		ID: SummaryToolID, Source: aitool.SourcePlugin,
		Name: "orders_summary", TitleForHuman: "查看订单摘要",
		DescriptionForLLM:   "Read the orders module summary",
		DescriptionForHuman: "读取订单模块的示例摘要", ResultSummary: "已返回订单摘要",
		Capability: "orders", PermissionRefs: []string{"orders:read"},
		InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false}`),
		Risk:        aitool.RiskLow, SideEffect: aitool.SideEffectRead,
		BindingMode: aitool.BindingOptional, LoadingMode: aitool.LoadingProgressive,
		RuntimeRef: "orders.summary", SchemaVersion: 1, Status: "enabled",
	}
}

func (SummarySlot) DiscoveryMode() aitool.DiscoveryMode { return aitool.DiscoveryProgressive }

func (SummarySlot) Project(_ context.Context, _ aitool.RuntimeScope, definition aitool.Definition) (aitool.Definition, bool, error) {
	return definition, true, nil
}

func (SummarySlot) Metadata() aitool.RuntimeMetadata {
	return aitool.RuntimeMetadata{StepType: "tool_execute", InvocationClass: "orders_summary", BudgetCategory: "orders_summary", MaxCallsPerRun: 3, FailureCategories: []string{"summary_failed"}}
}

func (SummarySlot) Execute(context.Context, aitool.LoadedTool, json.RawMessage) (*aitool.Result, error) {
	return &aitool.Result{Status: aitool.ResultStatusCompleted, Summary: "已返回订单摘要", Data: map[string]any{"module": "orders"}}, nil
}
