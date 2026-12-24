package workflow

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
)

var expression = regexp.MustCompile(`\$\{([^{}]+)\}`)

// Script arguments historically accepted arbitrary shell-style placeholders.
// Only workflow references opt into interpolation. Never parse script source.
var scriptExpression = regexp.MustCompile(`\$\{(\$(?:input|nodes|item|index|vars)(?:/[^{}]*)?)\}`)

func templateExpression(n Node) *regexp.Regexp {
	if n.Type == "script" {
		return scriptExpression
	}
	return expression
}

type TemplateNullPolicy int

const (
	TemplateNullStrict TemplateNullPolicy = iota
	TemplateNullEmpty
)

// templateFields is shared by compilation and execution. Any node exposing an
// arguments object (built-in action/connector/agent/media and extensions such as
// ai.web_search / ai.web_read) interpolates workflow templates. Agent messages and
// media prompts live inside arguments. A branch is decoded separately because only
// literal operands are template fields.
func templateFields(n Node) (map[string]any, TemplateNullPolicy) {
	fields := make(map[string]any)
	var keys []string
	policy := TemplateNullEmpty
	switch {
	case n.Type == "script":
		// A mapping completely replaces the corresponding argument, even if its
		// stored default points to a field that is no longer reachable.
		args, _ := n.Config["arguments"].(map[string]any)
		mapping, _ := n.Config["mapping"].(map[string]any)
		if len(mapping) > 0 {
			args = maps.Clone(args)
			for key := range mapping {
				delete(args, key)
			}
		}
		fields["arguments"] = args
	case n.Type == "http":
		keys = []string{"url", "body", "headers", "query"}
		policy = TemplateNullStrict
	case n.Type == "branch":
		if legacy, ok := n.Config["condition"].(string); ok && expression.MatchString(legacy) {
			fields["condition"] = legacy
		}
		rules, _ := n.Config["rules"].([]any)
		for i, raw := range rules {
			rule, _ := raw.(map[string]any)
			if text, ok := rule["right"].(string); ok {
				fields[rightField(i)] = text
			}
		}
	default:
		keys = []string{"arguments"}
	}
	for _, key := range keys {
		if value, ok := n.Config[key]; ok {
			fields[key] = value
		}
	}
	return fields, policy
}

// HasTemplate reports whether a field contains a runtime template expression.
func HasTemplate(text string) bool { return expression.MatchString(text) }

// HasArgumentTemplate distinguishes a workflow binding from a script literal.
func (n Node) HasArgumentTemplate(text string) bool { return templateExpression(n).MatchString(text) }

// TemplateReferencesNode examines only the fields the executor interpolates.
func TemplateReferencesNode(n Node, id string) bool {
	var contains func(any) bool
	contains = func(v any) bool {
		switch value := v.(type) {
		case string:
			for _, m := range templateExpression(n).FindAllStringSubmatch(value, -1) {
				if source, ok := PathSource(m[1]); ok && source == id {
					return true
				}
			}
		case map[string]any:
			for _, child := range value {
				if contains(child) {
					return true
				}
			}
		case []any:
			for _, child := range value {
				if contains(child) {
					return true
				}
			}
		}
		return false
	}
	fields, _ := templateFields(n)
	return contains(fields)
}

func rightField(index int) string { return fmt.Sprintf("rules[%d].right", index) }

func (b *NodeBindings) resolveTemplateFields(n Node, input json.RawMessage, parents Outputs, scope ...*ItemScope) (map[string]any, error) {
	fields, policy := templateFields(n)
	for key, value := range fields {
		resolved, err := b.resolveTemplateValue(templateExpression(n), value, input, parents, policy, scope...)
		if err != nil {
			return nil, err
		}
		fields[key] = resolved
	}
	return fields, nil
}

// ResolveTemplateValue makes a fresh tree and never expands substituted data.
// A sole expression preserves its original JSON type, including null.
func (b *NodeBindings) ResolveTemplateValue(value any, input json.RawMessage, parents Outputs, policy TemplateNullPolicy, scope ...*ItemScope) (any, error) {
	return b.resolveTemplateValue(expression, value, input, parents, policy, scope...)
}

