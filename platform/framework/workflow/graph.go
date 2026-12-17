package workflow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const SchemaVersion = 1

// SandboxGrant authorizes the named nodes of an immutable published graph.
type SandboxGrant struct {
	Nodes   []string `json:"nodes" title:"脚本节点"`
	Actions []string `json:"actions" title:"脚本可调用动作"`
}
type Graph struct {
	Sandbox       *SandboxGrant `json:"sandbox,omitempty" title:"沙箱授权"`
	SchemaVersion int           `json:"schema_version" title:"图格式版本"`
	Nodes         []Node        `json:"nodes" title:"节点"`
	Edges         []Edge        `json:"edges" title:"连线"`
}
type Node struct {
	ID          string         `json:"id" title:"画布节点标识"`
	Type        string         `json:"type" title:"节点类型"`
	Name        string         `json:"name,omitempty" title:"节点名称"`
	Description string         `json:"description,omitempty" title:"节点描述"`
	Config      map[string]any `json:"config" title:"节点配置"`
	Position    *Position      `json:"position" title:"画布坐标"`
}
type Position struct {
	X *float64 `json:"x" title:"横坐标"`
	Y *float64 `json:"y" title:"纵坐标"`
}
type Edge struct {
	Source       string `json:"source" title:"来源节点"`
	Target       string `json:"target" title:"目标节点"`
	SourceHandle string `json:"source_handle,omitempty" title:"来源端口"`
}

// UnmarshalJSON preserves integer-valued action arguments at every entry point.
func (g *Graph) UnmarshalJSON(raw []byte) error {
	type wire Graph
	var decoded wire
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	if err := decoder.Decode(&decoded); err != nil {
		return err
	}
	for _, node := range decoded.Nodes {
		if node.Type == "trigger.manual" && node.Config["input_schema"] != nil {
			if err := checkManualFieldNames(raw); err != nil {
				return err
			}
			break
		}
	}
	*g = Graph(decoded)
	return nil
}

func LoadGraph(raw []byte, r *Registry) (Graph, error) {
	var g Graph
	if err := json.Unmarshal(raw, &g); err != nil {
		return Graph{}, fmt.Errorf("工作流图 JSON 格式无效")
	}
	return g, g.Validate(r)
}

func (g Graph) Validate(r *Registry) error {
	return g.validate(r, nil, "")
}

func (g Graph) ValidateLanguage(r *Registry, lang string) error { return g.validate(r, nil, lang) }

type GraphEdgeError struct{ NodeID, Field string }

func (e *GraphEdgeError) Error() string { return "连线引用了不存在的节点" }

// GraphNodeError identifies a failing node, including its path through iteration bodies.
type GraphNodeError struct {
	Scope  []string
	NodeID string
	Cause  error
}

func (e *GraphNodeError) Error() string { return e.Cause.Error() }
func (e *GraphNodeError) Unwrap() error { return e.Cause }

func (g Graph) validate(r *Registry, scope *ItemScope, lang string) error {
	if g.SchemaVersion != SchemaVersion {
		return fmt.Errorf("缺少或不支持的图格式版本")
	}
	if g.Nodes == nil || g.Edges == nil {
		return fmt.Errorf("节点与连线必须为数组")
	}
	if scope == nil && g.UsesMedia() {
		raw, err := json.Marshal(g)
		if err != nil {
			return err
		}
		if err := CheckMediaSnapshot(raw); err != nil {
			return err
		}
	}
	ids := map[string]bool{}
	for _, n := range g.Nodes {
		if strings.TrimSpace(n.ID) == "" || ids[n.ID] {
			return fmt.Errorf("画布节点标识为空或重复")
		}
		ids[n.ID] = true
		if err := g.validateNode(n, r, scope, lang); err != nil {
			var nested *GraphNodeError
			if errors.As(err, &nested) {
				return err
			}
			return &GraphNodeError{NodeID: n.ID, Cause: err}
		}
	}
	if g.Sandbox != nil {
		if len(g.Sandbox.Nodes) == 0 || len(g.Sandbox.Actions) > 128 {
			return fmt.Errorf("沙箱授权需要绑定节点，动作数最多 128")
		}
		for _, node := range g.Sandbox.Nodes {
			if !ids[node] {
				return fmt.Errorf("沙箱授权引用了不存在的节点")
			}
		}
	}
	for i, e := range g.Edges {
		if !ids[e.Source] || !ids[e.Target] {
			field, node := "target", e.Source
			if !ids[e.Source] {
				field, node = "source", e.Target
			}
			return &GraphEdgeError{NodeID: node, Field: fmt.Sprintf("edges[%d].%s", i, field)}
		}
	}
	return nil
}

