package job

import (
	"context"
	"encoding/json"
)

// TaskExecutor runs a background task in the API or worker process.
// The result reference must identify a governed resource, never raw bytes.
type TaskExecutor func(ctx context.Context, payload json.RawMessage, reporter Reporter) (resultRef, safeSummary string, err error)

type taskIDContextKey struct{}

// WithTaskID gives an executor a stable key for idempotent output.
func WithTaskID(ctx context.Context, taskID string) context.Context {
	return context.WithValue(ctx, taskIDContextKey{}, taskID)
}

func TaskIDFromContext(ctx context.Context) string {
	id, _ := ctx.Value(taskIDContextKey{}).(string)
	return id
}

type taskAttemptContextKey struct{}

// WithTaskAttempt conveys the durable claim count, independent of queue retries.
func WithTaskAttempt(ctx context.Context, attempt int) context.Context {
	return context.WithValue(ctx, taskAttemptContextKey{}, attempt)
}

func TaskAttemptFromContext(ctx context.Context) int {
	attempt, _ := ctx.Value(taskAttemptContextKey{}).(int)
	return attempt
}
