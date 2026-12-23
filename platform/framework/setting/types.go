package setting

import (
	"fmt"
	"regexp"

	"github.com/yzxingtu2026/ainp/platform/framework/auth"
)

type FieldType string

const (
	FieldText         FieldType = "text"
	FieldTextarea     FieldType = "textarea"
	FieldRichtext     FieldType = "richtext"
	FieldNumber       FieldType = "number"
	FieldBoolean      FieldType = "boolean"
	FieldSelect       FieldType = "select"
	FieldMultiSelect  FieldType = "multi_select"
	FieldRemoteSelect FieldType = "remote_select"
	FieldColor        FieldType = "color"
	FieldSecret       FieldType = "secret"
)

func (t FieldType) Valid() bool {
	switch t {
	case FieldText, FieldTextarea, FieldRichtext, FieldNumber, FieldBoolean, FieldSelect, FieldMultiSelect, FieldRemoteSelect, FieldColor, FieldSecret:
		return true
	default:
		return false
	}
}

type Scope string

const (
	ScopeTenant   Scope = "tenant"
	ScopeUser     Scope = "user"
	ScopePlatform Scope = "platform" // reserved; not enabled in Phase 1
)

func (s Scope) Valid() bool {
	return s == ScopeTenant || s == ScopeUser || s == ScopePlatform
}

var (
	keyPattern  = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)*$`)
	fieldKeyPat = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	iconPattern = regexp.MustCompile(`^[a-z0-9-]+:[a-z0-9][a-z0-9-]*$`)
	colorPat    = regexp.MustCompile(`^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)
)

// ValidIconifyIcon reports whether icon is collection:name (Iconify).
func ValidIconifyIcon(icon string) bool {
	return iconPattern.MatchString(icon)
}

type FieldOption struct {
	Value    string `json:"value"`
	Label    string `json:"label,omitempty"`
	LabelKey string `json:"label_key,omitempty"`
}

// RemoteOptionSource declares a governed same-origin option endpoint for remote_select.
type RemoteOptionSource struct {
	Endpoint     string         `json:"endpoint"`
	Params       map[string]any `json:"params,omitempty"`
	ResponsePath string         `json:"response_path,omitempty"`
	LabelField   string         `json:"label_field"`
	ValueField   string         `json:"value_field"`
}

// VisibleWhen declares declarative sibling-field visibility (no expression language).
// Use Field with Eq or In, or AnyOf with a non-empty list of such sibling conditions.
type VisibleWhen struct {
	Field string                `json:"field,omitempty"`
	Eq    any                   `json:"eq,omitempty"`
	In    []any                 `json:"in,omitempty"`
	AnyOf []VisibilityCondition `json:"any_of,omitempty"`
}

// VisibilityCondition is a non-recursive leaf so Action schemas remain finite.
type VisibilityCondition struct {
	Field string `json:"field"`
	Eq    any    `json:"eq,omitempty"`
	In    []any  `json:"in,omitempty"`
}

type Field struct {
	Key                string              `json:"key"`
	Type               FieldType           `json:"type"`
	Label              string              `json:"label,omitempty"`
	LabelKey           string              `json:"label_key,omitempty"`
	Description        string              `json:"description,omitempty"`
	DescriptionKey     string              `json:"description_key,omitempty"`
	Required           bool                `json:"required"`
	Default            any                 `json:"default,omitempty"`
	MinLength          *int                `json:"min_length,omitempty"`
	MaxLength          *int                `json:"max_length,omitempty"`
	Min                *float64            `json:"min,omitempty"`
	Max                *float64            `json:"max,omitempty"`
	Step               *float64            `json:"step,omitempty"`
	Options            []FieldOption       `json:"options,omitempty"`
	RemoteSource       *RemoteOptionSource `json:"remote_source,omitempty"`
	AllowCustomValues  bool                `json:"allow_custom_values,omitempty"`
	CustomValuePattern string              `json:"custom_value_pattern,omitempty"`
	VisibleWhen        *VisibleWhen        `json:"visible_when,omitempty"`
}

type Category struct {
	Key            string     `json:"key"`
	Title          string     `json:"title,omitempty"`
	TitleKey       string     `json:"title_key,omitempty"`
	Description    string     `json:"description,omitempty"`
	DescriptionKey string     `json:"description_key,omitempty"`
	Icon           string     `json:"icon,omitempty"`
	LocalIcon      string     `json:"local_icon,omitempty"`
	Order          int        `json:"order"`
	Surface        auth.Realm `json:"surface"`
	Groups         []Group    `json:"groups,omitempty"`
}

// Group archives definitions of one category into a shared tab.
type Group struct {
	Key      string `json:"key"`
	Title    string `json:"title,omitempty"`
	TitleKey string `json:"title_key,omitempty"`
	Order    int    `json:"order"`
}

