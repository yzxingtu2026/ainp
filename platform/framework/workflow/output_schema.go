package workflow

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// ActionSchema supplies instance-specific output contracts for action nodes.
type ActionSchema func(actionID string) json.RawMessage

// OutputSchema describes a standalone node. Aggregate field types are resolved
// by pathSchema when the enclosing graph is available.
func (r *Registry) OutputSchema(n Node, actions ActionSchema) (map[string]any, error) {
	if n.Type == "trigger.manual" {
		if schema, ok := n.Config["input_schema"].(map[string]any); ok {
			out := maps.Clone(schema)
			props, _ := schema["properties"].(map[string]any)
			fields := maps.Clone(props)
			for key, raw := range props {
				field, _ := raw.(map[string]any)
				fields[key] = projectManualField(field)
			}
			out["properties"] = fields
			return out, nil
		}
	}
	if n.Type == "aggregate" {
		lookup := newOutputLookup(r, Graph{}, actions)
		schema, ok := lookup.node(n)
		if !ok {
			return nil, aggregateError("", "config")
		}
		return schema, nil
	}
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
			switch cfg.OutputModes[name] {
			case "", "collect":
				fields[name] = map[string]any{"type": "array", "items": schema}
			case "flatten":
				items, _ := schema["items"].(map[string]any)
				if items == nil {
					items = map[string]any{}
				}
				fields[name] = map[string]any{"type": "array", "items": items}
			default:
				fields[name] = schema
			}
		}
		for name, variable := range cfg.VariableOutputs {
			fields[name] = cfg.Variables[variable].Schema()
		}
		return map[string]any{"type": "object", "properties": fields, "additionalProperties": false}, nil
	}
	if n.Type == "branch" {
		return map[string]any{"type": "boolean"}, nil
	}
	var raw json.RawMessage
	// A script exposes the stdout object directly, without a wrapper field.
	if n.Type == "script" {
		// Configuration validation compiles the contract once. Inspect may query
		// many paths in the same schema, so projection only needs its shape.
		if _, declared := n.Config["output_schema"]; !declared {
			return map[string]any{}, nil
		}
		schema, _ := n.Config["output_schema"].(map[string]any)
		if schema["type"] != "object" {
			return nil, invalidScriptSchema("")
		}
		return schema, nil
	}
	if n.Type == "connector.call" {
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
	if n.Type == "agent" && n.Config["output_mode"] != nil {
		config, err := ReadAgent(n)
		if err != nil {
			return nil, err
		}
		props, _ := schema["properties"].(map[string]any)
		if config.OutputMode == AgentStructured {
			config.OutputSchema["title"] = "结构化结果"
			props["structured"] = config.OutputSchema
			required, _ := schema["required"].([]any)
			schema["required"] = append(required, "structured")
		} else if config.OutputMode == AgentText {
			delete(props, "structured")
		}
	}
	return schema, nil
}

func (r *Registry) pathSchema(g Graph, path string, actions ActionSchema) (map[string]any, bool) {
	return newOutputLookup(r, g, actions).path(path)
}

// projectManualField expands a declared manual field into the schema used by
// the variable tree: media markers become full MediaRef shapes, structured
// items/properties recurse so storyboard sub-fields stay selectable.
func projectManualField(field map[string]any) map[string]any {
	if kind, _ := field["x-ainp-media"].(string); kind != "" {
		media := MediaSchema(kind, field["type"] == "array")
		media["title"] = field["title"]
		if field["type"] == "array" {
			if v, ok := field["minItems"]; ok {
				media["minItems"] = v
			}
			if v, ok := field["maxItems"]; ok {
				media["maxItems"] = v
			}
		}
		return media
	}
	out := maps.Clone(field)
	delete(out, "x-ainp-max-bytes")
	if items, ok := field["items"].(map[string]any); ok {
		out["items"] = projectManualField(items)
	}
	if props, ok := field["properties"].(map[string]any); ok {
		children := map[string]any{}
		for key, raw := range props {
			child, _ := raw.(map[string]any)
			children[key] = projectManualField(child)
		}
		out["properties"] = children
	}
	return out
}

// A graph-scoped cache bounds schema inference across chains of aggregate nodes.
type outputLookup struct {
	registry *Registry
	graph    Graph
	actions  ActionSchema
	cache    map[string]map[string]any
}

func newOutputLookup(r *Registry, g Graph, actions ActionSchema) *outputLookup {
	return &outputLookup{r, g, actions, map[string]map[string]any{}}
}

func (l *outputLookup) node(n Node) (map[string]any, bool) {
	if schema, ok := l.cache[n.ID]; ok {
		return schema, schema != nil
	}
	l.cache[n.ID] = nil // Reject recursive references in invalid drafts.
	if n.Type != "aggregate" {
		schema, err := l.registry.OutputSchema(n, l.actions)
		if err != nil {
			return nil, false
		}
		l.cache[n.ID] = schema
		return schema, true
	}
	groups, err := aggregateGroups(n, "")
	if err != nil {
		return nil, false
	}
	fields := map[string]any{}
	for _, group := range groups {
		if l.graph.Nodes == nil {
			fields[group.Name] = map[string]any{}
			continue
		}
		schema, ok := l.path(group.Sources[0])
		if !ok {
			return nil, false
		}
		fields[group.Name] = schema
	}
	schema := map[string]any{"type": "object", "properties": fields, "additionalProperties": false}
	l.cache[n.ID] = schema
	return schema, true
}

