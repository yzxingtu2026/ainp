package workflowgraph

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

// A body can map an intermediate node even when a later node is its terminal.
// Each Invoke owns its capture, shared only by that round's parallel branches.
type captureKey struct{}
type itemCapture struct {
	wanted  map[string]bool
	mu      sync.Mutex
	outputs workflow.Outputs
}

func recordItemOutput(ctx context.Context, id string, out json.RawMessage) {
	c := ctx.Value(captureKey{}).(*itemCapture)
	if c.wanted[id] {
		c.mu.Lock()
		c.outputs[id] = string(out)
		c.mu.Unlock()
	}
}

type itemResult struct {
	control   string
	output    map[string]any
	variables map[string]any
}

// CompileIteration is also used by isolated node debug with mock predecessor outputs.
func CompileIteration(ctx context.Context, outer workflow.Graph, n workflow.Node, types *workflow.Registry, executor workflow.NodeExecutor, actions workflow.ActionSchema) (workflow.IterationFunc, error) {
	lang := i18n.FromCtx(ctx)
	cfg, err := workflow.ReadIteration(n)
	if err != nil {
		return nil, workflow.IterationError(lang, "config", n.ID, err)
	}
	parents := map[string]bool{}
	incoming, outgoing := 0, 0
	for _, edge := range outer.Edges {
		if edge.Target == n.ID {
			incoming++
			parents[edge.Source] = true
		}
		if edge.Source == n.ID {
			outgoing++
			if edge.SourceHandle != "" && edge.SourceHandle != "default" {
				return nil, workflow.IterationError(lang, "ports", n.ID)
			}
		}
	}
	if incoming > 1 || outgoing > 1 {
		return nil, workflow.IterationError(lang, "ports", n.ID)
	}
	if err := cfg.ValidatePaths(n, outer, parents, types, actions, lang); err != nil {
		return nil, err
	}
	body := cfg.Body(outer.Sandbox, n.ID)
	scopeSchema := types.IterationScope(outer, cfg.Input, actions)
	scopeSchema.VariableSchema = map[string]map[string]any{}
	scopeSchema.VariableDecls = cfg.Variables
	for name, variable := range cfg.Variables {
		scopeSchema.VariableSchema[name] = variable.Schema()
	}
	for _, child := range body.Nodes {
		if child.Type == "iteration.set_variable" {
			setter, readErr := workflow.ReadSetVariable(child)
			if readErr != nil {
				return nil, readErr
			}
			if readErr = setter.Validate(child, cfg.Variables, scopeSchema); readErr != nil {
				return nil, readErr
			}
			if setter.Source != "" {
				wanted := cfg.Variables[setter.Target].Type
				switch setter.Operation {
				case "concat":
					wanted = "string"
				case "add", "subtract":
					wanted = "number"
				case "merge":
					wanted = "object"
				case "extend":
					wanted = "array"
				case "append":
					wanted = ""
				}
				sourceSchema, exists := types.ScopedPathSchema(body, setter.Source, scopeSchema, actions)
				if !exists || wanted != "" && !workflow.AllowsVariableType(sourceSchema["type"], wanted) {
					return nil, fmt.Errorf("节点 %s 的变量来源类型不兼容", child.ID)
				}
				predecessors := map[string]bool{}
				for _, edge := range body.Edges {
					if edge.Target == child.ID {
						predecessors[edge.Source] = true
					}
				}
				probe := child
				probe.Config = map[string]any{"mapping": map[string]any{"value": setter.Source}}
				if readErr = types.ValidateBindings(body, probe, predecessors, scopeSchema, actions, lang); readErr != nil {
					return nil, readErr
				}
			}
		}
	}
	if err := validateVariableOrder(body); err != nil {
		return nil, err
	}
	program, err := compileGraph(ctx, body, types, executor, nil, scopeSchema, actions)
	if err != nil {
		var incomplete *IncompleteTopology
		if errors.As(err, &incomplete) {
			incomplete.Scope = append([]string{n.ID}, incomplete.Scope...)
			return nil, incomplete
		}
		return nil, workflow.IterationError(lang, "config", n.ID, err)
	}
	wanted := map[string]bool{}
	for _, path := range cfg.Output {
		id, _ := workflow.PathSource(path)
		wanted[id] = true
	}
	invoke := func(ctx context.Context, scope *workflow.ItemScope) (itemResult, error) {
		capture := &itemCapture{wanted: wanted, outputs: workflow.Outputs{}}
		ctx = context.WithValue(workflow.WithItemScope(ctx, scope), captureKey{}, capture)
		leaves, err := program.graph.Invoke(ctx, workflow.Outputs{})
		if err != nil {
			return itemResult{}, err
		}
		result := itemResult{control: "next"}
		for _, node := range body.Nodes {
			if _, ran := leaves[node.ID]; !ran {
				continue
			}
			switch node.Type {
			case "iteration.break":
				return itemResult{control: "break"}, nil
			case "iteration.continue":
				result.control = "continue"
			}
		}
		if result.control == "next" {
			result.output = make(map[string]any, len(cfg.Output))
			for field, path := range cfg.Output {
				v, err := workflow.Resolve(path, nil, capture.outputs, scope)
				if err != nil {
					return itemResult{}, workflow.IterationError(lang, "output", n.ID, path)
				}
				if cfg.OutputModes[field] == "flatten" && v != nil {
					if _, ok := v.([]any); !ok {
						return itemResult{}, fmt.Errorf("循环节点 %s 字段 %s 第 %d 轮：合并数组的来源不是数组", n.ID, field, scope.Index+1)
					}
				}
				result.output[field] = v
			}
		}
		if scope.Variables != nil {
			result.variables = scope.Variables.Snapshot()
		}
		return result, nil
	}
	return func(ctx context.Context, input json.RawMessage, parents workflow.Outputs, parentID string) (workflow.IterationSummary, json.RawMessage, error) {
		summary := workflow.IterationSummary{SkipErrors: []workflow.ItemError{}}
		source, err := workflow.Resolve(cfg.Input, input, parents)
		items, ok := source.([]any)
		if err != nil || !ok {
			return summary, nil, workflow.IterationError(lang, "input", n.ID, cfg.Input)
		}
		summary.InputLength = len(items)
		if len(items) > cfg.MaxIterations {
			return summary, nil, workflow.IterationError(lang, "limit", n.ID, len(items), cfg.MaxIterations)
		}
		committed := map[string]any{}
		for name, declaration := range cfg.Variables {
			value := declaration.Initial
			if declaration.Source != "" {
				value, err = workflow.Resolve(declaration.Source, input, parents)
				if err != nil {
					return summary, nil, err
				}
			}
			if value == nil && !declaration.Nullable || value != nil && !workflow.VariableValueType(declaration.Type, value) {
				return summary, nil, fmt.Errorf("循环节点 %s 变量 %s 初值类型错误", n.ID, name)
			}
			committed[name] = value
		}
		output := make(map[string]any, len(cfg.Output))
		for key := range cfg.Output {
			switch cfg.OutputModes[key] {
			case "", "collect", "flatten":
				output[key] = make([]any, 0, len(items))
			default:
				output[key] = nil
			}
		}
		for index, item := range items {
			if err := ctx.Err(); err != nil {
				return summary, nil, err
			}
			raw, err := json.Marshal(item)
			if err != nil {
				return summary, nil, err
			}
			summary.Executed++
			result, err := invoke(ctx, &workflow.ItemScope{Item: raw, Index: index, ParentRunID: parentID, Variables: workflow.NewIterationVariables(committed), VariableDecls: cfg.Variables, VariableSchema: scopeSchema.VariableSchema})
			if err != nil {
				if ctx.Err() != nil {
					return summary, nil, ctx.Err()
				}
				var interruption *workflow.IterationInterruption
				if errors.As(err, &interruption) {
					return summary, nil, interruption
				}
				// Eino wraps executor errors with graph details. Persist the underlying reason.
				for cause := errors.Unwrap(err); cause != nil; cause = errors.Unwrap(err) {
					err = cause
				}
				reason := []rune(err.Error())
				if len(reason) > 256 {
					reason = reason[:256]
				}
				if cfg.OnItemError != "skip" {
					return summary, nil, workflow.IterationError(lang, "item", n.ID, index, string(reason))
				}
				summary.SkipErrors = append(summary.SkipErrors, workflow.ItemError{Index: index, Reason: string(reason)})
			} else {
				switch result.control {
				case "break":
					summary.Broken++
				case "continue":
					summary.Continued++
				default:
					summary.Completed++
					if result.variables != nil {
						committed = result.variables
					}
				}
			}
			for field := range output {
				value := result.output[field]
				switch cfg.OutputModes[field] {
				case "", "collect":
					output[field] = append(output[field].([]any), value)
				case "flatten":
					if value != nil {
						output[field] = append(output[field].([]any), value.([]any)...)
					}
				case "first_non_null":
					if output[field] == nil && value != nil {
						output[field] = value
					}
				case "last_non_null":
					if value != nil {
						output[field] = value
					}
				}
			}
			if result.control == "break" {
				break
			}
		}
		for name, variable := range cfg.VariableOutputs {
			output[name] = committed[variable]
		}
		encoded, err := json.Marshal(output)
		return summary, encoded, err
	}, nil
}
