package workflow

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/big"
	"slices"
	"strings"
	"unicode"
)

const (
	AgentText       = "text"
	AgentStructured = "structured"
)

// The editor emits a closed subset of JSON Schema. Never forward arbitrary
// keywords (references, defaults, constants, etc.) to a deployment.
func (c AgentConfig) validateOutput() error {
	switch c.OutputMode {
	case "", AgentText:
		if c.OutputSchema != nil {
			return errors.New("output_schema：仅结构化模式可声明输出结构")
		}
		return nil
	case AgentStructured:
		if c.OutputSchema["type"] != "object" {
			return errors.New("output_schema：请从非空 JSON 对象推导输出结构")
		}
		return checkAgentField(c.OutputSchema, "structured")
	default:
		return errors.New("output_mode：请选择普通文本或结构化输出")
	}
}

func checkAgentField(field map[string]any, path string) error {
	invalid := func(reason string) error {
		return fmt.Errorf("output_schema %s：%s", path, reason)
	}
	if title, exists := field["title"]; exists {
		s, ok := title.(string)
		if !ok || strings.TrimSpace(s) == "" {
			return invalid("title 必须是非空字符串")
		}
	}
	kind, _ := field["type"].(string)
	for _, k := range slices.Sorted(maps.Keys(field)) {
		switch k {
		case "type", "title":
		case "items":
			if kind != "array" {
				return invalid("items 仅允许用于 array 类型")
			}
		case "properties", "required", "additionalProperties":
			if kind != "object" {
				return invalid("properties、required、additionalProperties 仅允许用于 object 类型")
			}
		default:
			return invalid(fmt.Sprintf("不支持关键字 %s；字段仅允许 type、title、items、properties、required、additionalProperties，请移除 description、maximum、minimum 等其他关键字", k))
		}
	}
	switch kind {
	case "string", "integer", "number", "boolean":
		return nil
	case "array":
		item, _ := field["items"].(map[string]any)
		return checkAgentField(item, path+"[]")
	case "object":
		props, _ := field["properties"].(map[string]any)
		required, _ := field["required"].([]any)
		if len(props) == 0 || len(required) != len(props) || field["additionalProperties"] != false {
			return invalid("object 必须有非空 properties，required 必须恰好列出所有字段，additionalProperties 必须为 false")
		}
		seen := map[string]bool{}
		for _, raw := range required {
			k, _ := raw.(string)
			child, ok := props[k].(map[string]any)
			if !ok || seen[k] || strings.TrimSpace(k) == "" || strings.ContainsAny(k, "{}") || strings.IndexFunc(k, unicode.IsControl) >= 0 || k == "__proto__" || k == "constructor" || k == "prototype" {
				return invalid("required 中的字段必须存在、不重复，字段名不得为空或包含控制字符、花括号及保留名称")
			}
			seen[k] = true
			if err := checkAgentField(child, path+"."+k); err != nil {
				return err
			}
		}
		return nil
	}
	return invalid("type 仅允许 string、integer、number、boolean、array、object，禁止 null 或联合类型")
}

// ParseOutput validates the original text before the successful AgentRun and
// NodeRun checkpoint commit. Token traversal also catches duplicate JSON keys.
func (c AgentConfig) ParseOutput(text string) (json.RawMessage, error) {
	if c.OutputMode == "" && json.Valid([]byte(text)) {
		return json.RawMessage(text), nil
	}
	if c.OutputMode == AgentText || c.OutputMode == "" {
		return nil, nil
	}
	if err := c.validateOutput(); err != nil {
		return nil, err
	}
	d := json.NewDecoder(strings.NewReader(text))
	d.UseNumber()
	if err := readAgentValue(d, c.OutputSchema, "structured"); err != nil {
		return nil, err
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, agentSyntax(d, "structured")
	}
	return json.RawMessage(text), nil
}

func agentSyntax(d *json.Decoder, path string) error {
	return fmt.Errorf("%s（字节 %d）：需要合法 JSON，请检查引号和分隔符，只返回一个对象，不要使用代码围栏", path, d.InputOffset()+1)
}

func readAgentValue(d *json.Decoder, field map[string]any, path string) error {
	token, err := d.Token()
	if err != nil {
		return agentSyntax(d, path)
	}
	kind := field["type"]
	switch v := token.(type) {
	case string:
		if kind == "string" {
			return nil
		}
	case bool:
		if kind == "boolean" {
			return nil
		}
	case json.Number:
		if kind == "number" {
			return nil
		}
		if kind == "integer" {
			if n, ok := new(big.Rat).SetString(v.String()); ok && n.IsInt() {
				return nil
			}
		}
	case json.Delim:
		switch {
		case v == '{' && kind == "object":
			props := field["properties"].(map[string]any)
			seen := map[string]bool{}
			for d.More() {
				raw, err := d.Token()
				if err != nil {
					return agentSyntax(d, path)
				}
				k := raw.(string)
				child, ok := props[k].(map[string]any)
				if !ok {
					return fmt.Errorf("%s：请删除未声明的额外字段（字节 %d）", path, d.InputOffset())
				}
				if seen[k] {
					return fmt.Errorf("%s.%s：字段重复，请只返回一次", path, k)
				}
				seen[k] = true
				if err := readAgentValue(d, child, path+"."+k); err != nil {
					return err
				}
			}
			if _, err := d.Token(); err != nil {
				return agentSyntax(d, path)
			}
			for _, key := range field["required"].([]any) {
				k := key.(string)
				if !seen[k] {
					return fmt.Errorf("%s.%s：缺少必填字段，请补充 %s 值", path, k, props[k].(map[string]any)["type"])
				}
			}
			return nil
		case v == '[' && kind == "array":
			for i := 0; d.More(); i++ {
				if err := readAgentValue(d, field["items"].(map[string]any), fmt.Sprintf("%s[%d]", path, i)); err != nil {
					return err
				}
			}
			if _, err := d.Token(); err != nil {
				return agentSyntax(d, path)
			}
			return nil
		}
	}
	return fmt.Errorf("%s：预期 %s，请按声明类型返回非 null 值", path, kind)
}
