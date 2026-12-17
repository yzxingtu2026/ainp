package conversation

import (
	"context"
	"errors"

	"github.com/yzxingtu2026/ainp/platform/framework/aiagentruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/diagnostic"
	"github.com/yzxingtu2026/ainp/platform/framework/logging"
)

func logTurnFailure(ctx context.Context, run *AgentRun, step *AgentStep, err error) string {
	category, basis := aiagentruntime.ClassifyTurnError(err)
	attrs := []any{"run_id", run.ID, "step_id", step.ID, "error_category", category, "classification_basis", basis}
	if step.ModelInvocationID != nil {
		attrs = append(attrs, "model_invocation_id", *step.ModelInvocationID)
	}
	cause := err
	private := append([]any{}, attrs...)
	var runtimeErr *aimodelruntime.RuntimeError
	if errors.As(err, &runtimeErr) {
		private = append(private, "http_status", runtimeErr.HTTPStatus, "provider_request_id", runtimeErr.ProviderRequestID)
		if runtimeErr.Cause != nil {
			cause = runtimeErr.Cause
		}
	}
	var diagnosticErr *diagnostic.Error
	if errors.As(cause, &diagnosticErr) && diagnosticErr.Unwrap() != nil {
		private = append(private, "error_stage", diagnosticErr.Stage, "diagnostic_category", string(diagnosticErr.Category))
		cause = diagnosticErr.Unwrap()
	}
	state := logging.PrivateError(ctx, "agent turn failed", cause, private...)
	logging.Warn(ctx, "agent turn failed", append(attrs, "private_diagnostic", state)...)
	return category
}
