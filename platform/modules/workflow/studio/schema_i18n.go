package studio

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
)

// localizeInputSchema resolves editor-facing i18n metadata into the request
// language. Model-facing projections keep the raw schema untouched.
func localizeInputSchema(ctx context.Context, raw json.RawMessage) json.RawMessage {
	var schema map[string]any
	if json.Unmarshal(raw, &schema) != nil {
		return raw
	}
	localizeSchemaNode(i18n.FromCtx(ctx), schema)
	out, err := json.Marshal(schema)
	if err != nil {
		return raw
	}
	return out
}

func localizeSchemaNode(lang string, node map[string]any) {
	if key, ok := node["x-ainp-title-key"].(string); ok {
		if v := i18n.T(lang, key); v != key {
			node["title"] = v
		}
		delete(node, "x-ainp-title-key")
	}
	if key, ok := node["x-ainp-description-key"].(string); ok {
		if v := i18n.T(lang, key); v != key {
			node["description"] = v
		}
		delete(node, "x-ainp-description-key")
	}
	if keys, ok := node["x-ainp-enum-keys"].([]any); ok {
		if enum, ok := node["enum"].([]any); ok && len(keys) == len(enum) {
			labels := make([]string, len(enum))
			for i, item := range enum {
				labels[i] = fmt.Sprint(item)
				if key, ok := keys[i].(string); ok {
					if v := i18n.T(lang, key); v != key {
						labels[i] = v
					}
				}
			}
			node["x-ainp-enum-labels"] = labels
		}
		delete(node, "x-ainp-enum-keys")
	}
	if props, ok := node["properties"].(map[string]any); ok {
		for _, v := range props {
			if child, ok := v.(map[string]any); ok {
				localizeSchemaNode(lang, child)
			}
		}
	}
	if items, ok := node["items"].(map[string]any); ok {
		localizeSchemaNode(lang, items)
	}
}