func (b *NodeBindings) resolveTemplateValue(pattern *regexp.Regexp, value any, input json.RawMessage, parents Outputs, policy TemplateNullPolicy, scope ...*ItemScope) (any, error) {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, item := range v {
			x, err := b.resolveTemplateValue(pattern, item, input, parents, policy, scope...)
			if err != nil {
				return nil, err
			}
			out[k] = x
		}
		return out, nil
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			x, err := b.resolveTemplateValue(pattern, item, input, parents, policy, scope...)
			if err != nil {
				return nil, err
			}
			out[i] = x
		}
		return out, nil
	case string:
		matches := pattern.FindAllStringSubmatchIndex(v, -1)
		if len(matches) == 0 {
			return v, nil
		}
		var text strings.Builder
		last := 0
		for _, m := range matches {
			path := v[m[2]:m[3]]
			// In a compiled body only direct predecessors are permitted. A
			// missing predecessor was skipped; a missing field still fails.
			source, mapped := PathSource(path)
			_, present := parents[source]
			skipped := policy == TemplateNullEmpty && len(scope) > 0 && scope[0] != nil && mapped && !present
			x, err := b.resolvePath(path, input, parents, skipped, scope...)
			if err != nil {
				return nil, err
			}
			if m[0] == 0 && m[1] == len(v) {
				return x, nil
			}
			if x == nil && policy == TemplateNullEmpty {
				x = ""
			}
			switch x.(type) {
			case string, bool, json.Number:
			default:
				if policy == TemplateNullStrict {
					return nil, fmt.Errorf("HTTP 文本插值须为标量")
				}
				const key = "workflow.template.scalar"
				lang := "zh-CN"
				if b != nil {
					lang = b.lang
				}
				message := i18n.T(lang, key)
				if message == key {
					message = "文本插值须为标量"
				}
				return nil, fmt.Errorf("%s", message)
			}
			text.WriteString(v[last:m[0]])
			fmt.Fprint(&text, x)
			last = m[1]
		}
		text.WriteString(v[last:])
		return text.String(), nil
	}
	return value, nil
}

// BindingError retains the editable field and path without requiring callers to parse localized text.
type BindingError struct {
	Field, Path string
	Cause       error
}

func (e *BindingError) Error() string { return e.Cause.Error() }
func (e *BindingError) Unwrap() error { return e.Cause }

// ValidateTemplatePaths checks references against the same scope as mapping.
// HTTP retains its original diagnostics and optional offline scope check.
func ValidateTemplatePaths(n Node, parents map[string]bool, scope *ItemScope, scopedBindings bool, lang string) error {
	return validateTemplatePaths(n, parents, scope, scopedBindings, lang, nil)
}
func validateTemplatePaths(n Node, parents map[string]bool, scope *ItemScope, scopedBindings bool, lang string, exists func(string) bool) error {
	var visit func(string, any) error
	visit = func(field string, value any) error {
		switch v := value.(type) {
		case string:
			for _, m := range templateExpression(n).FindAllStringSubmatch(v, -1) {
				path := m[1]
				source, mapped := PathSource(path)
				if !scopedBindings && !(path == "$index" || path == "$item" || strings.HasPrefix(path, "$item/")) {
					continue
				}
				if !ValidPath(path, scope) || mapped && !parents[source] || exists != nil && !exists(path) {
					if n.Type == "http" {
						return &BindingError{field, path, IterationError(lang, "path", n.ID, path)}
					}
					const key = "workflow.template.path"
					format := i18n.T(lang, key)
					if format == key {
						format = "节点 %s 的字段 %s 中模板路径 %s 无效或来源不可达"
					}
					return &BindingError{field, path, fmt.Errorf(format, n.ID, field, path)}
				}
			}
		case map[string]any:
			for _, key := range slices.Sorted(maps.Keys(v)) {
				item := v[key]
				if err := visit(field+"."+key, item); err != nil {
					return err
				}
			}
		case []any:
			for i, item := range v {
				if err := visit(fmt.Sprintf("%s[%d]", field, i), item); err != nil {
					return err
				}
			}
		}
		return nil
	}
	fields, _ := templateFields(n)
	for _, field := range slices.Sorted(maps.Keys(fields)) {
		value := fields[field]
		if err := visit(field, value); err != nil {
			return err
		}
	}
	return nil
}
