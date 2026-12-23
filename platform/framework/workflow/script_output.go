package workflow

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v5"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
)

func scriptOutputError(lang, key, fallback string) error {
	message := i18n.T(lang, key)
	if message == key {
		message = fallback
	}
	return errors.New(message)
}

func scriptOutputSchema(n Node, lang string) (*jsonschema.Schema, error) {
	declaration, declared := n.Config["output_schema"]
	if !declared {
		return nil, nil
	}
	raw, err := json.Marshal(declaration)
	if err == nil {
		// Use the same object-only compiler and offline reference policy as the catalog.
		if schema, err := compile(raw, false); err == nil {
			return schema, nil
		}
	}
	return nil, invalidScriptSchema(lang)
}

func invalidScriptSchema(lang string) error {
	return &BindingError{Field: "output_schema", Cause: scriptOutputError(lang, "workflow.node.script.invalid_schema", "脚本 output_schema 必须是有效的对象 JSON Schema，不能引用外部资源")}
}

// ParseScriptOutput validates the redacted receipt, including output produced
// without a helper. Never include stdout or validator details in diagnostics.
func ParseScriptOutput(n Node, stdout, lang string) (json.RawMessage, error) {
	schema, err := scriptOutputSchema(n, lang)
	if err != nil {
		return nil, err
	}
	raw := json.RawMessage(stdout)
	if !json.Valid(raw) {
		if schema == nil {
			return json.Marshal(stdout)
		}
		return nil, scriptOutputError(lang, "workflow.node.script.invalid_json", "脚本标准输出必须是单个 JSON 对象，请检查额外日志和 8 KiB 回执上限")
	}
	if schema != nil {
		var value any
		decoder := json.NewDecoder(strings.NewReader(stdout))
		decoder.UseNumber()
		if decoder.Decode(&value) != nil || schema.Validate(value) != nil {
			return nil, scriptOutputError(lang, "workflow.node.script.output_mismatch", "脚本输出不符合 output_schema，请检查必填字段、类型和取值范围")
		}
	}
	return raw, nil
}
