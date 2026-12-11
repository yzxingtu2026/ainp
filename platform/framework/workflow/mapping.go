package workflow

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

func ValidPath(path string) bool {
	if path == "$input" || strings.HasPrefix(path, "$input/") {
		return true
	}
	rest, ok := strings.CutPrefix(path, "$nodes/")
	return ok && rest != "" && rest[0] != '/'
}

// Resolve selects a JSON value from run input or one selected predecessor.
func Resolve(path string, input json.RawMessage, parents Outputs) (any, error) {
	if !ValidPath(path) {
		return nil, fmt.Errorf("字段映射路径无效")
	}
	parts := strings.Split(path, "/")
	raw := input
	idx := 1
	if parts[0] == "$nodes" {
		v, ok := parents[unescape(parts[1])]
		if !ok {
			return nil, fmt.Errorf("找不到映射所需的上游节点")
		}
		raw = json.RawMessage(v)
		idx = 2
	}
	var value any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err := d.Decode(&value); err != nil {
		return nil, fmt.Errorf("字段映射来源不是有效 JSON")
	}
	for _, key := range parts[idx:] {
		key = unescape(key)
		switch v := value.(type) {
		case map[string]any:
			var ok bool
			value, ok = v[key]
			if !ok {
				return nil, fmt.Errorf("字段映射未找到目标字段")
			}
		case []any:
			i, err := strconv.Atoi(key)
			if err != nil || i < 0 || i >= len(v) {
				return nil, fmt.Errorf("字段映射数组下标无效")
			}
			value = v[i]
		default:
			return nil, fmt.Errorf("字段映射无法继续读取")
		}
	}
	return value, nil
}

func unescape(key string) string {
	return strings.ReplaceAll(strings.ReplaceAll(key, "~1", "/"), "~0", "~")
}

// Arguments overlays resolved top-level fields onto literal arguments.
func Arguments(n Node, input json.RawMessage, parents Outputs) (json.RawMessage, error) {
	args := map[string]any{}
	literals, _ := n.Config["arguments"].(map[string]any)
	for k, v := range literals {
		args[k] = v
	}
	mappings, _ := n.Config["mapping"].(map[string]any)
	for k, v := range mappings {
		path, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("字段映射必须为路径")
		}
		value, err := Resolve(path, input, parents)
		if err != nil {
			return nil, err
		}
		args[k] = value
	}
	return json.Marshal(args)
}
