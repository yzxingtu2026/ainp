package workflow

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"slices"
	"sort"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/errs"
)

type manualConfig struct {
	InputSchema *ManualInputSchema `json:"input_schema,omitempty" title:"运行输入结构"`
}

type ManualInputSchema struct {
	Type       string                      `json:"type" validate:"required,oneof=object" title:"结构类型"`
	Properties map[string]ManualInputField `json:"properties" validate:"required,max=32" title:"输入字段"`
	Required   []string                    `json:"required,omitempty" title:"必填字段"`
}

// ManualInputField declares one input field. Media fields carry a fixed
// MediaRef shape; structured fields may declare items/properties so a manual
// trigger can project a storyboard array without asking users to write IDs.
type ManualInputField struct {
	Media       string                      `json:"x-ainp-media,omitempty" title:"素材类型"`
	Type        string                      `json:"type" title:"字段类型"`
	Title       string                      `json:"title" title:"中文标题"`
	Description string                      `json:"description,omitempty" title:"字段说明"`
	Default     json.RawMessage             `json:"default,omitempty" title:"默认值"`
	Items       *ManualInputField           `json:"items,omitempty" title:"数组元素"`
	Properties  map[string]ManualInputField `json:"properties,omitempty" title:"子字段"`
	Required    []string                    `json:"required,omitempty" title:"必填子字段"`
	MinItems    *int                        `json:"minItems,omitempty" title:"最少数量"`
	MaxItems    *int                        `json:"maxItems,omitempty" title:"最多数量"`
	MaxBytes    *int64                      `json:"x-ainp-max-bytes,omitempty" title:"单附件字节上限"`
}

const (
	manualMaxDepth = 4
	manualMaxItems = 64
)

var manualMediaKinds = []string{"image", "video", "audio", "file"}

// Read only the manual trigger. Event triggers define their own mapping.
func (g Graph) ManualInputSchema() (*ManualInputSchema, error) {
	for _, n := range g.Nodes {
		if n.Type == "trigger.manual" {
			return manualSchema(n)
		}
	}
	return nil, nil
}

func manualSchema(n Node) (*ManualInputSchema, error) {
	value, exists := n.Config["input_schema"]
	if !exists {
		return nil, nil
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var schema ManualInputSchema
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&schema); err != nil || schema.Type != "object" || schema.Properties == nil || len(schema.Properties) > 32 {
		return nil, fmt.Errorf("输入结构须为最多包含 32 个顶层字段的对象")
	}
	if err := checkTitles(value); err != nil {
		return nil, err
	}
	if err := checkRequired(schema.Required, schema.Properties); err != nil {
		return nil, err
	}
	for key, field := range schema.Properties {
		if !validManualKey(key) {
			return nil, fmt.Errorf("输入字段名 %q 无效", key)
		}
		if err := validateManualField(key, field, 0); err != nil {
			return nil, err
		}
	}
	return &schema, nil
}

func validManualKey(key string) bool {
	return logicalID.MatchString(key) && portable(map[string]any{key: ""}) == nil && key != "constructor" && key != "prototype"
}

func checkRequired(required []string, properties map[string]ManualInputField) error {
	seen := map[string]bool{}
	for _, k := range required {
		if _, ok := properties[k]; !ok || seen[k] {
			return fmt.Errorf("必填字段 %q 未定义或重复", k)
		}
		seen[k] = true
	}
	return nil
}