type Definition struct {
	Key            string     `json:"key"`
	CategoryKey    string     `json:"category_key"`
	GroupKey       string     `json:"group_key,omitempty"`
	Title          string     `json:"title,omitempty"`
	TitleKey       string     `json:"title_key,omitempty"`
	Description    string     `json:"description,omitempty"`
	DescriptionKey string     `json:"description_key,omitempty"`
	Scope          Scope      `json:"scope"`
	Surface        auth.Realm `json:"surface"`
	Permission     string     `json:"permission,omitempty"`
	Order          int        `json:"order"`
	SchemaVersion  int        `json:"schema_version"`
	Fields         []Field    `json:"fields"`
}

func ValidateCategory(c Category) error {
	if !keyPattern.MatchString(c.Key) {
		return fmt.Errorf("invalid setting category key: %s", c.Key)
	}
	if c.Title == "" && c.TitleKey == "" {
		return fmt.Errorf("setting category title or title_key required: %s", c.Key)
	}
	if c.Order < 0 {
		return fmt.Errorf("setting category order must be non-negative: %s", c.Key)
	}
	surface := auth.NormalizeRealm(c.Surface)
	if !surface.Valid() {
		return fmt.Errorf("invalid setting category surface: %s", c.Surface)
	}
	if c.Icon == "" && c.LocalIcon == "" {
		return fmt.Errorf("setting category icon or local_icon required: %s", c.Key)
	}
	if c.Icon != "" && !ValidIconifyIcon(c.Icon) {
		return fmt.Errorf("invalid setting category icon %q: %s", c.Icon, c.Key)
	}
	seen := map[string]bool{}
	for _, g := range c.Groups {
		if !keyPattern.MatchString(g.Key) {
			return fmt.Errorf("invalid setting group key: %s", g.Key)
		}
		if seen[g.Key] {
			return fmt.Errorf("duplicate setting group key %q: %s", g.Key, c.Key)
		}
		seen[g.Key] = true
		if g.Title == "" && g.TitleKey == "" {
			return fmt.Errorf("setting group title or title_key required: %s", g.Key)
		}
		if g.Order < 0 {
			return fmt.Errorf("setting group order must be non-negative: %s", g.Key)
		}
	}
	return nil
}

func ValidateDefinition(def Definition, categories map[string]Category) error {
	if !keyPattern.MatchString(def.Key) || !stringsContainsDot(def.Key) {
		return fmt.Errorf("invalid setting definition key: %s", def.Key)
	}
	if def.CategoryKey == "" {
		return fmt.Errorf("setting definition category_key required: %s", def.Key)
	}
	cat, ok := categories[def.CategoryKey]
	if !ok {
		return fmt.Errorf("setting definition references unknown category %q: %s", def.CategoryKey, def.Key)
	}
	if def.GroupKey != "" {
		found := false
		for _, g := range cat.Groups {
			if g.Key == def.GroupKey {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("setting definition references unknown group %q: %s", def.GroupKey, def.Key)
		}
	}
	if def.Title == "" && def.TitleKey == "" {
		return fmt.Errorf("setting definition title or title_key required: %s", def.Key)
	}
	if def.SchemaVersion < 1 {
		return fmt.Errorf("setting definition schema_version must be >= 1: %s", def.Key)
	}
	if def.Order < 0 {
		return fmt.Errorf("setting definition order must be non-negative: %s", def.Key)
	}
	scope := def.Scope
	if scope == "" {
		scope = ScopeTenant
	}
	if !scope.Valid() {
		return fmt.Errorf("invalid setting definition scope: %s", def.Scope)
	}
	// Platform scope remains reserved; tenant and self-only user scopes are enabled.
	if scope == ScopePlatform {
		return fmt.Errorf("setting definition scope %q is not enabled in phase 1: %s", scope, def.Key)
	}
	surface := auth.NormalizeRealm(def.Surface)
	if !surface.Valid() {
		return fmt.Errorf("invalid setting definition surface: %s", def.Surface)
	}
	if surface != auth.RealmTenant {
		return fmt.Errorf("setting definition surface %q is not enabled in phase 1: %s", surface, def.Key)
	}
	if len(def.Fields) == 0 {
		return fmt.Errorf("setting definition fields required: %s", def.Key)
	}
	seen := make(map[string]struct{}, len(def.Fields))
	hasSecret := false
	for i := range def.Fields {
		if err := validateField(def.Key, &def.Fields[i]); err != nil {
			return err
		}
		if _, ok := seen[def.Fields[i].Key]; ok {
			return fmt.Errorf("duplicate field key %q in %s", def.Fields[i].Key, def.Key)
		}
		seen[def.Fields[i].Key] = struct{}{}
		hasSecret = hasSecret || def.Fields[i].Type == FieldSecret
	}
	if hasSecret && scope != ScopeTenant {
		return fmt.Errorf("secret fields require tenant scope: %s", def.Key)
	}
	return validateVisibleWhenGraph(def, seen)
}

func stringsContainsDot(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == '.' {
			return true
		}
	}
	return false
}

