package workflow

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow/httpnode"
)

var expression = regexp.MustCompile(`\$\{([^{}]+)\}`)

func httpType() NodeType {
	var schema map[string]any
	_ = json.Unmarshal(action.SchemaFor[httpnode.Config](), &schema)
	props := schema["properties"].(map[string]any)
	props["body"] = map[string]any{"title": "请求体"}
	for _, key := range []string{"headers", "query"} {
		props[key].(map[string]any)["additionalProperties"] = map[string]string{"type": "string"}
	}
	var output map[string]any
	_ = json.Unmarshal(action.SchemaFor[httpnode.Result](), &output)
	output["properties"].(map[string]any)["body"] = map[string]string{"title": "响应正文"}
	config, _ := json.Marshal(schema)
	result, _ := json.Marshal(output)
	return NodeType{ID: "http", Title: "HTTP 请求", Category: "action", ExecutorRef: "http", TitleKey: "workflow.node.http.title", DescriptionKey: "workflow.node.http.description", ConfigSchema: config, OutputSchema: result}
}

func portableHTTP(cfg map[string]any) error {
	for k, v := range cfg {
		if k == "url" {
			raw, ok := v.(string)
			if !ok {
				return fmt.Errorf("目标地址须为文本")
			}
			probe := expression.ReplaceAllString(raw, "value")
			if m := expression.FindString(raw); m != "" && m == raw {
				probe = "https://example.org"
			}
			if err := httpnode.ValidateURL(probe); err != nil {
				return err
			}
			continue
		}
		if k == "headers" || k == "query" {
			fields, _ := v.(map[string]any)
			for key, value := range fields {
				val, _ := value.(string)
				if err := httpnode.ValidateField(key, val, k == "headers"); err != nil {
					return err
				}
			}
		}
		if err := portable(map[string]any{k: v}); err != nil {
			return err
		}
	}
	return nil
}

// HTTPConfig resolves expressions only in request data. The credential name,
// method and execution policy remain fixed in the published graph.
func HTTPConfig(config map[string]any, input json.RawMessage, parents Outputs, scope ...*ItemScope) (httpnode.Config, error) {
	return (*NodeBindings)(nil).HTTPConfig(config, input, parents, scope...)
}

func (b *NodeBindings) HTTPConfig(config map[string]any, input json.RawMessage, parents Outputs, scope ...*ItemScope) (httpnode.Config, error) {
	resolved := make(map[string]any, len(config))
	for k, v := range config {
		switch k {
		case "url", "body", "query", "headers":
			var err error
			v, err = b.resolveHTTPValue(v, input, parents, scope...)
			if err != nil {
				return httpnode.Config{}, err
			}
		}
		resolved[k] = v
	}
	raw, err := json.Marshal(resolved)
	if err != nil {
		return httpnode.Config{}, fmt.Errorf("HTTP 配置无法编码")
	}
	var c httpnode.Config
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return c, fmt.Errorf("HTTP 配置字段类型无效")
	}
	return c, nil
}

func (b *NodeBindings) resolveHTTPValue(value any, input json.RawMessage, parents Outputs, scope ...*ItemScope) (any, error) {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, item := range v {
			x, err := b.resolveHTTPValue(item, input, parents, scope...)
			if err != nil {
				return nil, err
			}
			out[k] = x
		}
		return out, nil
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			x, err := b.resolveHTTPValue(item, input, parents, scope...)
			if err != nil {
				return nil, err
			}
			out[i] = x
		}
		return out, nil
	case string:
		matches := expression.FindAllStringSubmatchIndex(v, -1)
		var text strings.Builder
		last := 0
		for _, m := range matches {
			x, err := b.resolvePath(v[m[2]:m[3]], input, parents, false, scope...)
			if err != nil {
				return nil, err
			}
			if m[0] == 0 && m[1] == len(v) {
				return x, nil
			}
			switch x.(type) {
			case string, bool, json.Number:
			default:
				return nil, fmt.Errorf("HTTP 文本插值须为标量")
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

func ValidateHTTPPaths(n Node, parents map[string]bool, scope *ItemScope, scopedBindings bool, lang string) error {
	var visit func(any) error
	visit = func(value any) error {
		switch v := value.(type) {
		case string:
			for _, m := range expression.FindAllStringSubmatch(v, -1) {
				path := m[1]
				source, mapped := PathSource(path)
				if !scopedBindings && !(path == "$index" || path == "$item" || strings.HasPrefix(path, "$item/")) {
					continue
				}
				if !ValidPath(path, scope) || mapped && !parents[source] {
					return IterationError(lang, "path", n.ID, path)
				}
			}
		case map[string]any:
			for _, item := range v {
				if err := visit(item); err != nil {
					return err
				}
			}
		case []any:
			for _, item := range v {
				if err := visit(item); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for _, key := range []string{"url", "body", "headers", "query"} {
		if err := visit(n.Config[key]); err != nil {
			return err
		}
	}
	return nil
}
