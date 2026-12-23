// Package workflow defines the portable graph contract shared by editors and runtimes.
package workflow

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode"

	"github.com/santhosh-tekuri/jsonschema/v5"
)

type NodeType struct {
	MediaKind      string          `json:"media_kind,omitempty" title:"生成模型类型"`
	ID             string          `json:"id" title:"类型标识"`
	Title          string          `json:"title" title:"名称"`
	TitleKey       string          `json:"title_key" title:"翻译键"`
	Description    string          `json:"description" title:"节点描述"`
	DescriptionKey string          `json:"-"`
	Category       string          `json:"category" title:"分类"`
	ConfigSchema   json.RawMessage `json:"config_schema" title:"配置结构"`
	InputSchema    json.RawMessage `json:"input_schema,omitempty" title:"输入参数"`
	OutputSchema   json.RawMessage `json:"output_schema" title:"输出结构"`
	ExecutorRef    string          `json:"executor_ref" title:"执行器引用"`
}

type definition struct {
	node      NodeType
	config    *jsonschema.Schema
	output    *jsonschema.Schema
	extension Extension
}
type Registry struct {
	runtime bool
	mu      sync.RWMutex
	types   map[string]definition
}

var logicalID = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,127}$`)

func compile(raw json.RawMessage, labels bool) (*jsonschema.Schema, error) {
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, fmt.Errorf("节点 Schema JSON 无效: %w", err)
	}
	if root["type"] != "object" {
		return nil, fmt.Errorf("节点 Schema 必须为对象")
	}
	if labels {
		if err := checkTitles(root); err != nil {
			return nil, err
		}
	}
	c := jsonschema.NewCompiler()
	c.LoadURL = func(string) (io.ReadCloser, error) { return nil, fmt.Errorf("节点 Schema 不支持外部引用") }
	if err := c.AddResource("node.json", bytes.NewReader(raw)); err != nil {
		return nil, err
	}
	return c.Compile("node.json")
}

func checkTitles(schema any) error {
	switch s := schema.(type) {
	case map[string]any:
		for key, child := range s {
			switch key {
			case "properties", "patternProperties":
				fields, _ := child.(map[string]any)
				for name, property := range fields {
					spec, _ := property.(map[string]any)
					title, _ := spec["title"].(string)
					if strings.IndexFunc(title, func(r rune) bool { return unicode.Is(unicode.Han, r) }) < 0 {
						return fmt.Errorf("配置字段 %s 缺少中文 title", name)
					}
					if err := checkTitles(property); err != nil {
						return err
					}
				}
			case "definitions", "$defs", "dependentSchemas":
				definitions, _ := child.(map[string]any)
				for _, spec := range definitions {
					if err := checkTitles(spec); err != nil {
						return err
					}
				}
			case "items", "prefixItems", "additionalProperties", "allOf", "oneOf", "anyOf", "if", "then", "else", "contains", "not":
				if err := checkTitles(child); err != nil {
					return err
				}
			}
		}
	case []any:
		for _, v := range s {
			if err := checkTitles(v); err != nil {
				return err
			}
		}
	}
	return nil
}

// NewRuntimeRegistry creates the catalog shared by the API and the worker.
// The zero-value Registry also supports standalone validation of draft schemas.
func NewRuntimeRegistry() *Registry { return &Registry{runtime: true} }

// Register adds a schema for offline graph validation.
func (r *Registry) Register(n NodeType) error {
	if r.runtime {
		return fmt.Errorf("运行时节点类型必须成对注册执行器")
	}
	return r.register(n, Extension{})
}

var namespaceID = regexp.MustCompile(`^[a-z][a-z0-9]*(?:[._-][a-z0-9]+)*$`)

// RegisterExtension atomically binds an owner-scoped type to its executable contract.
func (r *Registry) RegisterExtension(owner string, n NodeType, e Extension) error {
	if !namespaceID.MatchString(owner) || !namespaceID.MatchString(n.ID) || !strings.HasPrefix(n.ID, owner+".") || strings.HasPrefix(n.ID, "trigger.") {
		return fmt.Errorf("节点 %q 必须使用模块命名空间 %q", n.ID, owner)
	}
	if e.Execute == nil || (e.RequiresPayment != nil && !e.Paid) || (e.Paid && e.ActionID == "") || (e.ActionID != "" && !logicalID.MatchString(e.ActionID)) {
		return fmt.Errorf("节点 %s 的执行器或绑定动作无效", n.ID)
	}
	n.ExecutorRef = n.ID
	if n.Category == "" {
		n.Category = owner
	}
	return r.register(n, e)
}

func (r *Registry) Extension(id string) (Extension, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e := r.types[id].extension
	return e, e.Execute != nil
}

func (r *Registry) ValidateOutput(id string, raw json.RawMessage) error {
	r.mu.RLock()
	d, ok := r.types[id]
	r.mu.RUnlock()
	var value any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if !ok || !json.Valid(raw) || dec.Decode(&value) != nil || d.output.Validate(value) != nil {
		return fmt.Errorf("节点 %s 输出不符合 Schema", id)
	}
	return nil
}

func (r *Registry) register(n NodeType, e Extension) error {
	if !logicalID.MatchString(n.ID) || strings.TrimSpace(n.Title) == "" || strings.TrimSpace(n.Category) == "" || strings.TrimSpace(n.ExecutorRef) == "" {
		return fmt.Errorf("节点类型缺少标识、标题、分类或执行器引用")
	}
	cfg, err := compile(n.ConfigSchema, true)
	if err != nil {
		return fmt.Errorf("%s 配置 Schema 无效: %w", n.ID, err)
	}
	out, err := compile(n.OutputSchema, false)
	if err != nil {
		return fmt.Errorf("%s 输出 Schema 无效: %w", n.ID, err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.types[n.ID]; ok {
		return fmt.Errorf("节点类型 %s 重复注册", n.ID)
	}
	if r.types == nil {
		r.types = make(map[string]definition)
	}
	r.types[n.ID] = definition{node: cloneNode(n), config: cfg, output: out, extension: e}
	return nil
}

func cloneNode(n NodeType) NodeType {
	n.ConfigSchema = bytes.Clone(n.ConfigSchema)
	n.OutputSchema = bytes.Clone(n.OutputSchema)
	return n
}
func (r *Registry) List() []NodeType {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]NodeType, 0, len(r.types))
	for _, d := range r.types {
		out = append(out, cloneNode(d.node))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// AllowsArgument reports whether the registered arguments object accepts a binding
// to the named field. Open business payloads retain their dynamic field names.
func (r *Registry) AllowsArgument(nodeType, field string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	definition, ok := r.types[nodeType]
	if !ok {
		return false
	}
	args := definition.config.Properties["arguments"]
	return args == nil || args.AdditionalProperties != false || args.Properties[field] != nil
}
func (r *Registry) ValidateConfig(id string, config map[string]any) error {
	return r.validateConfig(Node{ID: id, Type: id, Config: config}, nil, "")
}
func (r *Registry) validateConfig(n Node, scope *ItemScope, lang string) error {
	id, config := n.Type, n.Config
	r.mu.RLock()
	d, ok := r.types[id]
	r.mu.RUnlock()
	if !ok {
		return fmt.Errorf("未注册的节点类型 %s", id)
	}
	if config == nil {
		return fmt.Errorf("节点配置必须是对象")
	}
	if err := d.config.Validate(config); err != nil {
		if id == "aggregate" {
			return aggregateError(lang, "config")
		}
		if id == "iteration" {
			return IterationError(lang, "fields")
		}
		return fmt.Errorf("节点 %s 配置不符合 Schema", id)
	}
	if id == "aggregate" {
		_, err := aggregateGroups(n, lang)
		return err
	}
	if id == "branch" {
		// Condition operands are business values and paths, including literal URLs and UUIDs.
		return ValidateBranchPaths(n, nil, lang, scope)
	}
	if id == "end" || id == "iteration" {
		// Output names are user-defined. Graph validation visits each body config separately.
		return nil
	}
	if id == "agent" {
		if _, err := ReadAgent(n); err != nil {
			return fmt.Errorf("节点 %s：%w", n.ID, err)
		}
	}
	if id == "script" {
		if _, err := scriptOutputSchema(n, lang); err != nil {
			return err
		}
	}
	if id == "trigger.manual" {
		if _, err := manualSchema(n); err != nil {
			return err
		}
	}
	if IsMediaNode(n) || id == "agent" {
		return validateMediaConfig(n, scope)
	}
	if id == "http" {
		return portableHTTP(config)
	}
	if id == "trigger.action_event" {
		return portableActionEvent(config)
	}
	if d.extension.ActionID != "" {
		return portableActionArguments(config)
	}
	return portable(config)
}