func validateManualField(key string, field ManualInputField, depth int) error {
	if depth > manualMaxDepth {
		return fmt.Errorf("输入字段 %q 嵌套层级超过上限", key)
	}
	if !slices.Contains([]string{"string", "number", "integer", "boolean", "object", "array"}, field.Type) || strings.TrimSpace(field.Title) == "" {
		return fmt.Errorf("输入字段 %q 的类型或标题无效", key)
	}
	if field.Media != "" {
		if !slices.Contains(manualMediaKinds, field.Media) || field.Type != "array" && field.Type != "object" || field.Default != nil ||
			field.Items != nil || field.Properties != nil || field.Required != nil {
			return fmt.Errorf("输入字段 %q 的素材类型无效或包含固定默认值/子字段", key)
		}
		if field.Type != "array" && (field.MinItems != nil || field.MaxItems != nil) {
			return fmt.Errorf("输入字段 %q 的数量限制仅适用于列表", key)
		}
	} else {
		if field.MaxBytes != nil {
			return fmt.Errorf("输入字段 %q 的字节上限仅适用于素材字段", key)
		}
		if field.Items != nil && field.Type != "array" || field.Properties != nil && field.Type != "object" || field.Required != nil && field.Type != "object" {
			return fmt.Errorf("输入字段 %q 的子字段与类型不符", key)
		}
		if field.Type != "array" && (field.MinItems != nil || field.MaxItems != nil) {
			return fmt.Errorf("输入字段 %q 的数量限制仅适用于列表", key)
		}
		if field.Default != nil && (field.Items != nil || field.Properties != nil) {
			return fmt.Errorf("输入字段 %q 的结构化字段不支持固定默认值", key)
		}
	}
	if err := checkItemCount(field.MinItems, field.MaxItems); err != nil {
		return fmt.Errorf("输入字段 %q：%w", key, err)
	}
	if field.MaxBytes != nil && *field.MaxBytes <= 0 {
		return fmt.Errorf("输入字段 %q 的字节上限须为正数", key)
	}
	if field.Items != nil {
		if err := validateManualField(key+"[]", *field.Items, depth+1); err != nil {
			return err
		}
	}
	if field.Properties != nil {
		if len(field.Properties) > 32 {
			return fmt.Errorf("输入字段 %q 的子字段过多", key)
		}
		if err := checkRequired(field.Required, field.Properties); err != nil {
			return fmt.Errorf("输入字段 %q：%w", key, err)
		}
		for name, child := range field.Properties {
			if !validManualKey(name) {
				return fmt.Errorf("输入字段 %q 的子字段名 %q 无效", key, name)
			}
			if err := validateManualField(key+"."+name, child, depth+1); err != nil {
				return err
			}
		}
	}
	if field.Default != nil && !field.accepts(field.Default) {
		return fmt.Errorf("输入字段 %q 的默认值类型不符", key)
	}
	return nil
}

func checkItemCount(min, max *int) error {
	if min != nil && (*min < 0 || *min > manualMaxItems) {
		return fmt.Errorf("最少数量无效")
	}
	if max != nil && (*max < 1 || *max > manualMaxItems) {
		return fmt.Errorf("最多数量无效")
	}
	if min != nil && max != nil && *min > *max {
		return fmt.Errorf("最少数量不能大于最多数量")
	}
	return nil
}

func (f ManualInputField) accepts(raw json.RawMessage) bool {
	if f.Media != "" {
		return f.acceptsMedia(raw)
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return false
	}
	switch raw[0] {
	case '"':
		return f.Type == "string"
	case '{':
		return f.Type == "object" && f.acceptsObject(raw)
	case '[':
		return f.Type == "array" && f.acceptsArray(raw)
	case 't', 'f':
		return f.Type == "boolean"
	case 'n':
		return false
	default:
		if f.Type != "integer" {
			return f.Type == "number"
		}
		n, ok := new(big.Rat).SetString(string(raw))
		return ok && n.IsInt()
	}
}

func (f ManualInputField) acceptsMedia(raw json.RawMessage) bool {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return false
	}
	items, list := value.([]any)
	if list != (f.Type == "array") {
		return false
	}
	if !list {
		items = []any{value}
	}
	if !countInRange(len(items), f.MinItems, f.MaxItems) {
		return false
	}
	for _, item := range items {
		row, ok := item.(map[string]any)
		if !ok || !mediaRefShape(row, f.Media) {
			return false
		}
	}
	return true
}

func (f ManualInputField) acceptsArray(raw json.RawMessage) bool {
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return false
	}
	if !countInRange(len(items), f.MinItems, f.MaxItems) {
		return false
	}
	if f.Items == nil {
		return true
	}
	for _, item := range items {
		if !f.Items.accepts(item) {
			return false
		}
	}
	return true
}

func (f ManualInputField) acceptsObject(raw json.RawMessage) bool {
	var values map[string]json.RawMessage
	if json.Unmarshal(raw, &values) != nil {
		return false
	}
	for _, k := range f.Required {
		if _, ok := values[k]; !ok {
			return false
		}
	}
	if f.Properties == nil {
		return true
	}
	for k, child := range f.Properties {
		if value, ok := values[k]; ok && !child.accepts(value) {
			return false
		}
	}
	return true
}

