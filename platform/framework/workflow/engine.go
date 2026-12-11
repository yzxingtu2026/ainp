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
