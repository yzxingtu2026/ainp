package workflow

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow/httpnode"
)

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
	fields, err := b.resolveTemplateFields(Node{Type: "http", Config: config}, input, parents, scope...)
	if err != nil {
		return httpnode.Config{}, err
	}
	resolved := maps.Clone(config)
	maps.Copy(resolved, fields)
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

// ValidateHTTPPaths is retained for callers validating HTTP nodes in isolation.
func ValidateHTTPPaths(n Node, parents map[string]bool, scope *ItemScope, scopedBindings bool, lang string) error {
	n.Type = "http"
	return ValidateTemplatePaths(n, parents, scope, scopedBindings, lang)
}
