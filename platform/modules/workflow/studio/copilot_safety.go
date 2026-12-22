package studio

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
)

var copilotURL = regexp.MustCompile(`(?i)(?:[a-z][a-z0-9+.-]*://|data:|attachment:|//)[^\s<>"']+`)

// This boundary also applies to direct HTTP callers, before Tool Runtime's budget.
// Schema shape is retained at greater depth than arbitrary tool-result previews.
func safeCopilot(value any) (any, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var tree any
	if err = json.Unmarshal(raw, &tree); err != nil {
		return nil, err
	}
	tree = cleanCopilot(tree, 0, false)
	raw, err = json.Marshal(tree)
	if err != nil {
		return nil, err
	}
	if len(raw) > 64<<10 {
		return nil, errs.ValidationKey("workflow.copilot.too_large", "查询结果过大，请缩小节点或字段范围")
	}
	return tree, nil
}
func cleanCopilot(value any, depth int, schema bool, properties ...bool) any {
	if depth > 24 {
		return nil
	}
	switch v := value.(type) {
	case map[string]any:
		out := map[string]any{}
		for key, child := range v {
			if schema && (key == "default" || key == "examples" || key == "example") {
				continue
			}
			_, fieldSchema := child.(map[string]any)
			if copilotSensitive(key) && !(schema && len(properties) > 0 && properties[0] && fieldSchema) {
				out[key] = "[REDACTED]"
				continue
			}
			out[key] = cleanCopilot(child, depth+1, schema || key == "input_schema" || key == "output_schema" || key == "schema" || key == "draft_input_schema" || key == "published_input_schema" || key == "action_input_schema", key == "properties")
		}
		return out
	case []any:
		out := make([]any, 0, len(v))
		for _, child := range v {
			out = append(out, cleanCopilot(child, depth+1, schema))
		}
		return out
	case string:
		v = copilotURL.ReplaceAllStringFunc(v, func(link string) string {
			// Only exact public documentation URLs survive in schemas, never signed variants.
			if schema && (link == aimodelruntime.BailianVoiceList || link == aimodelruntime.ArkVoiceList || link == aimodelruntime.BailianSpeechTagDoc || link == aimodelruntime.ArkSpeechTagDoc) {
				return link
			}
			return "[REDACTED]"
		})
		if utf8.RuneCountInString(v) > 2048 {
			return string([]rune(v)[:2048]) + "…"
		}
		return v
	}
	return value
}
func copilotSensitive(key string) bool {
	key = strings.ToLower(strings.NewReplacer("-", "", "_", "").Replace(key))
	if strings.HasSuffix(key, "token") || strings.HasSuffix(key, "tokens") && key != "maxoutputtokens" {
		return true
	}
	for _, part := range []string{"password", "secret", "credential", "authorization", "apikey", "accesskey", "privatekey", "cookie", "signature"} {
		if strings.Contains(key, part) {
			return true
		}
	}
	switch key {
	case "headers", "attachmentid", "attachmentids", "base64", "body", "token", "accesstoken", "refreshtoken":
		return true
	}
	return false
}
