package workflow

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
)

const setVariableSchema = `{"type":"object","additionalProperties":false,"required":["target","operation"],"properties":{"target":{"title":"目标变量","type":"string"},"operation":{"title":"操作","enum":["set","concat","add","subtract","merge","append","extend","clear"]},"value":{"title":"值"},"source":{"title":"值来源","type":"string"}}}`

var variableName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

type IterationVariable struct {
	Type     string `json:"type"`
	Initial  any    `json:"initial,omitempty"`
	Source   string `json:"source,omitempty"`
	Nullable bool   `json:"nullable,omitempty"`
}

func (v IterationVariable) Schema() map[string]any {
	schema := map[string]any{"type": v.Type}
	if v.Nullable {
		schema["type"] = []any{v.Type, "null"}
	}
	return schema
}

func (v IterationVariable) Validate(name string) error {
	if !variableName.MatchString(name) || strings.HasPrefix(name, "__") || name == "item" || name == "index" {
		return fmt.Errorf("循环变量名 %q 无效", name)
	}
	if v.Source != "" && v.Initial != nil {
		return fmt.Errorf("循环变量 %s 的初值与来源不能同时设置", name)
	}
	if v.Type != "string" && v.Type != "number" && v.Type != "boolean" && v.Type != "object" && v.Type != "array" {
		return fmt.Errorf("循环变量 %s 类型无效", name)
	}
	if v.Source == "" && v.Initial == nil && !v.Nullable {
		return fmt.Errorf("循环变量 %s 缺少非空初值", name)
	}
	if v.Initial != nil && !variableType(v.Type, v.Initial) {
		return fmt.Errorf("循环变量 %s 初值类型错误", name)
	}
	return nil
}

func variableType(kind string, value any) bool {
	if value == nil {
		return true
	}
	switch kind {
	case "string":
		_, ok := value.(string)
		return ok
	case "number":
		switch value.(type) {
		case json.Number, float64, int, int64:
			return true
		}
		return false
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "object":
		_, ok := value.(map[string]any)
		return ok
	case "array":
		_, ok := value.([]any)
		return ok
	}
	return false
}

func VariableValueType(kind string, value any) bool { return variableType(kind, value) }

type IterationVariables struct {
	mu     sync.RWMutex
	values map[string]any
}

func NewIterationVariables(values map[string]any) *IterationVariables {
	return &IterationVariables{values: cloneValues(values)}
}
func (v *IterationVariables) Snapshot() map[string]any {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return cloneValues(v.values)
}
func (v *IterationVariables) Put(name string, value any) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.values[name] = cloneValue(value)
}

func cloneValue(value any) any {
	raw, _ := json.Marshal(value)
	var copy any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	_ = decoder.Decode(&copy)
	return copy
}
func cloneValues(values map[string]any) map[string]any {
	copy := make(map[string]any, len(values))
	for key, value := range values {
		copy[key] = cloneValue(value)
	}
	return copy
}

type SetVariableConfig struct {
	Target    string `json:"target"`
	Operation string `json:"operation"`
	Value     any    `json:"value,omitempty"`
	Source    string `json:"source,omitempty"`
}

func ReadSetVariable(n Node) (SetVariableConfig, error) {
	var cfg SetVariableConfig
	raw, err := json.Marshal(n.Config)
	if err == nil {
		err = json.Unmarshal(raw, &cfg)
	}
	return cfg, err
}

func (cfg SetVariableConfig) Validate(n Node, variables map[string]IterationVariable, scope *ItemScope) error {
	decl, ok := variables[cfg.Target]
	if !ok {
		return fmt.Errorf("节点 %s 引用了未声明的循环变量 %s", n.ID, cfg.Target)
	}
	allowed := map[string][]string{
		"string": {"set", "concat"}, "number": {"set", "add", "subtract"},
		"boolean": {"set"}, "object": {"set", "merge"}, "array": {"set", "append", "extend", "clear"},
	}
	found := false
	for _, op := range allowed[decl.Type] {
		if op == cfg.Operation {
			found = true
		}
	}
	if !found {
		return fmt.Errorf("节点 %s 的变量 %s 不支持操作 %s", n.ID, cfg.Target, cfg.Operation)
	}
	if cfg.Source != "" && cfg.Value != nil {
		return fmt.Errorf("节点 %s 的值与来源不能同时设置", n.ID)
	}
	if cfg.Operation != "clear" && cfg.Operation != "append" && cfg.Source == "" && cfg.Value == nil && !decl.Nullable {
		return fmt.Errorf("节点 %s 缺少非空赋值", n.ID)
	}
	if cfg.Source != "" && !ValidPath(cfg.Source, scope) {
		return fmt.Errorf("节点 %s 的变量来源无效", n.ID)
	}
	if cfg.Source == "" && cfg.Operation == "set" && cfg.Value != nil && !variableType(decl.Type, cfg.Value) {
		return fmt.Errorf("节点 %s 的赋值类型错误", n.ID)
	}
	if cfg.Source == "" && cfg.Value != nil {
		switch cfg.Operation {
		case "concat":
			if !variableType("string", cfg.Value) {
				return fmt.Errorf("节点 %s 的拼接值类型错误", n.ID)
			}
		case "add", "subtract":
			if !variableType("number", cfg.Value) {
				return fmt.Errorf("节点 %s 的数值类型错误", n.ID)
			}
		case "merge":
			if !variableType("object", cfg.Value) {
				return fmt.Errorf("节点 %s 的合并值类型错误", n.ID)
			}
		case "extend":
			if !variableType("array", cfg.Value) {
				return fmt.Errorf("节点 %s 的数组类型错误", n.ID)
			}
		}
	}
	return nil
}

