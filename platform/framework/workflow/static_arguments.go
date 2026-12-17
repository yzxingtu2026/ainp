package workflow

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
)

// CheckStaticArguments validates the known part of the eventual Arguments object.
// Dynamic values retain their presence for required checks. Value-dependent
// constraints are left to the Action or connector when those values exist.
func (r *Registry) CheckStaticArguments(g Graph, n Node, scope *ItemScope, actions ActionSchema, contract json.RawMessage) (bool, error) {
	if len(contract) == 0 {
		return true, nil
	}
	spec, err := compile(contract, false)
	if err != nil {
		return false, err
	}
	literals, _ := n.Config["arguments"].(map[string]any)
	mapping, _ := n.Config["mapping"].(map[string]any)
	values := map[string]any{}
	maps.Copy(values, literals)
	maps.Copy(values, mapping)
	for _, key := range spec.Required {
		if _, ok := values[key]; !ok {
			return false, &BindingError{Field: "arguments." + key, Cause: fmt.Errorf("缺少必填参数 %s", key)}
		}
	}
	dynamic := false
	for _, key := range slices.Sorted(maps.Keys(values)) {
		field := "arguments." + key
		value := values[key]
		path, mapped := mapping[key].(string)
		if mapped {
			field = "mapping." + key
		}
		prop := spec.Properties[key]
		if prop == nil && spec.AdditionalProperties == false {
			return false, &BindingError{Field: field, Cause: fmt.Errorf("参数 %s 未声明", key)}
		}
		if !mapped {
			if text, ok := value.(string); ok {
				if match := expression.FindStringSubmatch(text); len(match) > 0 && match[0] == text {
					path = match[1]
				}
			}
		}
		if mapped || containsTemplate(value) {
			dynamic = true
			if path != "" && prop != nil && len(prop.Types) > 0 {
				source, ok := r.ScopedPathSchema(g, path, scope, actions)
				if !ok || !slices.ContainsFunc(prop.Types, func(want string) bool { return allowsKind(source["type"], want) }) {
					return false, &BindingError{Field: field, Path: path, Cause: fmt.Errorf("参数 %s 的来源类型不兼容", key)}
				}
			}
			continue
		}
		if prop != nil {
			if err := prop.Validate(value); err != nil {
				return false, &BindingError{Field: field, Cause: fmt.Errorf("参数 %s 不符合输入结构", key)}
			}
		}
	}
	if !dynamic && spec.Validate(values) != nil {
		return false, &BindingError{Field: "arguments", Cause: fmt.Errorf("参数不符合输入结构")}
	}
	return dynamic, nil
}
func containsTemplate(value any) bool {
	switch v := value.(type) {
	case string:
		return HasTemplate(v)
	case map[string]any:
		for _, child := range v {
			if containsTemplate(child) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(v, containsTemplate)
	}
	return false
}
