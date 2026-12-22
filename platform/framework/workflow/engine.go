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
	Paid     bool
	ActionID string
	Execute  func(ctx context.Context, node Node, input json.RawMessage, invoke InvokeAction) (json.RawMessage, error)
}

// RunObservationTask delivers the terminal state of an already admitted Run.
const RunObservationTask = "workflow.observe_run"
