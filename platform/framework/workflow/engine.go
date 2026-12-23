package workflow

import (
	"context"
	"encoding/json"
)

// Outputs contains the JSON result of each selected direct predecessor.
// Strings keep Eino checkpoint serialization independent of Action DTO types.
type Outputs = map[string]string

type NodeExecutor interface {
	ExecuteNode(context.Context, Node, Outputs) (json.RawMessage, error)
}

// InvokeAction is bound to the extension's declared Action and the current attempt.
// It accepts only the business DTO; identity, credentials and target cannot be supplied.
type InvokeAction func(json.RawMessage) (json.RawMessage, error)

// Extension executes with resolved arguments and the portable node configuration.
// Pure transformations leave ActionID empty. Business operations use invoke.
type Extension struct {
	// Paid opts a dedicated extension into explicit per-node authorization.
	// A generic action node never inherits this grant.
	Paid bool
	// RequiresPayment is optional for paid extensions with a free local route.
	// The Action must also bind dispatch to PaidAuthorized at invocation time.
	RequiresPayment func(context.Context) bool
	ActionID        string
	Execute         func(ctx context.Context, node Node, input json.RawMessage, invoke InvokeAction) (json.RawMessage, error)
}

// HasRequiredConsent checks the immutable node config against current tenant settings.
func (e Extension) HasRequiredConsent(ctx context.Context, n Node) bool {
	return !e.Paid || n.Config["waive_confirmation"] == true || e.RequiresPayment != nil && !e.RequiresPayment(ctx)
}

type paymentKey struct{}

// WithPaymentAuthorization is for the trusted node runner after policy checks.
func WithPaymentAuthorization(ctx context.Context, actionID string) context.Context {
	return context.WithValue(ctx, paymentKey{}, actionID)
}

func PaidAuthorized(ctx context.Context, actionID string) bool {
	return actionID != "" && ctx.Value(paymentKey{}) == actionID
}

// RunObservationTask delivers the terminal state of an already admitted Run.
const RunObservationTask = "workflow.observe_run"
