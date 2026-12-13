package workflow

import (
	"encoding/json"
	"fmt"
	"strings"
)

func validEventPath(path string) bool {
	if len(path) > 512 {
		return false
	}
	if path == "$input" {
		return true
	}
	rest, ok := strings.CutPrefix(path, "$input/")
	if !ok {
		return false
	}
	for _, segment := range strings.Split(rest, "/") {
		if segment == "" {
			return false
		}
	}
	return true
}

// 事件条件的键是事件路径、值是比较值，单独校验。
// 映射使用图的引用路径规则，再校验事件来源和字段名长度。
func portableActionEvent(cfg map[string]any) error {
	rest := make(map[string]any, len(cfg))
	for key, value := range cfg {
		if key != "filters" {
			rest[key] = value
		}
	}
	if err := portable(rest); err != nil {
		return err
	}
	if raw, ok := cfg["filters"]; ok {
		filters, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("事件条件必须是对象")
		}
		if len(filters) > 32 {
			return fmt.Errorf("事件条件最多 32 条")
		}
		for path, value := range filters {
			if !validEventPath(path) {
				return fmt.Errorf("事件条件的路径无效")
			}
			encoded, err := json.Marshal(value)
			if err != nil || len(encoded) > 1024 {
				return fmt.Errorf("事件条件的比较值无效或超出长度上限")
			}
		}
	}
	if raw, ok := cfg["mapping"]; ok {
		mapping, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("事件输入映射必须是对象")
		}
		if len(mapping) > 64 {
			return fmt.Errorf("事件输入映射最多 64 条")
		}
		for name, path := range mapping {
			if name == "" || len(name) > 128 {
				return fmt.Errorf("事件输入映射的字段名无效")
			}
			if text, ok := path.(string); !ok || !validEventPath(text) {
				return fmt.Errorf("事件输入映射的路径无效")
			}
		}
	}
	return nil
}
