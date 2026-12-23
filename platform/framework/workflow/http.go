package workflow

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"strings"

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
	if _, err := mediaURLFields(cfg); err != nil {
		return err
	}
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

// portableActionArguments allows a literal public URL in arguments.url for
// action-bound extension nodes; the bound Action re-validates the resolved URL.
func portableActionArguments(cfg map[string]any) error {
	rest := make(map[string]any, len(cfg))
	for k, v := range cfg {
		if k != "arguments" {
			rest[k] = v
		}
	}
	if err := portable(rest); err != nil {
		return err
	}
	args, ok := cfg["arguments"].(map[string]any)
	if !ok {
		return nil
	}
	masked := make(map[string]any, len(args))
	for k, v := range args {
		if k != "url" {
			masked[k] = v
			continue
		}
		raw, ok := v.(string)
		if !ok {
			return fmt.Errorf("网页地址须为文本")
		}
		if strings.TrimSpace(raw) == "" {
			continue
		}
		probe := expression.ReplaceAllString(raw, "value")
		if m := expression.FindString(raw); m != "" && m == raw {
			probe = "https://example.org"
		}
		if err := httpnode.ValidateURL(probe); err != nil {
			return err
		}
	}
	return portable(map[string]any{"arguments": masked})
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

// Only an explicit top-level JSON field in the saved HTTP body can request a
// download. Never interpret an object injected by a variable as a directive.
func mediaURLFields(config map[string]any) ([]string, error) {
	body, _ := config["body"].(map[string]any)
	var fields []string
	for k, value := range body {
		marker, _ := value.(map[string]any)
		raw, marked := marker["$media_url"]
		if !marked {
			continue
		}
		path, _ := raw.(string)
		m := expression.FindStringSubmatch(path)
		target, _ := config["url"].(string)
		if len(marker) != 1 || m == nil || m[0] != path || config["body_type"] != "json" ||
			!strings.HasPrefix(target, "https://") || expression.MatchString(target) {
			return nil, fmt.Errorf("媒体交付只允许固定 HTTPS 地址和 JSON 顶层字段中的单个素材变量")
		}
		fields = append(fields, k)
	}
	return fields, nil
}

// PrepareHTTPMedia exchanges references at the last possible boundary. The
// transient addresses are excluded from Config serialization and never enter
// the binding cache. Ordinary requests do not need a resolver.
func PrepareHTTPMedia(config map[string]any, c *httpnode.Config, resolve func(MediaRef) (string, error)) error {
	fields, err := mediaURLFields(config)
	if err != nil || len(fields) == 0 {
		return err
	}
	if resolve == nil {
		return fmt.Errorf("媒体链接仅可在工作流运行时交付，请使用节点调试")
	}
	body, _ := c.Body.(map[string]any)
	links := make(map[string]string, len(fields))
	for _, key := range fields {
		marker, _ := body[key].(map[string]any)
		var ref MediaRef
		switch value := marker["$media_url"].(type) {
		case string:
			ref.AttachmentID = value // legacy attachment_id
		case map[string]any:
			raw, err := json.Marshal(value)
			if err != nil || json.Unmarshal(raw, &ref) != nil || !sha256Value.MatchString(ref.Revision) {
				return fmt.Errorf("媒体交付需要带版本的素材引用")
			}
		}
		if !uuidValue.MatchString(ref.AttachmentID) {
			return fmt.Errorf("媒体交付需要有效的附件标识")
		}
		address, err := resolve(ref)
		if err != nil {
			return err
		}
		if !strings.HasPrefix(address, "https://") {
			return fmt.Errorf("媒体交付需要配置 HTTPS 后端公网地址")
		}
		links[key] = address
	}
	c.MediaURLs = links
	return nil
}
