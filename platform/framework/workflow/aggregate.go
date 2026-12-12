package workflow

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
)

const aggregateSchema = `{
 "type":"object","additionalProperties":false,"required":["groups"],"properties":{
  "groups":{"title":"聚合分组","type":"array","minItems":1,"maxItems":16,"items":{
   "type":"object","additionalProperties":false,"required":["name","sources"],"properties":{
    "name":{"title":"输出字段名","type":"string","minLength":1},
    "sources":{"title":"有序候选","type":"array","minItems":1,"maxItems":8,"items":{"type":"string"}}
   }
  }}
 }
}`

type aggregateGroup struct {
	Name    string   `json:"name"`
	Sources []string `json:"sources"`
}

func aggregateError(lang, key string, args ...any) error {
	key = "workflow.aggregate." + key
	format := i18n.T(lang, key)
	if format == key {
		return fmt.Errorf("%s %v", key, args)
	}
	return fmt.Errorf(format, args...)
}

func aggregateGroups(n Node, lang string) ([]aggregateGroup, error) {
	var cfg struct {
		Groups []aggregateGroup `json:"groups"`
	}
	raw, err := json.Marshal(n.Config)
	if err != nil || json.Unmarshal(raw, &cfg) != nil || len(cfg.Groups) < 1 || len(cfg.Groups) > 16 {
		return nil, aggregateError(lang, "config")
	}
	names := map[string]bool{}
	for i, group := range cfg.Groups {
		if strings.TrimSpace(group.Name) == "" || len(group.Name) > 128 || names[group.Name] || portable(map[string]any{group.Name: ""}) != nil {
			return nil, aggregateError(lang, "name", i+1)
		}
		names[group.Name] = true
		if len(group.Sources) < 1 || len(group.Sources) > 8 {
			return nil, aggregateError(lang, "config")
		}
		for j, path := range group.Sources {
			if _, mapped := PathSource(path); !mapped || !ValidPath(path) {
				return nil, aggregateError(lang, "path", group.Name, j+1)
			}
		}
	}
	return cfg.Groups, nil
}

// ValidateAggregate checks every candidate even when an earlier candidate usually wins.
func (r *Registry) ValidateAggregate(g Graph, n Node, upstream map[string]bool, actions ActionSchema, lang string) error {
	groups, err := aggregateGroups(n, lang)
	if err != nil {
		return err
	}
	lookup := newOutputLookup(r, g, actions)
	for _, group := range groups {
		var known string
		for i, path := range group.Sources {
			source, _ := PathSource(path)
			if !upstream[source] {
				return aggregateError(lang, "path", group.Name, i+1)
			}
			schema, ok := lookup.path(path)
			if !ok {
				return aggregateError(lang, "path", group.Name, i+1)
			}
			kind := aggregateType(schema["type"])
			if kind == "" {
				continue
			}
			if known != "" && kind != known {
				return aggregateError(lang, "type", group.Name, i+1)
			}
			known = kind
		}
	}
	return nil
}

func aggregateType(value any) string {
	if kind, ok := value.(string); ok {
		return kind
	}
	var kinds []string
	if union, ok := value.([]any); ok {
		for _, item := range union {
			if kind, ok := item.(string); ok && kind != "null" {
				kinds = append(kinds, kind)
			}
		}
	}
	slices.Sort(kinds)
	return strings.Join(kinds, "|")
}

type AggregateMatch struct {
	Name    string `json:"name"`
	Matched *int   `json:"matched"`
	Skipped []int  `json:"skipped"`
}

// EvaluateAggregate records one-based candidate positions without duplicating business data in the trace.
func (b *NodeBindings) EvaluateAggregate(n Node, parents Outputs, lang string) (map[string]any, []AggregateMatch, error) {
	groups, err := aggregateGroups(n, lang)
	if err != nil {
		return nil, nil, err
	}
	output := make(map[string]any, len(groups))
	trace := make([]AggregateMatch, 0, len(groups))
	for _, group := range groups {
		match := AggregateMatch{Name: group.Name, Skipped: []int{}}
		output[group.Name] = nil
		for i, path := range group.Sources {
			position := i + 1
			source, _ := PathSource(path)
			raw, skipped, err := b.source(path, source, parents, true)
			if err != nil {
				return nil, nil, err
			}
			if skipped {
				match.Skipped = append(match.Skipped, position)
				continue
			}
			if match.Matched != nil {
				continue
			}
			value, err := Resolve(path, nil, Outputs{source: raw})
			if err != nil {
				return nil, nil, aggregateError(lang, "path", group.Name, position)
			}
			if value != nil {
				match.Matched = &position
				output[group.Name] = value
			}
		}
		trace = append(trace, match)
	}
	return output, trace, nil
}
