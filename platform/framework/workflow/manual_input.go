package workflow

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"slices"
	"sort"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/errs"
)

type manualConfig struct {
	InputSchema *ManualInputSchema `json:"input_schema,omitempty" title:"运行输入结构"`
}

type ManualInputSchema struct {
	Type       string                      `json:"type" validate:"required,oneof=object" title:"结构类型"`
	Properties map[string]ManualInputField `json:"properties" validate:"required,max=32" title:"输入字段"`
	Required   []string                    `json:"required,omitempty" title:"必填字段"`
}

type ManualInputField struct {
	Media       string          `json:"x-ainp-media,omitempty" title:"素材类型"`
	Type        string          `json:"type" title:"字段类型"`
	Title       string          `json:"title" title:"中文标题"`
	Description string          `json:"description,omitempty" title:"字段说明"`
	Default     json.RawMessage `json:"default,omitempty" title:"默认值"`
}

// Read only the manual trigger. Event triggers define their own mapping.
func (g Graph) ManualInputSchema() (*ManualInputSchema, error) {
	for _, n := range g.Nodes {
		if n.Type == "trigger.manual" {
			return manualSchema(n)
		}
	}
	return nil, nil
}

func manualSchema(n Node) (*ManualInputSchema, error) {
	value, exists := n.Config["input_schema"]
	if !exists {
		return nil, nil
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var schema ManualInputSchema
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&schema); err != nil || schema.Type != "object" || schema.Properties == nil || len(schema.Properties) > 32 {
		return nil, fmt.Errorf("输入结构须为最多包含 32 个顶层字段的对象")
	}
	if err := checkTitles(value); err != nil {
		return nil, err
	}
	required := map[string]bool{}
	for _, k := range schema.Required {
		if _, ok := schema.Properties[k]; !ok || required[k] {
			return nil, fmt.Errorf("必填字段 %q 未定义或重复", k)
		}
		required[k] = true
	}
	for key, field := range schema.Properties {
		if !logicalID.MatchString(key) || portable(map[string]any{key: ""}) != nil || key == "constructor" || key == "prototype" {
			return nil, fmt.Errorf("输入字段名 %q 无效", key)
		}
		if !slices.Contains([]string{"string", "number", "integer", "boolean", "object", "array"}, field.Type) || strings.TrimSpace(field.Title) == "" {
			return nil, fmt.Errorf("输入字段 %q 的类型或标题无效", key)
		}
		if field.Media != "" && (field.Media != "image" || field.Type != "array" && field.Type != "object" || field.Default != nil) {
			return nil, fmt.Errorf("输入字段 %q 的图片类型无效或包含固定默认值", key)
		}
		if field.Default != nil && !field.accepts(field.Default) {
			return nil, fmt.Errorf("输入字段 %q 的默认值类型不符", key)
		}
	}
	return &schema, nil
}

func (f ManualInputField) accepts(raw json.RawMessage) bool {
	if f.Media != "" {
		var value any
		if json.Unmarshal(raw, &value) != nil {
			return false
		}
		items, list := value.([]any)
		if list != (f.Type == "array") {
			return false
		}
		if !list {
			items = []any{value}
		}
		for _, item := range items {
			row, ok := item.(map[string]any)
			id, _ := row["attachment_id"].(string)
			rev, _ := row["revision"].(string)
			if !ok || !uuidValue.MatchString(id) || !sha256Value.MatchString(rev) || row["media_type"] != f.Media || !validMIME(row) || len(row) > 3 && (len(row) != 4 || row["mime"] == nil) {
				return false
			}
		}
		return true
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return false
	}
	switch raw[0] {
	case '"':
		return f.Type == "string"
	case '{':
		return f.Type == "object"
	case '[':
		return f.Type == "array"
	case 't', 'f':
		return f.Type == "boolean"
	case 'n':
		return false
	default:
		if f.Type != "integer" {
			return f.Type == "number"
		}
		n, ok := new(big.Rat).SetString(string(raw))
		return ok && n.IsInt()
	}
}

// PrepareInput validates the immutable version before its run and outbox event are inserted.
func (g Graph) PrepareInput(input json.RawMessage) (json.RawMessage, error) {
	if g.UsesMedia() {
		if err := CheckMediaSnapshot(input); err != nil {
			return nil, invalidRunInput(errs.FieldError{Field: "input", Message: err.Error()})
		}
	}
	schema, err := g.ManualInputSchema()
	if err != nil || schema == nil {
		return input, err
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(input, &values); err != nil || values == nil {
		return nil, invalidRunInput(errs.FieldError{Field: "input", Message: "输入字段类型不符", MessageKey: "validation.workflow_input_type"})
	}
	var issues []errs.FieldError
	for k, field := range schema.Properties {
		value, exists := values[k]
		switch {
		case exists && !field.accepts(value):
			issues = append(issues, errs.FieldError{Field: "input." + k, Message: "输入字段类型不符", MessageKey: "validation.workflow_input_type"})
		case !exists && slices.Contains(schema.Required, k):
			issues = append(issues, errs.FieldError{Field: "input." + k, Message: "此字段为必填项", MessageKey: "validation.required"})
		case !exists && field.Default != nil:
			values[k] = field.Default
		}
	}
	if len(issues) > 0 {
		sort.Slice(issues, func(i, j int) bool { return issues[i].Field < issues[j].Field })
		return nil, invalidRunInput(issues...)
	}
	return json.Marshal(values)
}

func invalidRunInput(fields ...errs.FieldError) *errs.AppError {
	err := errs.ValidationKey("common.validation_failed", "工作流输入校验失败", fields...)
	err.BadRequest = true
	return err
}

// JSON objects lose duplicate names when decoded to a map. Check field names on the wire.
func checkManualFieldNames(raw []byte) error {
	var wire struct {
		Nodes []struct {
			Type   string          `json:"type"`
			Config json.RawMessage `json:"config"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return err
	}
	for _, n := range wire.Nodes {
		if n.Type != "trigger.manual" {
			continue
		}
		var cfg struct {
			InputSchema struct{ Properties json.RawMessage } `json:"input_schema"`
		}
		if err := json.Unmarshal(n.Config, &cfg); err != nil {
			return err
		}
		props := cfg.InputSchema.Properties
		if len(props) == 0 {
			continue
		}
		d := json.NewDecoder(bytes.NewReader(props))
		t, err := d.Token()
		if err != nil || t != json.Delim('{') {
			return fmt.Errorf("输入字段必须为对象")
		}
		seen := map[string]bool{}
		for d.More() {
			token, err := d.Token()
			if err != nil {
				return err
			}
			key := token.(string)
			if seen[key] {
				return fmt.Errorf("重复的输入字段 %q", key)
			}
			seen[key] = true
			var skip json.RawMessage
			if err := d.Decode(&skip); err != nil {
				return err
			}
		}
	}
	return nil
}