func (g Graph) validateNode(n Node, r *Registry, scope *ItemScope, lang string) error {
	if utf8.RuneCountInString(n.Name) > 80 || utf8.RuneCountInString(n.Description) > 500 {
		return fmt.Errorf("节点名称最多 80 个字符，描述最多 500 个字符")
	}
	if n.Type == "script" && (g.Sandbox == nil || !slices.Contains(g.Sandbox.Nodes, n.ID)) {
		return fmt.Errorf("脚本节点缺少显式沙箱授权")
	}
	if n.Position == nil || n.Position.X == nil || n.Position.Y == nil {
		return fmt.Errorf("节点缺少画布坐标")
	}
	if err := validateIterationPlacement(n, scope, lang); err != nil {
		return err
	}
	if err := r.validateConfig(n, scope, lang); err != nil {
		if n.Type == "iteration" || scope != nil {
			return IterationError(lang, "config", n.ID, err)
		}
		return err
	}
	if n.Type == "iteration" {
		cfg, err := ReadIteration(n)
		if err != nil {
			return IterationError(lang, "config", n.ID, err)
		}
		body := cfg.Body(g.Sandbox, n.ID)
		variableSchema := map[string]map[string]any{}
		for name, declaration := range cfg.Variables {
			variableSchema[name] = declaration.Schema()
		}
		if err = body.validate(r, &ItemScope{VariableSchema: variableSchema, VariableDecls: cfg.Variables}, lang); err != nil {
			wrapped := IterationError(lang, "config", n.ID, err)
			var nested *GraphNodeError
			if errors.As(err, &nested) {
				return &GraphNodeError{Scope: append([]string{n.ID}, nested.Scope...), NodeID: nested.NodeID, Cause: wrapped}
			}
			return &GraphNodeError{Scope: []string{n.ID}, Cause: fmt.Errorf("%v: %w", wrapped, err)}
		}
	}
	return nil
}

// RunOutput projects the successful run result using its immutable graph version.
func (g Graph) RunOutput(outputs map[string]json.RawMessage) (json.RawMessage, error) {
	for _, n := range g.Nodes {
		if n.Type == "end" {
			if value, ran := outputs[n.ID]; ran {
				return value, nil
			}
			// A conditional route can finish at another leaf without executing end.
			return json.RawMessage("{}"), nil
		}
	}
	return json.Marshal(outputs)
}

var uuidValue = regexp.MustCompile(`(?i)^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
var urlValue = regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://`)
var camelBoundary = regexp.MustCompile(`([a-z0-9])([A-Z])`)

func referencePath(value any) bool {
	text, ok := value.(string)
	if !ok {
		return false
	}
	return text == "$item" || text == "$index" || strings.HasPrefix(text, "$item/") || strings.HasPrefix(text, "$vars/") || text == "$input" || strings.HasPrefix(text, "$input/") || strings.HasPrefix(text, "$nodes/")
}

func portableEntry(parent map[string]any, key string, item any) error {
	k := normalizeKey(key)
	if k == "agent_code" && !hasAgentVersion(parent) {
		return fmt.Errorf("智能体引用缺少版本")
	}
	if k == "action_id" || k == "agent_code" || k == "credential_name" {
		ref, _ := item.(string)
		if !logicalID.MatchString(ref) || uuidValue.MatchString(ref) {
			return fmt.Errorf("节点配置需要逻辑标识")
		}
	} else if forbiddenKey(k) {
		return fmt.Errorf("节点配置不能包含物理主键或明文凭据")
	}
	return portable(item)
}

func portable(value any) error {
	switch v := value.(type) {
	case map[string]any:
		for key, item := range v {
			if normalizeKey(key) == "mapping" {
				if mapping, ok := item.(map[string]any); ok {
					for name, path := range mapping {
						if referencePath(path) {
							continue
						}
						if err := portable(map[string]any{name: path}); err != nil {
							return err
						}
					}
					continue
				}
			}
			if err := portableEntry(v, key, item); err != nil {
				return err
			}
		}
	case []any:
		for _, item := range v {
			if err := portable(item); err != nil {
				return err
			}
		}
	case string:
		if uuidValue.MatchString(v) || urlValue.MatchString(v) || strings.HasPrefix(v, "//") {
			return fmt.Errorf("节点配置禁止物理标识或环境地址")
		}
	}
	return nil
}

func normalizeKey(key string) string {
	return strings.ToLower(camelBoundary.ReplaceAllString(strings.ReplaceAll(key, "-", "_"), "${1}_${2}"))
}

func forbiddenKey(key string) bool {
	if key == "id" || key == "ids" || strings.HasSuffix(key, "_id") || strings.HasSuffix(key, "_ids") {
		return true
	}
	compact := strings.ReplaceAll(key, "_", "")
	for _, word := range []string{"credential", "password", "passwd", "secret", "apikey", "accesskey", "privatekey", "authorization"} {
		if strings.Contains(compact, word) {
			return true
		}
	}
	// "token" is a credential only when it names the credential itself, not when
	// it is a quota or metric such as max_tokens or token_count.
	return key == "token" || strings.HasSuffix(key, "_token")
}

func hasAgentVersion(config map[string]any) bool {
	for key, version := range config {
		switch normalizeKey(key) {
		case "agent_version", "version":
		default:
			continue
		}
		switch value := version.(type) {
		case string:
			if strings.TrimSpace(value) != "" {
				return true
			}
		case json.Number:
			if n, err := value.Int64(); err == nil && n > 0 {
				return true
			}
			if n, err := value.Float64(); err == nil && n > 0 {
				return true
			}
		case int:
			if value > 0 {
				return true
			}
		case int8:
			if value > 0 {
				return true
			}
		case int16:
			if value > 0 {
				return true
			}
		case int32:
			if value > 0 {
				return true
			}
		case int64:
			if value > 0 {
				return true
			}
		case uint:
			if value > 0 {
				return true
			}
		case uint8:
			if value > 0 {
				return true
			}
		case uint16:
			if value > 0 {
				return true
			}
		case uint32:
			if value > 0 {
				return true
			}
		case uint64:
			if value > 0 {
				return true
			}
		case float32:
			if value > 0 {
				return true
			}
		case float64:
			if value > 0 {
				return true
			}
		}
	}
	return false
}