func validateField(defKey string, field *Field) error {
	if !fieldKeyPat.MatchString(field.Key) {
		return fmt.Errorf("invalid field key %q in %s", field.Key, defKey)
	}
	if !field.Type.Valid() {
		return fmt.Errorf("invalid field type %q in %s.%s", field.Type, defKey, field.Key)
	}
	if field.Label == "" && field.LabelKey == "" {
		return fmt.Errorf("field label or label_key required: %s.%s", defKey, field.Key)
	}
	if field.AllowCustomValues && field.Type != FieldMultiSelect {
		return fmt.Errorf("allow_custom_values requires multi_select: %s.%s", defKey, field.Key)
	}
	if field.Type == FieldSecret {
		if field.MinLength != nil && *field.MinLength < 0 || field.MaxLength != nil && *field.MaxLength < 1 {
			return fmt.Errorf("secret field length constraints are invalid: %s.%s", defKey, field.Key)
		}
		if value, ok := field.Default.(string); ok && value != "" {
			return fmt.Errorf("secret field default must be empty: %s.%s", defKey, field.Key)
		}
		if field.Default != nil {
			if value, ok := field.Default.(string); !ok || value != "" {
				return fmt.Errorf("secret field default must be empty: %s.%s", defKey, field.Key)
			}
		}
		if field.Min != nil || field.Max != nil || field.Step != nil || len(field.Options) > 0 || field.RemoteSource != nil || field.AllowCustomValues || field.CustomValuePattern != "" {
			return fmt.Errorf("secret field has unsupported constraints: %s.%s", defKey, field.Key)
		}
	}
	if field.Type == FieldRemoteSelect {
		if field.RemoteSource == nil {
			return fmt.Errorf("remote_source required: %s.%s", defKey, field.Key)
		}
		source := field.RemoteSource
		if !regexp.MustCompile(`^/api/v1/[a-z0-9_./-]+$`).MatchString(source.Endpoint) {
			return fmt.Errorf("invalid remote_source endpoint in %s.%s", defKey, field.Key)
		}
		if !fieldKeyPat.MatchString(source.LabelField) || !fieldKeyPat.MatchString(source.ValueField) {
			return fmt.Errorf("invalid remote_source field mapping in %s.%s", defKey, field.Key)
		}
		if source.ResponsePath != "" && !keyPattern.MatchString(source.ResponsePath) {
			return fmt.Errorf("invalid remote_source response_path in %s.%s", defKey, field.Key)
		}
	} else if field.RemoteSource != nil {
		return fmt.Errorf("remote_source requires remote_select: %s.%s", defKey, field.Key)
	}
	if field.CustomValuePattern != "" {
		if !field.AllowCustomValues {
			return fmt.Errorf("custom_value_pattern requires allow_custom_values: %s.%s", defKey, field.Key)
		}
		if _, err := regexp.Compile(field.CustomValuePattern); err != nil {
			return fmt.Errorf("invalid custom_value_pattern in %s.%s: %w", defKey, field.Key, err)
		}
	}
	switch field.Type {
	case FieldSelect, FieldMultiSelect:
		if len(field.Options) == 0 {
			return fmt.Errorf("field options required: %s.%s", defKey, field.Key)
		}
		optSeen := make(map[string]struct{}, len(field.Options))
		for _, opt := range field.Options {
			if opt.Value == "" {
				return fmt.Errorf("empty option value in %s.%s", defKey, field.Key)
			}
			if _, ok := optSeen[opt.Value]; ok {
				return fmt.Errorf("duplicate option %q in %s.%s", opt.Value, defKey, field.Key)
			}
			optSeen[opt.Value] = struct{}{}
		}
	case FieldNumber:
		if field.Min != nil && field.Max != nil && *field.Min > *field.Max {
			return fmt.Errorf("field min > max in %s.%s", defKey, field.Key)
		}
	case FieldText, FieldTextarea, FieldRichtext, FieldRemoteSelect, FieldSecret:
		if field.MinLength != nil && field.MaxLength != nil && *field.MinLength > *field.MaxLength {
			return fmt.Errorf("field min_length > max_length in %s.%s", defKey, field.Key)
		}
	}
	if field.Default != nil {
		defaultField := *field
		// Conditional required fields may have an empty default while their
		// controlling field keeps them hidden. Submitted visible values remain required.
		if field.VisibleWhen != nil {
			defaultField.Required = false
		}
		if err := validateFieldValue(defKey, defaultField, field.Default, true); err != nil {
			return fmt.Errorf("invalid default for %s.%s: %w", defKey, field.Key, err)
		}
	} else if field.Required && field.VisibleWhen == nil && field.Type != FieldSecret {
		return fmt.Errorf("required field must declare default: %s.%s", defKey, field.Key)
	}
	return nil
}