func countInRange(count int, min, max *int) bool {
	return (min == nil || count >= *min) && (max == nil || count <= *max)
}

// HasMedia reports whether any declared field (including nested sub-fields)
// carries a media marker, so callers know to authorize attachment references.
func (s ManualInputSchema) HasMedia() bool {
	for _, field := range s.Properties {
		if field.hasMedia() {
			return true
		}
	}
	return false
}

func (f ManualInputField) hasMedia() bool {
	if f.Media != "" {
		return true
	}
	if f.Items != nil && f.Items.hasMedia() {
		return true
	}
	for _, child := range f.Properties {
		if child.hasMedia() {
			return true
		}
	}
	return false
}

// mediaRefShape checks the durable identity only. Authoritative content,
// revision and size are verified against the attachment service before a run.
func mediaRefShape(row map[string]any, kind string) bool {
	id, _ := row["attachment_id"].(string)
	rev, _ := row["revision"].(string)
	if !uuidValue.MatchString(id) || !sha256Value.MatchString(rev) || row["media_type"] != kind {
		return false
	}
	for key := range row {
		switch key {
		case "attachment_id", "revision", "media_type", "mime":
		default:
			return false
		}
	}
	mime, exists := row["mime"]
	if !exists {
		return true
	}
	text, ok := mime.(string)
	if !ok || text == "" {
		return false
	}
	switch kind {
	case "image":
		return imageMIME.MatchString(text)
	case "video":
		return strings.HasPrefix(text, "video/")
	case "audio":
		return strings.HasPrefix(text, "audio/")
	default:
		return true
	}
}

// PrepareInput validates the immutable version before its run and outbox event are inserted.
func (g Graph) PrepareInput(input json.RawMessage) (json.RawMessage, error) {
	return g.prepareInput(input, nil)
}

// PrepareInputWithMedia additionally verifies every media reference against the
// authoritative lookup (content kind, pinned revision, MIME and byte size). The
// caller supplies a lookup already scoped to the triggering principal.
func (g Graph) PrepareInputWithMedia(ctx context.Context, input json.RawMessage, lookup MediaInfoLookup) (json.RawMessage, error) {
	return g.prepareInput(input, func(field ManualInputField, path string, value json.RawMessage) error {
		return checkMediaValue(ctx, field, path, value, lookup)
	})
}

type mediaCheck func(field ManualInputField, path string, value json.RawMessage) error

