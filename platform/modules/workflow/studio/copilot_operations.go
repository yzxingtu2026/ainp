package studio

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/validation"
)

// Field is a JSON Pointer relative to the selected source. Reserved roots are
// distinct from node IDs so a stored node named "input" remains addressable.
type DraftSource struct {
	Node  string `json:"node,omitempty" validate:"omitempty,max=128" title:"本作用域的节点 ID 或别名"`
	Root  string `json:"root,omitempty" validate:"omitempty,oneof=input item index vars" title:"运行输入、迭代项、索引或变量"`
	Field string `json:"field,omitempty" validate:"omitempty,max=512" title:"来源字段，例如 text 或 /items/0"`
}
type DraftPatch struct {
	Set   map[string]json.RawMessage `json:"set,omitempty" validate:"omitempty,max=32" title:"按 JSON Pointer 设置配置字段"`
	Unset []string                   `json:"unset,omitempty" validate:"omitempty,max=32" title:"按 JSON Pointer 删除配置字段"`
}
type DraftOperation struct {
	wireFields  []string
	Op          string                     `json:"op" validate:"required" title:"编辑操作"`
	Scope       []string                   `json:"scope,omitempty" validate:"omitempty,max=4,dive,required,max=128" title:"循环容器节点路径"`
	Node        string                     `json:"node,omitempty" validate:"omitempty,max=128" title:"作用域内节点 ID 或本批别名"`
	Alias       string                     `json:"alias,omitempty" validate:"omitempty,max=128" title:"新节点稳定别名（也是新节点 ID）"`
	Type        string                     `json:"type,omitempty" validate:"omitempty,max=128" title:"目录中的节点类型"`
	Name        *string                    `json:"name,omitempty" validate:"omitempty,max=200" title:"名称"`
	Description *string                    `json:"description,omitempty" validate:"omitempty,max=4000" title:"说明"`
	Config      map[string]json.RawMessage `json:"config,omitempty" validate:"omitempty,max=64" title:"目录声明的初始配置"`
	Patch       *DraftPatch                `json:"patch,omitempty" validate:"omitempty" title:"局部配置变更"`
	From        string                     `json:"from,omitempty" validate:"omitempty,max=128" title:"连线来源"`
	To          string                     `json:"to,omitempty" validate:"omitempty,max=128" title:"连线目标"`
	Handle      string                     `json:"handle,omitempty" validate:"omitempty,oneof=true false default" title:"来源端口"`
	Path        []string                   `json:"path,omitempty" validate:"omitempty,min=2,max=64,dive,required,max=128" title:"按顺序连接节点"`
	Field       string                     `json:"field,omitempty" validate:"omitempty,max=256" title:"目标参数或映射字段"`
	Source      *DraftSource               `json:"source,omitempty" validate:"omitempty" title:"结构化来源"`
	Mode        string                     `json:"mode,omitempty" validate:"omitempty,oneof=mapping template media new all" title:"绑定表示或布局范围"`
	Role        string                     `json:"role,omitempty" validate:"omitempty,oneof=first_frame last_frame reference_image" title:"视频素材角色"`
	Value       json.RawMessage            `json:"value,omitempty" validate:"omitempty" title:"手动输入结构或参数 JSON 值"`
}
type opFields struct{ required, optional string }

// Both the model's discriminated schema and the server's field checks are
// derived from this table. Config values themselves use the registry schemas.
var operationFields = map[string]opFields{
	"add_node":       {"alias type", "name description config"},
	"duplicate_node": {"node alias", "name"},
	"update_node":    {"node", "name description patch"},
	"remove_node":    {"node", ""},
	"connect":        {"", "from to handle path"},
	"disconnect":     {"from to", "handle"},
	"insert_between": {"from to alias type", "handle name description config"},
	"set_input":      {"node value", "field"},
	"set_output":     {"node field source", ""},
	"set_binding":    {"node field source", "mode role"},
	"remove_binding": {"node field", "mode"},
	"set_branch":     {"node", "source patch"},
	"set_iteration":  {"node", "source patch"},
	"set_trigger":    {"node", "type patch"},
	"set_metadata":   {"", "name description"},
	"auto_layout":    {"", "mode"},
}

func (op *DraftOperation) UnmarshalJSON(raw []byte) error {
	type wire DraftOperation
	var value wire
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&value); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	*op = DraftOperation(value)
	op.wireFields = sortedKeys(fields)
	return nil
}

func (op DraftOperation) check() error {
	spec, ok := operationFields[op.Op]
	if !ok {
		return fmt.Errorf("unknown operation")
	}
	raw, err := json.Marshal(op)
	if err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	allowed := strings.Fields("op scope " + spec.required + " " + spec.optional)
	for _, k := range append(sortedKeys(fields), op.wireFields...) {
		if !slices.Contains(allowed, k) {
			return fmt.Errorf("unexpected field %s", k)
		}
	}
	for _, k := range strings.Fields(spec.required) {
		if _, ok := fields[k]; !ok {
			return fmt.Errorf("missing field %s", k)
		}
	}
	return validation.Struct(&op)
}
func applyInputSchema() json.RawMessage {
	var schema map[string]any
	_ = json.Unmarshal(action.InputSchemaFor[ApplyRequest](), &schema)
	operations := schema["properties"].(map[string]any)["operations"].(map[string]any)
	base := operations["items"].(map[string]any)["properties"].(map[string]any)
	var variants []any
	for _, verb := range sortedKeys(operationFields) {
		spec := operationFields[verb]
		properties := map[string]any{"op": map[string]any{"type": "string", "const": verb, "title": "操作"},
			"scope": base["scope"]}
		for _, field := range strings.Fields(spec.required + " " + spec.optional) {
			properties[field] = base[field]
		}
		variants = append(variants, map[string]any{"type": "object", "properties": properties, "required": strings.Fields("op " + spec.required), "additionalProperties": false})
	}
	operations["items"] = map[string]any{"oneOf": variants}
	raw, _ := json.Marshal(schema)
	return raw
}
func decodeValue(raw json.RawMessage) (any, error) {
	var value any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	err := d.Decode(&value)
	return value, err
}
func (s DraftSource) bindingPath() (string, error) {
	if (s.Node == "") == (s.Root == "") {
		return "", fmt.Errorf("source needs one node or root")
	}
	path := "$" + s.Root
	if s.Node != "" {
		path = "$nodes/" + pointerPart(s.Node)
	} else if !slices.Contains([]string{"input", "item", "index", "vars"}, s.Root) {
		return "", fmt.Errorf("unknown source root")
	}
	if s.Field != "" {
		if strings.HasPrefix(s.Field, "/") {
			path += s.Field
		} else {
			path += "/" + pointerPart(s.Field)
		}
	}
	return path, nil
}
