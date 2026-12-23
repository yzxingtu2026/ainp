package setting

import (
	"encoding/json"
	"fmt"
	"reflect"
)

// alternatives returns a single leaf or a flat disjunction of leaves.
func (w VisibleWhen) alternatives() []VisibilityCondition {
	if w.AnyOf != nil {
		return w.AnyOf
	}
	return []VisibilityCondition{{Field: w.Field, Eq: w.Eq, In: w.In}}
}

func validateVisibleWhenGraph(def Definition, fieldKeys map[string]struct{}) error {
	edges := make(map[string][]string)
	secrets := make(map[string]bool)
	for _, field := range def.Fields {
		secrets[field.Key] = field.Type == FieldSecret
	}
	for _, field := range def.Fields {
		w := field.VisibleWhen
		if w == nil {
			continue
		}
		if w.AnyOf != nil && (len(w.AnyOf) == 0 || w.Field != "" || w.Eq != nil || w.In != nil) {
			return fmt.Errorf("visible_when.any_of must be a non-empty list without sibling conditions: %s.%s", def.Key, field.Key)
		}
		for _, leaf := range w.alternatives() {
			if _, ok := fieldKeys[leaf.Field]; !ok || leaf.Field == field.Key || secrets[leaf.Field] {
				return fmt.Errorf("invalid visible_when dependency %q: %s.%s", leaf.Field, def.Key, field.Key)
			}
			if (leaf.Eq != nil) == (leaf.In != nil) || leaf.In != nil && len(leaf.In) == 0 {
				return fmt.Errorf("visible_when leaf requires exactly one of eq or non-empty in: %s.%s", def.Key, field.Key)
			}
			edges[field.Key] = append(edges[field.Key], leaf.Field)
		}
	}
	visiting, done := map[string]bool{}, map[string]bool{}
	var visit func(string) error
	visit = func(key string) error {
		if done[key] {
			return nil
		}
		if visiting[key] {
			return fmt.Errorf("visible_when cycle detected involving %s.%s", def.Key, key)
		}
		visiting[key] = true
		for _, dep := range edges[key] {
			if err := visit(dep); err != nil {
				return err
			}
		}
		done[key] = true
		return nil
	}
	for key := range edges {
		if err := visit(key); err != nil {
			return err
		}
	}
	return nil
}

// IsFieldVisible evaluates each alternative through its own visible ancestors.
func IsFieldVisible(def Definition, values map[string]any, fieldKey string) bool {
	byKey := make(map[string]Field, len(def.Fields))
	for _, field := range def.Fields {
		byKey[field.Key] = field
	}
	memo := map[string]bool{}
	var visible func(string) bool
	visible = func(key string) bool {
		if v, ok := memo[key]; ok {
			return v
		}
		field, ok := byKey[key]
		if !ok {
			return false
		}
		if field.VisibleWhen == nil {
			return true
		}
		memo[key] = false // fail closed on recursive references in unregistered definitions
		for _, leaf := range field.VisibleWhen.alternatives() {
			if !visible(leaf.Field) {
				continue
			}
			actual, exists := values[leaf.Field]
			if !exists {
				actual = byKey[leaf.Field].Default
			}
			match := leaf.Eq != nil && valuesEqual(actual, leaf.Eq)
			for _, v := range leaf.In {
				match = match || valuesEqual(actual, v)
			}
			if match {
				memo[key] = true
				return true
			}
		}
		return false
	}
	return visible(fieldKey)
}

func valuesEqual(left, right any) bool {
	if left == nil && right == nil {
		return true
	}
	if left == nil || right == nil {
		return false
	}
	if lf, lok := asFloat(left); lok {
		if rf, rok := asFloat(right); rok {
			return lf == rf
		}
	}
	if lb, ok := left.(bool); ok {
		if rb, ok := right.(bool); ok {
			return lb == rb
		}
	}
	if ls, ok := left.(string); ok {
		if rs, ok := right.(string); ok {
			return ls == rs
		}
	}
	if la, ok := asStringSlice(left); ok {
		if ra, ok := asStringSlice(right); ok {
			if len(la) != len(ra) {
				return false
			}
			for i := range la {
				if la[i] != ra[i] {
					return false
				}
			}
			return true
		}
	}
	// Fallback for JSON-decoded shapes (e.g. []any vs typed).
	lb, errL := json.Marshal(left)
	rb, errR := json.Marshal(right)
	if errL == nil && errR == nil && string(lb) == string(rb) {
		return true
	}
	return reflect.DeepEqual(left, right)
}
