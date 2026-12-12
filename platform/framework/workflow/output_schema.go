package workflow

import (
	"encoding/json"
	"strconv"
	"strings"
)

// ActionSchema supplies instance-specific output contracts for action nodes.
type ActionSchema func(actionID string) json.RawMessage

// OutputSchema infers the instance schema, including each iteration output array.
func (r *Registry) OutputSchema(n Node, actions ActionSchema) (map[string]any, error) {
	if n.Type == "iteration" {
		cfg, err := ReadIteration(n)
		if err != nil {
			return nil, err
		}
		fields := map[string]any{}
		for name, path := range cfg.Output {
			schema, ok := r.pathSchema(cfg.Graph, path, actions)
			if !ok {
				return nil, IterationError("", "output", n.ID, path)
			}
			fields[name] = map[string]any{"type": "array", "items": schema}
		}
		return map[string]any{"type": "object", "properties": fields, "additionalProperties": false}, nil
	}
	if n.Type == "branch" {
		return map[string]any{"type": "boolean"}, nil
	}
	var raw json.RawMessage
	// Scripts and connectors have no declared result shape. An action may
	// likewise omit its AI output schema.
	if n.Type == "script" || n.Type == "connector.call" {
		return map[string]any{}, nil
	}
	if n.Type == "action" && actions != nil {
		id, _ := n.Config["action_id"].(string)
		raw = actions(id)
	}
	if len(raw) == 0 && n.Type == "action" {
		return map[string]any{}, nil
	}
	if len(raw) == 0 {
		r.mu.RLock()
		raw = r.types[n.Type].node.OutputSchema
		r.mu.RUnlock()
	}
	var schema map[string]any
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &schema); err != nil {
			return nil, err
		}
	}
	return schema, nil
}

func (r *Registry) pathSchema(g Graph, path string, actions ActionSchema) (map[string]any, bool) {
	source, mapped := PathSource(path)
	if !mapped {
		return map[string]any{}, true
	}
	for _, n := range g.Nodes {
		if n.ID != source {
			continue
		}
		schema, err := r.OutputSchema(n, actions)
		if err != nil {
			return nil, false
		}
		for _, part := range strings.Split(path, "/")[2:] {
			key := unescape(part)
			kind, _ := schema["type"].(string)
			switch kind {
			case "array":
				idx, err := strconv.Atoi(key)
				if err != nil || idx < 0 {
					return nil, false
				}
				schema, _ = schema["items"].(map[string]any)
			case "object":
				props, _ := schema["properties"].(map[string]any)
				child, ok := props[key].(map[string]any)
				if !ok {
					if schema["additionalProperties"] == false {
						return nil, false
					}
					child, _ = schema["additionalProperties"].(map[string]any)
				}
				schema = child
			case "":
				return map[string]any{}, true
			default:
				return nil, false
			}
		}
		if schema == nil {
			schema = map[string]any{}
		}
		return schema, true
	}
	return nil, false
}

func (r *Registry) ValidOutputPath(g Graph, path string, actions ActionSchema) bool {
	_, ok := r.pathSchema(g, path, actions)
	return ok
}

func (cfg IterationConfig) ValidatePaths(n Node, outer Graph, parents map[string]bool, r *Registry, actions ActionSchema, lang string) error {
	source, mapped := PathSource(cfg.Input)
	if !ValidPath(cfg.Input) || mapped && !parents[source] {
		return IterationError(lang, "input", n.ID, cfg.Input)
	}
	schema, ok := r.pathSchema(outer, cfg.Input, actions)
	if !ok || !allowsArray(schema["type"]) {
		return IterationError(lang, "input", n.ID, cfg.Input)
	}
	for _, path := range cfg.Output {
		_, mapped := PathSource(path)
		if !mapped || !ValidPath(path) {
			return IterationError(lang, "output", n.ID, path)
		}
		if _, ok := r.pathSchema(cfg.Graph, path, actions); !ok {
			return IterationError(lang, "output", n.ID, path)
		}
	}
	return nil
}

// A nullable array remains an array source; its actual value is checked before
// the first round. A missing type places no static restriction on the value.
func allowsArray(kind any) bool {
	switch v := kind.(type) {
	case nil:
		return true
	case string:
		return v == "array"
	case []any:
		for _, typ := range v {
			if typ == "array" {
				return true
			}
		}
	}
	return false
}
