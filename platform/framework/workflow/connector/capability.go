// Package connector discovers and invokes tenant-configured workflow capabilities.
package connector

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"unicode"

	"github.com/santhosh-tekuri/jsonschema/v5"
)

const MaxCapabilities = 256

var validName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)

type Capability struct {
	Name        string          `json:"name" title:"能力名称"`
	Description string          `json:"description" title:"能力说明"`
	InputSchema json.RawMessage `json:"input_schema" title:"输入参数"`
	Risk        string          `json:"risk" title:"风险"`
	SideEffect  string          `json:"side_effect" title:"副作用"`
	Fingerprint string          `json:"fingerprint" title:"能力签名"`
	Operation   *Operation      `json:"operation,omitempty" title:"接口调用配置"`
}

func compile(raw []byte) (*jsonschema.Schema, error) {
	c := jsonschema.NewCompiler()
	c.LoadURL = func(string) (io.ReadCloser, error) { return nil, errors.New("不支持外部参数引用") }
	if err := c.AddResource("input.json", bytes.NewReader(raw)); err != nil {
		return nil, err
	}
	return c.Compile("input.json")
}

func labelSchema(value any) {
	switch node := value.(type) {
	case map[string]any:
		delete(node, "examples")
		delete(node, "example")
		delete(node, "default")
		for key, child := range node {
			switch key {
			case "properties", "patternProperties", "$defs", "definitions":
				fields, _ := child.(map[string]any)
				for name, field := range fields {
					if prop, ok := field.(map[string]any); ok && (key == "properties" || key == "patternProperties") {
						title, _ := prop["title"].(string)
						if strings.IndexFunc(title, func(r rune) bool { return unicode.Is(unicode.Han, r) }) < 0 {
							prop["title"] = "参数 " + name
						}
					}
					labelSchema(field)
				}
			case "items", "oneOf", "allOf", "anyOf", "additionalProperties", "prefixItems", "if", "else", "then", "not", "contains":
				labelSchema(child)
			}
		}
	case []any:
		for _, child := range node {
			labelSchema(child)
		}
	}
}
func newCapability(name, description, risk string, schema map[string]any, op *Operation) (Capability, error) {
	if !validName.MatchString(name) || schema["type"] != "object" {
		return Capability{}, errors.New("连接器能力名称或输入结构无效")
	}
	labelSchema(schema)
	raw, err := json.Marshal(schema)
	if err != nil {
		return Capability{}, err
	}
	if _, err := compile(raw); err != nil {
		return Capability{}, errors.New("连接器能力参数结构无效")
	}
	cap := Capability{Name: name, Description: description, InputSchema: raw, Risk: risk, SideEffect: "external", Operation: op}
	// Descriptions do not affect invocation. Execution bindings and argument schema do.
	contract, err := json.Marshal([]any{name, risk, schema, op})
	if err != nil {
		return Capability{}, err
	}
	digest := sha256.Sum256(contract)
	cap.Fingerprint = hex.EncodeToString(digest[:])
	return cap, nil
}
func (c Capability) Arguments(raw json.RawMessage) (map[string]any, error) {
	var args map[string]any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	schema, err := compile(c.InputSchema)
	if err != nil || d.Decode(&args) != nil || schema.Validate(args) != nil {
		return nil, errors.New("连接器调用参数不符合能力定义")
	}
	return args, nil
}
