package aiagentruntime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
)

const RepetitiveToolCall = "repetitive_tool_call"

var errRepetitiveToolCall = errors.New("three consecutive identical tool calls")

// ToolCallRepetition tracks one uninterrupted model/tool loop. Only the
// previous signature is retained. Provider-generated call IDs vary per call.
type ToolCallRepetition struct {
	name      string
	arguments [sha256.Size]byte
	count     int
}

func (r *ToolCallRepetition) Check(output []aimodelruntime.OutputItem) error {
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
		if r.count >= 3 {
			return errRepetitiveToolCall
		}
	}
	return nil
}

// ClassifyTurnError also identifies the evidence used by the operator diagnostic.
func ClassifyTurnError(err error) (category, basis string) {
	var runtimeErr *aimodelruntime.RuntimeError
	switch {
	case errors.Is(err, errRepetitiveToolCall):
		return RepetitiveToolCall, "consecutive_tool_calls"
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
