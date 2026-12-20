package aiagentruntime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
)

// RepetitiveToolCall is retained so historical runs stopped by the old hard
// guard still render their terminal notice; new runs wrap up naturally instead.
const RepetitiveToolCall = "repetitive_tool_call"

const (
	SettingKeyRepetitionThreshold   = "ai.tool_repetition_threshold"
	SettingFieldRepetitionThreshold = "threshold"
	DefaultRepetitionThreshold      = 5
	MinRepetitionThreshold          = 2
	MaxRepetitionThreshold          = 20
)

// ToolCallRepetition tracks one uninterrupted model/tool loop. Only the
// previous signature is retained. Provider-generated call IDs vary per call.
// Crossing the threshold no longer aborts the run: it raises a sticky wrap-up
// signal so the runtime steers the next turn toward a natural conclusion.
type ToolCallRepetition struct {
	name      string
	arguments [sha256.Size]byte
	count     int
	threshold int
	crossed   bool
}

func NewToolCallRepetition(threshold int) *ToolCallRepetition {
	return &ToolCallRepetition{threshold: clampRepetitionThreshold(threshold)}
}

func clampRepetitionThreshold(value int) int {
	if value < MinRepetitionThreshold {
		return DefaultRepetitionThreshold
	}
	if value > MaxRepetitionThreshold {
		return MaxRepetitionThreshold
	}
	return value
}

func (r *ToolCallRepetition) limit() int {
	if r.threshold >= MinRepetitionThreshold {
		return r.threshold
	}
	return DefaultRepetitionThreshold
}

// WrapUp reports whether the threshold was crossed at any point in this loop.
func (r *ToolCallRepetition) WrapUp() bool { return r.crossed }

// Check reports whether this batch crossed the repetition threshold. The caller
// still executes the batch; only the following turn is steered to wrap up.
func (r *ToolCallRepetition) Check(output []aimodelruntime.OutputItem) bool {
	crossed := false
	for _, item := range output {
		if item.Type != aimodelruntime.PartToolCall {
			continue
		}
		args := []byte(item.Arguments)
		if json.Valid(args) {
			decoder := json.NewDecoder(bytes.NewReader(args))
			decoder.UseNumber()
			var value any
			if decoder.Decode(&value) == nil {
				// Sorted object keys, with integer precision preserved.
				args, _ = json.Marshal(value)
			}
		}
		hash := sha256.Sum256(args)
		if item.ToolName != r.name || hash != r.arguments {
			r.name, r.arguments, r.count = item.ToolName, hash, 0
		}
		r.count++
		if r.count == r.limit() {
			r.crossed, crossed = true, true
		}
	}
	return crossed
}

// RepetitionWrapUpReminder steers a loop that crossed the repetition threshold
// toward a natural conclusion instead of a hard stop.
const RepetitionWrapUpReminder = "系统提醒：你已连续多次以相同参数调用同一工具且未取得新进展。请停止重试该工具，也不要再发起新的工具调用；基于当前已掌握的结果向用户自然收尾：简要说明已完成的内容、尚未完成的限制与下一步建议，直接给出最终回复。"

// RepetitionThreshold reads the tenant override or returns the package default.
func RepetitionThreshold(ctx context.Context, provider *setting.Provider, tenantID string) int {
	if provider == nil || tenantID == "" {
		return DefaultRepetitionThreshold
	}
	effective, err := provider.Get(ctx, tenantID, SettingKeyRepetitionThreshold)
	if err != nil {
		return DefaultRepetitionThreshold
	}
	switch value := effective.Values[SettingFieldRepetitionThreshold].(type) {
	case float64:
		return clampRepetitionThreshold(int(value))
	case int:
		return clampRepetitionThreshold(value)
	}
	return DefaultRepetitionThreshold
}

// ClassifyTurnError also identifies the evidence used by the operator diagnostic.
func ClassifyTurnError(err error) (category, basis string) {
	var runtimeErr *aimodelruntime.RuntimeError
	switch {
	case errors.As(err, &runtimeErr) && runtimeErr.Category != "":
		return string(runtimeErr.Category), "model_runtime_category"
	case errors.Is(err, context.DeadlineExceeded):
		return string(aimodelruntime.ErrorTimeout), "context_deadline"
	case errors.Is(err, context.Canceled):
		return string(aimodelruntime.ErrorCancelled), "context_cancelled"
	default:
		return "turn_internal_error", "unclassified_turn_error"
	}
}