func ApplySetVariable(n Node, scope *ItemScope, parents Outputs) (json.RawMessage, error) {
	cfg, err := ReadSetVariable(n)
	if err != nil {
		return nil, err
	}
	if scope == nil || scope.Variables == nil {
		return nil, fmt.Errorf("节点 %s 不在循环体内", n.ID)
	}
	decl, ok := scope.VariableDecls[cfg.Target]
	if !ok {
		return nil, fmt.Errorf("节点 %s 引用了未声明的变量 %s", n.ID, cfg.Target)
	}
	before := scope.Variables.Snapshot()[cfg.Target]
	value := cfg.Value
	if cfg.Source != "" {
		value, err = Resolve(cfg.Source, nil, parents, scope)
		if err != nil {
			return nil, err
		}
	}
	if cfg.Operation != "clear" && cfg.Operation != "append" && value == nil && !decl.Nullable {
		return nil, fmt.Errorf("节点 %s 的变量 %s 不允许空值", n.ID, cfg.Target)
	}
	var result any
	switch cfg.Operation {
	case "set":
		result = value
	case "concat":
		a, aok := before.(string)
		b, bok := value.(string)
		if !aok || !bok {
			return nil, fmt.Errorf("节点 %s 字符串拼接类型错误", n.ID)
		}
		result = a + b
	case "add", "subtract":
		a, aok := asNumber(before)
		b, bok := asNumber(value)
		if !aok || !bok {
			return nil, fmt.Errorf("节点 %s 数值运算类型错误", n.ID)
		}
		if cfg.Operation == "add" {
			result = a + b
		} else {
			result = a - b
		}
	case "merge":
		a, aok := before.(map[string]any)
		b, bok := value.(map[string]any)
		if !aok || !bok {
			return nil, fmt.Errorf("节点 %s 对象合并类型错误", n.ID)
		}
		merged := cloneValue(a).(map[string]any)
		for k, v := range b {
			merged[k] = v
		}
		result = merged
	case "append", "extend", "clear":
		a, ok := before.([]any)
		if !ok {
			return nil, fmt.Errorf("节点 %s 数组操作类型错误", n.ID)
		}
		result = append([]any{}, a...)
		if cfg.Operation == "append" {
			result = append(result.([]any), value)
		}
		if cfg.Operation == "extend" {
			b, ok := value.([]any)
			if !ok {
				return nil, fmt.Errorf("节点 %s 数组合并类型错误", n.ID)
			}
			result = append(result.([]any), b...)
		}
		if cfg.Operation == "clear" {
			result = []any{}
		}
	default:
		return nil, fmt.Errorf("节点 %s 的操作无效", n.ID)
	}
	if result == nil && !decl.Nullable || !variableType(decl.Type, result) {
		return nil, fmt.Errorf("节点 %s 的变量 %s 结果类型错误", n.ID, cfg.Target)
	}
	scope.Variables.Put(cfg.Target, result)
	return json.Marshal(map[string]any{"value": result, "before_summary": VariableSummary(before), "after_summary": VariableSummary(result)})
}

// Summaries avoid putting variable contents in inspector annotations.
func VariableSummary(value any) string {
	switch typed := value.(type) {
	case nil:
		return "null"
	case string:
		return fmt.Sprintf("string(%d)", len([]rune(typed)))
	case []any:
		return fmt.Sprintf("array(%d)", len(typed))
	case map[string]any:
		return fmt.Sprintf("object(%d)", len(typed))
	case bool:
		return "boolean"
	default:
		return "number"
	}
}

func RestoreSetVariable(n Node, scope *ItemScope, saved json.RawMessage) error {
	if scope == nil || scope.Variables == nil {
		return fmt.Errorf("节点 %s 缺少循环变量作用域", n.ID)
	}
	cfg, err := ReadSetVariable(n)
	if err != nil {
		return err
	}
	var result struct {
		Value any `json:"value"`
	}
	decoder := json.NewDecoder(bytes.NewReader(saved))
	decoder.UseNumber()
	if err := decoder.Decode(&result); err != nil {
		return err
	}
	declaration, ok := scope.VariableDecls[cfg.Target]
	if !ok || result.Value == nil && !declaration.Nullable || !variableType(declaration.Type, result.Value) {
		return fmt.Errorf("节点 %s 保存的变量值无效", n.ID)
	}
	scope.Variables.Put(cfg.Target, result.Value)
	return nil
}

func asNumber(value any) (float64, bool) {
	switch n := value.(type) {
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case float64:
		return n, true
	case int:
		return float64(n), true
	}
	return 0, false
}
