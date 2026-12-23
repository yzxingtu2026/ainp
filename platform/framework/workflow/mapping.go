package workflow

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

// ItemScope is present only while invoking an iteration body.
type ItemScope struct {
	Schema         map[string]any // compile-time item schema
	VariableSchema map[string]map[string]any
	VariableDecls  map[string]IterationVariable
	Variables      *IterationVariables
	Item           json.RawMessage
	Index          int
	ParentRunID    string
}

func ValidPath(path string, scope ...*ItemScope) bool {
	for i := 0; i < len(path); i++ {
		if path[i] == '~' {
			i++
			if i == len(path) || (path[i] != '0' && path[i] != '1') {
				return false
			}
		}
	}
	if len(scope) > 0 && scope[0] != nil {
		if path == "$index" || path == "$item" || strings.HasPrefix(path, "$item/") || path == "$vars" || strings.HasPrefix(path, "$vars/") {
			return true
		}
	} else if path == "$input" || strings.HasPrefix(path, "$input/") {
		return true
	}
	rest, ok := strings.CutPrefix(path, "$nodes/")
	return ok && rest != "" && rest[0] != '/'
}

// PathSource returns the decoded predecessor ID for a valid $nodes path.
func PathSource(path string) (string, bool) {
	rest, ok := strings.CutPrefix(path, "$nodes/")
	if !ok {
		return "", false
	}
	id, _, _ := strings.Cut(rest, "/")
	return unescape(id), true
}

// Resolve selects a JSON value from run input or one selected predecessor.
func Resolve(path string, input json.RawMessage, parents Outputs, scope ...*ItemScope) (any, error) {
	return (*NodeBindings)(nil).resolvePath(path, input, parents, false, scope...)
}

func (b *NodeBindings) resolvePath(path string, input json.RawMessage, parents Outputs, missingAsNull bool, scope ...*ItemScope) (any, error) {
	if !ValidPath(path, scope...) {
		return nil, b.pathError(path, "字段映射路径无效")
	}
	parts := strings.Split(path, "/")
	raw := input
	idx := 1
	switch parts[0] {
	case "$index":
		return json.Number(strconv.Itoa(scope[0].Index)), nil
	case "$item":
		raw = scope[0].Item
	case "$vars":
		if scope[0].Variables == nil {
			return nil, b.pathError(path, "循环变量不可用")
		}
		raw, _ = json.Marshal(scope[0].Variables.Snapshot())
	}
	if source, mapped := PathSource(path); mapped {
		v, skipped, err := b.source(path, source, parents, missingAsNull)
		if err != nil || skipped {
			return nil, err
		}
		raw = json.RawMessage(v)
		idx = 2
	}
	var value any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err := d.Decode(&value); err != nil {
		return nil, b.pathError(path, "字段映射来源不是有效 JSON")
	}
	for _, key := range parts[idx:] {
		key = unescape(key)
		switch v := value.(type) {
		case map[string]any:
			var ok bool
			value, ok = v[key]
			if !ok {
				if missingAsNull {
					return nil, nil
				}
				return nil, b.pathError(path, "字段映射未找到目标字段")
			}
		case []any:
			i, err := strconv.Atoi(key)
			if err != nil || i < 0 || i >= len(v) {
				if missingAsNull {
					return nil, nil
				}
				return nil, b.pathError(path, "字段映射数组下标无效")
			}
			value = v[i]
		default:
			if missingAsNull {
				return nil, nil
			}
			return nil, b.pathError(path, "字段映射无法继续读取")
		}
	}
	return value, nil
}

func unescape(key string) string {
	return strings.ReplaceAll(strings.ReplaceAll(key, "~1", "/"), "~0", "~")
}

// Arguments overlays resolved top-level fields onto literal arguments.
func Arguments(n Node, input json.RawMessage, parents Outputs, scope ...*ItemScope) (json.RawMessage, error) {
	return (*NodeBindings)(nil).Arguments(n, input, parents, scope...)
}

func (b *NodeBindings) Arguments(n Node, input json.RawMessage, parents Outputs, scope ...*ItemScope) (json.RawMessage, error) {
	args := map[string]any{}
	literals, _ := n.Config["arguments"].(map[string]any)
	mappings, _ := n.Config["mapping"].(map[string]any)
	fields, policy := templateFields(n)
	_, templates := fields["arguments"]
	for k, v := range literals {
		if _, mapped := mappings[k]; mapped {
			continue
		}
		if k == "references" && (IsMediaNode(n) || n.Type == "agent") {
			var err error
			v, err = b.mediaValues(n, input, parents, scope...)
			if err != nil {
				return nil, err
			}
		} else if templates {
			var err error
			v, err = b.resolveTemplateValue(templateExpression(n), v, input, parents, policy, scope...)
			if err != nil {
				return nil, err
			}
		}
		args[k] = v
	}
	for k, v := range mappings {
		path, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("字段映射必须为路径")
		}
		value, err := b.resolvePath(path, input, parents, false, scope...)
		if err != nil {
			return nil, err
		}
		args[k] = value
	}
	return json.Marshal(args)
}

// EventInput filters the completion summary before assembling the run input.
func (cfg ActionEventConfig) EventInput(payload json.RawMessage) (json.RawMessage, bool, error) {
	for path, want := range cfg.Filters {
		got, err := Resolve(path, payload, nil)
		if err != nil {
			return nil, false, nil
		}
		var value any
		decoder := json.NewDecoder(bytes.NewReader(want))
		decoder.UseNumber()
		if err := decoder.Decode(&value); err != nil {
			return nil, false, err
		}
		if !reflect.DeepEqual(got, value) {
			return nil, false, nil
		}
	}
	input := make(map[string]any, len(cfg.Mapping))
	for key, path := range cfg.Mapping {
		v, err := Resolve(path, payload, nil)
		if err != nil {
			return nil, true, err
		}
		input[key] = v
	}
	raw, err := json.Marshal(input)
	return raw, true, err
}
