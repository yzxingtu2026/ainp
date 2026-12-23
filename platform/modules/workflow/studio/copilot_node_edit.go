package studio

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

func editNode(n *workflow.Node, op DraftOperation) error {
	switch op.Op {
	case "update_node":
		if op.Patch == nil && op.Name == nil && op.Description == nil {
			return fmt.Errorf("no node changes")
		}
		if op.Name != nil {
			n.Name = *op.Name
		}
		if op.Description != nil {
			n.Description = *op.Description
		}
	case "set_trigger":
		if !strings.HasPrefix(n.Type, "trigger.") {
			return fmt.Errorf("expected trigger")
		}
		if op.Type == "" && op.Patch == nil {
			return fmt.Errorf("missing trigger type or patch")
		}
		if op.Type != "" {
			if op.Type != "trigger.manual" && op.Type != "trigger.action_event" {
				return fmt.Errorf("unknown trigger type")
			}
			if op.Type != n.Type {
				n.Type = op.Type
				n.Config = map[string]any{}
			}
		}
	case "set_branch", "set_iteration":
		if n.Type != strings.TrimPrefix(op.Op, "set_") {
			return fmt.Errorf("unexpected node type")
		}
		if op.Source == nil && op.Patch == nil {
			return fmt.Errorf("missing source or patch")
		}
		if op.Source != nil {
			path, err := op.Source.bindingPath()
			if err != nil {
				return err
			}
			if n.Type == "iteration" {
				n.Config["input"] = path
			} else {
				delete(n.Config, "rules")
				delete(n.Config, "match")
				n.Config["condition"] = path
			}
		}
	case "set_input":
		v, err := decodeValue(op.Value)
		if err != nil {
			return err
		}
		if n.Type == "trigger.manual" && op.Field == "" {
			if v == nil {
				delete(n.Config, "input_schema")
			} else {
				n.Config["input_schema"] = v
			}
			return nil
		}
		if op.Field == "" {
			return fmt.Errorf("expected argument field")
		}
		mapping, _ := n.Config["mapping"].(map[string]any)
		delete(mapping, op.Field)
		return setEntry(n.Config, "arguments", op.Field, v, false)
	case "set_output", "set_binding", "remove_binding":
		if op.Op == "set_output" && n.Type != "end" && n.Type != "iteration" {
			return fmt.Errorf("expected end or iteration node")
		}
		return editBinding(n, op)
	default:
		return fmt.Errorf("unknown node operation")
	}
	if op.Patch == nil {
		return nil
	}
	if len(op.Patch.Set)+len(op.Patch.Unset) == 0 {
		return fmt.Errorf("empty patch")
	}
	// Disallow overlapping paths instead of relying on map iteration order.
	paths := append(sortedKeys(op.Patch.Set), op.Patch.Unset...)
	slices.Sort(paths)
	for i, path := range paths {
		if i > 0 && path == paths[i-1] {
			return fmt.Errorf("duplicate patch path %s", path)
		}
		for _, prior := range paths[:i] {
			if strings.HasPrefix(path, prior+"/") {
				return fmt.Errorf("overlapping patch paths")
			}
		}
		val, set := op.Patch.Set[path]
		var v any
		var err error
		if set {
			v, err = decodeValue(val)
			if err != nil {
				return err
			}
		}
		if err = patchConfig(n.Config, path, v, !set); err != nil {
			return err
		}
	}
	return nil
}
func setEntry(config map[string]any, group, field string, value any, remove bool) error {
	m, ok := config[group].(map[string]any)
	if !ok {
		if _, present := config[group]; present || remove {
			return fmt.Errorf("missing or invalid %s", group)
		}
		m = map[string]any{}
		config[group] = m
	}
	if remove {
		if _, ok := m[field]; !ok {
			return fmt.Errorf("missing %s field", group)
		}
		delete(m, field)
	} else {
		m[field] = value
	}
	return nil
}
func editBinding(n *workflow.Node, op DraftOperation) error {
	remove := op.Op == "remove_binding"
	path := ""
	if !remove {
		if op.Source == nil {
			return fmt.Errorf("missing source")
		}
		var err error
		path, err = op.Source.bindingPath()
		if err != nil {
			return err
		}
	}
	if op.Role != "" && op.Mode != "media" {
		return fmt.Errorf("role requires media binding")
	}
	switch op.Mode {
	case "", "mapping":
		if n.Type == "iteration.set_variable" && op.Field == "source" {
			if remove {
				if _, ok := n.Config["source"]; !ok {
					return fmt.Errorf("missing variable source")
				}
				delete(n.Config, "source")
			} else {
				delete(n.Config, "value")
				n.Config["source"] = path
			}
			return nil
		}
		if n.Type == "iteration" && op.Op != "set_output" && strings.HasPrefix(op.Field, "variables/") {
			name := strings.TrimPrefix(op.Field, "variables/")
			vars, _ := n.Config["variables"].(map[string]any)
			decl, _ := vars[name].(map[string]any)
			if decl == nil {
				return fmt.Errorf("unknown iteration variable")
			}
			if remove {
				if _, ok := decl["source"]; !ok {
					return fmt.Errorf("missing variable source")
				}
				delete(decl, "source")
			} else {
				delete(decl, "initial")
				decl["source"] = path
			}
			return nil
		}
		group := "mapping"
		if op.Op == "set_output" && n.Type == "iteration" {
			group = "output"
		}
		return setEntry(n.Config, group, op.Field, path, remove)
	case "template":
		if n.Type != "script" && n.Type != "action" && n.Type != "agent" && n.Type != "connector.call" && !workflow.IsMediaNode(*n) {
			return fmt.Errorf("unsupported argument template")
		}
		if !remove {
			mapping, _ := n.Config["mapping"].(map[string]any)
			delete(mapping, op.Field)
		} else {
			args, _ := n.Config["arguments"].(map[string]any)
			text, _ := args[op.Field].(string)
			if !n.HasArgumentTemplate(text) {
				return fmt.Errorf("field has no template binding")
			}
		}
		return setEntry(n.Config, "arguments", op.Field, "${"+path+"}", remove)
	case "media":
		if k, ok := workflow.MediaKindForNode(n.Type); n.Type != "agent" && (!ok || k.ReferenceRules.Max == 0) {
			return fmt.Errorf("unsupported media binding")
		}
		args, ok := n.Config["arguments"].(map[string]any)
		if !ok {
			args = map[string]any{}
			n.Config["arguments"] = args
		}
		refs, _ := args["references"].([]any)
		index, err := strconv.Atoi(op.Field)
		if err != nil || index < 0 || index > len(refs) || remove && index == len(refs) {
			return fmt.Errorf("invalid references index")
		}
		if remove {
			refs = slices.Delete(refs, index, index+1)
		} else {
			mapping, _ := n.Config["mapping"].(map[string]any)
			delete(mapping, "references")
			ref := map[string]any{"path": path}
			if op.Role != "" {
				ref["role"] = op.Role
			}
			if index == len(refs) {
				refs = append(refs, ref)
			} else {
				refs[index] = ref
			}
		}
		if len(refs) == 0 {
			delete(args, "references")
		} else {
			args["references"] = refs
		}
		return nil
	default:
		return fmt.Errorf("unknown binding mode")
	}
}

// Config patches address object members. Arrays are replaced as one field,
// avoiding shifting indexes or silently creating missing parents.
func patchConfig(config map[string]any, path string, value any, remove bool) error {
	if !strings.HasPrefix(path, "/") || len(path) > 512 || !workflow.ValidPath("$input"+path) {
		return fmt.Errorf("invalid config pointer")
	}
	parts := strings.Split(path[1:], "/")
	if parts[0] == "graph" {
		return fmt.Errorf("edit iteration bodies through scope")
	}
	current := config
	for i, raw := range parts {
		key := strings.NewReplacer("~1", "/", "~0", "~").Replace(raw)
		if key == "" {
			return fmt.Errorf("empty pointer segment")
		}
		if i == len(parts)-1 {
			if remove {
				if _, ok := current[key]; !ok {
					return fmt.Errorf("missing config path %s", path)
				}
				delete(current, key)
			} else {
				current[key] = value
			}
			return nil
		}
		next, ok := current[key].(map[string]any)
		if !ok {
			return fmt.Errorf("unknown config parent %s", path)
		}
		current = next
	}
	return nil
}