func (l *outputLookup) path(path string) (map[string]any, bool) {
	if path == "$input" || strings.HasPrefix(path, "$input/") {
		for _, n := range l.graph.Nodes {
			if n.Type == "trigger.manual" && n.Config["input_schema"] != nil {
				path = "$nodes/" + strings.NewReplacer("~", "~0", "/", "~1").Replace(n.ID) + strings.TrimPrefix(path, "$input")
				break
			}
		}
	}
	source, mapped := PathSource(path)
	if !mapped {
		return map[string]any{}, true
	}
	for _, n := range l.graph.Nodes {
		if n.ID != source {
			continue
		}
		schema, ok := l.node(n)
		if !ok {
			return nil, false
		}
		return descendSchema(schema, strings.Split(path, "/")[2:], n.Type == "trigger.manual")
	}
	return nil, false
}

func descendSchema(schema map[string]any, parts []string, manual bool) (map[string]any, bool) {
	for _, part := range parts {
		key := unescape(part)
		kind := aggregateType(schema["type"])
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
				if schema["additionalProperties"] == false || (manual && props != nil) {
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
	for _, field := range slices.Sorted(maps.Keys(cfg.OutputModes)) {
		mode := cfg.OutputModes[field]
		if _, ok := cfg.Output[field]; !ok || mode != "collect" && mode != "flatten" && mode != "first_non_null" && mode != "last_non_null" {
			return IterationError(lang, "output", n.ID, field)
		}
	}
	for _, field := range slices.Sorted(maps.Keys(cfg.Output)) {
		path := cfg.Output[field]
		_, mapped := PathSource(path)
		if !mapped || !ValidPath(path) {
			return IterationError(lang, "output", n.ID, path)
		}
		spec, ok := r.pathSchema(cfg.Graph, path, actions)
		if !ok || cfg.OutputModes[field] == "flatten" && !allowsArray(spec["type"]) {
			return IterationError(lang, "output", n.ID, path)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.Variables)) {
		variable := cfg.Variables[name]
		if err := variable.Validate(name); err != nil {
			return IterationError(lang, "config", n.ID, err)
		}
		if variable.Source != "" {
			source, mapped := PathSource(variable.Source)
			if !ValidPath(variable.Source) || mapped && !outer.Ancestors()[n.ID][source] {
				return IterationError(lang, "input", n.ID, variable.Source)
			}
			sourceSchema, ok := r.pathSchema(outer, variable.Source, actions)
			if !ok || !allowsKind(sourceSchema["type"], variable.Type) {
				return IterationError(lang, "input", n.ID, variable.Source)
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.VariableOutputs)) {
		variable := cfg.VariableOutputs[name]
		if _, exists := cfg.Output[name]; exists {
			return IterationError(lang, "output", n.ID, name)
		}
		if _, exists := cfg.Variables[variable]; !exists || name == "" {
			return IterationError(lang, "output", n.ID, name)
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

func allowsKind(kind any, wanted string) bool {
	switch value := kind.(type) {
	case nil:
		return true
	case string:
		return value == wanted || wanted == "number" && value == "integer"
	case []any:
		for _, member := range value {
			if allowsKind(member, wanted) {
				return true
			}
		}
	}
	return false
}

func AllowsVariableType(kind any, wanted string) bool { return allowsKind(kind, wanted) }

func (r *Registry) ScopedPathSchema(g Graph, path string, scope *ItemScope, actions ActionSchema) (map[string]any, bool) {
	return newOutputLookup(r, g, actions).scopedPath(path, scope)
}

// ValidateBindings shares graph-aware checks between publication and isolated
// debugging. Unknown script outputs remain open, declared item fields do not.
func (r *Registry) ValidateBindings(g Graph, n Node, parents map[string]bool, scope *ItemScope, actions ActionSchema, lang string) error {
	lookup := newOutputLookup(r, g, actions)
	exists := func(path string) bool {
		_, ok := lookup.scopedPath(path, scope)
		return ok
	}
	mapping, _ := n.Config["mapping"].(map[string]any)
	for _, field := range slices.Sorted(maps.Keys(mapping)) {
		value := mapping[field]
		path, ok := value.(string)
		source, mapped := PathSource(path)
		if field == "" || !ok || !ValidPath(path, scope) || mapped && !parents[source] || !exists(path) {
			return &BindingError{Field: "mapping." + field, Path: path, Cause: MappingPathError(lang, n.ID, fmt.Sprint(value))}
		}
	}
	if n.Type == "branch" {
		if err := validateBranchPaths(n, parents, lang, exists, scope); err != nil {
			return err
		}
	}
	if err := r.ValidateMediaPaths(g, n, parents, scope, actions); err != nil {
		return err
	}
	return validateTemplatePaths(n, parents, scope, true, lang, exists)
}

func (l *outputLookup) scopedPath(path string, scope *ItemScope) (map[string]any, bool) {
	if scope != nil {
		if path == "$index" {
			return map[string]any{"type": "integer"}, true
		}
		if path == "$item" || strings.HasPrefix(path, "$item/") {
			return descendSchema(scope.Schema, strings.Split(path, "/")[1:], false)
		}
		if strings.HasPrefix(path, "$vars/") {
			parts := strings.Split(path, "/")
			spec, ok := scope.VariableSchema[unescape(parts[1])]
			if !ok {
				return nil, false
			}
			return descendSchema(spec, parts[2:], false)
		}
	}
	return l.path(path)
}