func (g Graph) prepareInput(input json.RawMessage, check mediaCheck) (json.RawMessage, error) {
	if g.UsesMedia() {
		if err := CheckMediaSnapshot(input); err != nil {
			return nil, invalidRunInput(errs.FieldError{Field: "input", Message: err.Error()})
		}
	}
	schema, err := g.ManualInputSchema()
	if err != nil || schema == nil {
		return input, err
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(input, &values); err != nil || values == nil {
		return nil, invalidRunInput(errs.FieldError{Field: "input", Message: "输入字段类型不符", MessageKey: "validation.workflow_input_type"})
	}
	var issues []errs.FieldError
	for k, field := range schema.Properties {
		value, exists := values[k]
		switch {
		case exists && !field.accepts(value):
			issues = append(issues, errs.FieldError{Field: "input." + k, Message: "输入字段类型不符", MessageKey: "validation.workflow_input_type"})
		case !exists && slices.Contains(schema.Required, k):
			issues = append(issues, errs.FieldError{Field: "input." + k, Message: "此字段为必填项", MessageKey: "validation.required"})
		case !exists && field.Default != nil:
			values[k] = field.Default
		}
	}
	if len(issues) > 0 {
		sort.Slice(issues, func(i, j int) bool { return issues[i].Field < issues[j].Field })
		return nil, invalidRunInput(issues...)
	}
	if check != nil {
		for k, field := range schema.Properties {
			value, exists := values[k]
			if !exists {
				continue
			}
			if err := check(field, "input."+k, value); err != nil {
				return nil, err
			}
		}
	}
	return json.Marshal(values)
}

func checkMediaValue(ctx context.Context, field ManualInputField, path string, value json.RawMessage, lookup MediaInfoLookup) error {
	if field.Media != "" {
		var parsed any
		if err := json.Unmarshal(value, &parsed); err != nil {
			return invalidRunInput(errs.FieldError{Field: path, Message: "输入字段类型不符", MessageKey: "validation.workflow_input_type"})
		}
		items, list := parsed.([]any)
		if !list {
			items = []any{parsed}
		}
		for i, item := range items {
			row, _ := item.(map[string]any)
			ref, _ := json.Marshal(row)
			var media MediaRef
			if err := json.Unmarshal(ref, &media); err != nil {
				return invalidRunInput(errs.FieldError{Field: path, Message: "素材引用无效", MessageKey: "validation.workflow_input_type"})
			}
			fieldPath := path
			if list {
				fieldPath = fmt.Sprintf("%s[%d]", path, i)
			}
			if err := verifyMediaInfo(ctx, media, field.MaxBytes, lookup); err != nil {
				return invalidRunInput(errs.FieldError{Field: fieldPath, Message: err.Error()})
			}
		}
		return nil
	}
	if field.Type == "array" && field.Items != nil {
		var items []json.RawMessage
		if err := json.Unmarshal(value, &items); err != nil {
			return nil
		}
		for i, item := range items {
			if err := checkMediaValue(ctx, *field.Items, fmt.Sprintf("%s[%d]", path, i), item, lookup); err != nil {
				return err
			}
		}
		return nil
	}
	if field.Type == "object" && field.Properties != nil {
		var values map[string]json.RawMessage
		if err := json.Unmarshal(value, &values); err != nil {
			return nil
		}
		for k, child := range field.Properties {
			if item, ok := values[k]; ok {
				if err := checkMediaValue(ctx, child, path+"."+k, item, lookup); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func verifyMediaInfo(ctx context.Context, ref MediaRef, maxBytes *int64, lookup MediaInfoLookup) error {
	if lookup == nil {
		return fmt.Errorf("附件服务不可用")
	}
	actual, err := lookup(ctx, ref.AttachmentID)
	if err != nil || actual.AttachmentID != ref.AttachmentID || !sha256Value.MatchString(actual.Revision) {
		return fmt.Errorf("附件已删除、未就绪或无权访问")
	}
	if actual.MediaType != ref.MediaType {
		return fmt.Errorf("素材类型与附件实际内容不符")
	}
	if actual.Revision != ref.Revision {
		return fmt.Errorf("附件版本已失效，请重新选择")
	}
	if ref.MIME != "" && actual.MIME != ref.MIME {
		return fmt.Errorf("素材格式与附件实际内容不符")
	}
	if maxBytes != nil && actual.Size > *maxBytes {
		return fmt.Errorf("附件超过字段大小上限")
	}
	return nil
}

func invalidRunInput(fields ...errs.FieldError) *errs.AppError {
	err := errs.ValidationKey("common.validation_failed", "工作流输入校验失败", fields...)
	err.BadRequest = true
	return err
}

// JSON objects lose duplicate names when decoded to a map. Check field names on the wire.
func checkManualFieldNames(raw []byte) error {
	var wire struct {
		Nodes []struct {
			Type   string          `json:"type"`
			Config json.RawMessage `json:"config"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return err
	}
	for _, n := range wire.Nodes {
		if n.Type != "trigger.manual" {
			continue
		}
		var cfg struct {
			InputSchema struct{ Properties json.RawMessage } `json:"input_schema"`
		}
		if err := json.Unmarshal(n.Config, &cfg); err != nil {
			return err
		}
		props := cfg.InputSchema.Properties
		if len(props) == 0 {
			continue
		}
		d := json.NewDecoder(bytes.NewReader(props))
		t, err := d.Token()
		if err != nil || t != json.Delim('{') {
			return fmt.Errorf("输入字段必须为对象")
		}
		seen := map[string]bool{}
		for d.More() {
			token, err := d.Token()
			if err != nil {
				return err
			}
			key := token.(string)
			if seen[key] {
				return fmt.Errorf("重复的输入字段 %q", key)
			}
			seen[key] = true
			var skip json.RawMessage
			if err := d.Decode(&skip); err != nil {
				return err
			}
		}
	}
	return nil
}
