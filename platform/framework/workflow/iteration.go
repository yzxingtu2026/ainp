package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
)

const iterationSchema = `{
 "type":"object","required":["input","output","graph"],"additionalProperties":false,
 "properties":{
  "input":{"title":"输入数组路径","type":"string"},
  "output":{"title":"逐轮输出映射","type":"object","propertyNames":{"minLength":1},"additionalProperties":{"type":"string"}},
  "output_modes":{"title":"输出收集方式","type":"object","propertyNames":{"minLength":1},"additionalProperties":{"enum":["collect","flatten","first_non_null","last_non_null"]}},
  "variables":{"title":"循环变量","type":"object","additionalProperties":{"type":"object","additionalProperties":false,"required":["type"],"properties":{"type":{"title":"变量类型","enum":["string","number","boolean","object","array"]},"initial":{"title":"初值"},"source":{"title":"初值来源","type":"string"},"nullable":{"title":"可为空","type":"boolean"}}}},
  "variable_outputs":{"title":"最终变量输出","type":"object","additionalProperties":{"type":"string"}},
  "max_iterations":{"title":"最大轮数","type":"integer","minimum":1,"maximum":1000,"default":100},
  "on_item_error":{"title":"单轮失败策略","enum":["fail","skip"],"default":"fail"},
  "graph":{"title":"循环体","type":"object","required":["nodes","edges"],"additionalProperties":false,"properties":{
    "nodes":{"title":"节点","type":"array"},"edges":{"title":"连线","type":"array"}
  }}
 }}`

type IterationConfig struct {
	Input           string                       `json:"input"`
	Output          map[string]string            `json:"output"`
	OutputModes     map[string]string            `json:"output_modes,omitempty"`
	Variables       map[string]IterationVariable `json:"variables,omitempty"`
	VariableOutputs map[string]string            `json:"variable_outputs,omitempty"`
	MaxIterations   int                          `json:"max_iterations"`
	OnItemError     string                       `json:"on_item_error"`
	Graph           Graph                        `json:"graph"`
}

func ReadIteration(n Node) (IterationConfig, error) {
	cfg := IterationConfig{MaxIterations: 100, OnItemError: "fail"}
	raw, err := json.Marshal(n.Config)
	if err == nil {
		err = json.Unmarshal(raw, &cfg)
	}
	return cfg, err
}

// A container-bound sandbox grant covers its script nodes. Body IDs are local.
func (cfg IterationConfig) Body(grant *SandboxGrant, container string) Graph {
	body := cfg.Graph
	body.SchemaVersion = SchemaVersion
	if grant != nil && slices.Contains(grant.Nodes, container) {
		for _, n := range body.Nodes {
			if n.Type == "script" {
				if body.Sandbox == nil {
					body.Sandbox = &SandboxGrant{Actions: grant.Actions}
				}
				body.Sandbox.Nodes = append(body.Sandbox.Nodes, n.ID)
			}
		}
	}
	return body
}

func IterationError(lang, key string, args ...any) error {
	key = "workflow.iteration." + key
	format := i18n.T(lang, key)
	if format == key {
		return fmt.Errorf("%s %v", key, args)
	}
	return fmt.Errorf(format, args...)
}

func validateIterationPlacement(n Node, scope *ItemScope, lang string) error {
	if scope != nil && (strings.HasPrefix(n.Type, "trigger.") || n.Type == "iteration" || n.Type == "end") ||
		scope == nil && (n.Type == "iteration.break" || n.Type == "iteration.continue" || n.Type == "iteration.set_variable") {
		return IterationError(lang, "placement", n.ID, n.Type)
	}
	return nil
}

type itemScopeKey struct{}

func WithItemScope(ctx context.Context, scope *ItemScope) context.Context {
	return context.WithValue(ctx, itemScopeKey{}, scope)
}
func CurrentItem(ctx context.Context) *ItemScope {
	scope, _ := ctx.Value(itemScopeKey{}).(*ItemScope)
	return scope
}

type ItemError struct {
	Index  int    `json:"index"`
	Reason string `json:"reason"`
}
type IterationSummary struct {
	InputLength int         `json:"input_length"`
	Executed    int         `json:"executed"`
	Completed   int         `json:"completed"`
	Continued   int         `json:"continued"`
	Broken      int         `json:"broken"`
	SkipErrors  []ItemError `json:"skip_errors"`
}

// IterationFunc is the compiled loop. The executor admits the parent node run
// before calling it, then persists summary and result in one terminal update.
type IterationFunc func(context.Context, json.RawMessage, Outputs, string) (IterationSummary, json.RawMessage, error)

// IterationInterruption preserves worker fencing and storage failures across the
// nested graph. The parent stays running so the job can recover its checkpoint.
type IterationInterruption struct{ Cause error }

func (e *IterationInterruption) Error() string { return e.Cause.Error() }
func (e *IterationInterruption) Unwrap() error { return e.Cause }

type IterationExecutor interface {
	ExecuteIteration(context.Context, Node, Outputs, IterationFunc) (json.RawMessage, error)
}
