package studio

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

// Scope contains the iteration container IDs from the root, with local NodeID.
// Paths inside a scope use the engine's existing JSON Pointer binding syntax.
type NodeLocator struct {
	Scope  []string `json:"scope" validate:"omitempty,max=4,dive,required,max=128" title:"从根开始的循环容器路径"`
	NodeID string   `json:"node_id" validate:"required,max=128" title:"作用域内的节点标识"`
}
type InspectRequest struct {
	CodeRequest
	View    string        `json:"view" validate:"required,oneof=outline node" title:"概要或局部节点"`
	NodeIDs []NodeLocator `json:"node_ids,omitempty" validate:"omitempty,max=8,dive" title:"局部节点定位"`
	Include []string      `json:"include,omitempty" validate:"omitempty,max=5,dive,oneof=config bindings neighbors outputs inputs" title:"按需包含的字段"`
}

func (r InspectRequest) Validate(ctx context.Context) error {
	if err := r.CodeRequest.Validate(ctx); err != nil {
		return err
	}
	if r.View == "node" && len(r.NodeIDs) == 0 || r.View == "outline" && len(r.NodeIDs) > 0 {
		return copilotInvalid()
	}
	return nil
}

type OutputReference struct {
	Path   string         `json:"path" title:"作用域内引用路径"`
	Schema map[string]any `json:"schema" title:"输出结构，空对象表示未知"`
	Known  bool           `json:"known" title:"是否具有已声明的结构"`
}
type InspectedNode struct {
	NodeLocator
	Children         []NodeLocator     `json:"children,omitempty" title:"循环体内的节点定位"`
	Type             string            `json:"type" title:"节点类型"`
	Name             string            `json:"name,omitempty" title:"节点名称"`
	Config           map[string]any    `json:"config,omitempty" title:"脱敏局部配置"`
	Bindings         any               `json:"bindings,omitempty" title:"字段绑定"`
	Upstream         []NodeLocator     `json:"upstream,omitempty" title:"可到达的上游节点"`
	Downstream       []NodeLocator     `json:"downstream,omitempty" title:"直接下游节点"`
	AvailableOutputs []OutputReference `json:"available_outputs,omitempty" title:"当前作用域可引用输出"`
}
type InspectResult struct {
	Code                 string                      `json:"code" title:"工作流编码"`
	Revision             int64                       `json:"revision" title:"工作流修订号"`
	Version              int64                       `json:"version" title:"编辑版本号"`
	Status               string                      `json:"status" title:"编辑版本状态"`
	Enabled              bool                        `json:"enabled" title:"是否启用"`
	PublishedVersionID   *string                     `json:"published_version_id" title:"已发布版本标识"`
	DraftInputSchema     *workflow.ManualInputSchema `json:"draft_input_schema,omitempty" title:"当前编辑图的手动输入结构"`
	PublishedInputSchema *workflow.ManualInputSchema `json:"published_input_schema,omitempty" title:"已发布正式运行输入结构"`
	Nodes                []InspectedNode             `json:"nodes" title:"节点摘要或选中的局部节点"`
	Edges                []workflow.Edge             `json:"edges,omitempty" title:"根作用域连线摘要"`
	NodeCount            int                         `json:"node_count" title:"根作用域节点总数"`
	EdgeCount            int                         `json:"edge_count" title:"根作用域连线总数"`
	Truncated            bool                        `json:"truncated" title:"概要是否截断"`
}

func (s *Service) Inspect(ctx context.Context, req InspectRequest) (any, error) {
	a, _ := s.app.Actions.Get("workflow.get")
	if !action.AllowsActor(auth.MustFromContext(ctx), a.Meta, a.ID) {
		return nil, errs.NewKey(errs.CodeForbidden, "common.forbidden", "无权查看工作流")
	}
	value, err := s.Get(ctx, req.CodeRequest)
	if err != nil {
		return nil, err
	}
	detail := value.(Detail)
	g := detail.Version.GraphJSON
	out := InspectResult{Code: detail.Code, Revision: detail.Revision, Version: detail.Version.Number, Status: detail.Version.Status, Enabled: detail.Enabled, PublishedVersionID: detail.PublishedVersionID, Nodes: []InspectedNode{}, NodeCount: len(g.Nodes), EdgeCount: len(g.Edges)}
	if slices.Contains(req.Include, "inputs") {
		out.DraftInputSchema, err = g.ManualInputSchema()
		if err != nil {
			return nil, copilotInvalid()
		}
		out.PublishedInputSchema = detail.InputSchema
	}
	if req.View == "outline" {
		for _, n := range g.Nodes[:min(len(g.Nodes), 100)] {
			out.Nodes = append(out.Nodes, InspectedNode{NodeLocator: NodeLocator{Scope: []string{}, NodeID: n.ID}, Type: n.Type, Name: n.Name})
		}
		out.Edges = g.Edges[:min(len(g.Edges), 100)]
		out.Truncated = len(g.Nodes) > 100 || len(g.Edges) > 100
		return safeCopilot(out)
	}
	// Restrict action-derived schema disclosure by the current actor on each call.
	actions := s.visibleSchemas(ctx)
	for _, loc := range req.NodeIDs {
		local, scope, err := s.inspectScope(g, loc.Scope, actions)
		if err != nil {
			return nil, err
		}
		var target *workflow.Node
		for i := range local.Nodes {
			if local.Nodes[i].ID == loc.NodeID {
				target = &local.Nodes[i]
				break
			}
		}
		if target == nil {
			return nil, inspectMissing()
		}
		n := InspectedNode{NodeLocator: loc, Type: target.Type, Name: target.Name}
		if n.Scope == nil {
			n.Scope = []string{}
		}
		if target.Type == "iteration" {
			cfg, err := workflow.ReadIteration(*target)
			if err != nil {
				return nil, inspectMissing()
			}
			childScope := append(slices.Clone(n.Scope), target.ID)
			for _, child := range cfg.Graph.Nodes {
				n.Children = append(n.Children, NodeLocator{childScope, child.ID})
			}
		}
		if slices.Contains(req.Include, "config") {
			n.Config = map[string]any{}
			for key, value := range target.Config {
				// Iteration bodies are located individually, never expanded into the parent response.
				if key != "graph" && !(target.Type == "script" && key == "source") {
					n.Config[key] = value
				}
			}
		}
		if slices.Contains(req.Include, "bindings") {
			n.Bindings = target.Config["mapping"]
		}
		// Loop body execution receives only direct predecessor values, unlike the root graph.
		parents := map[string]bool{}
		if scope == nil {
			parents = local.Ancestors()[target.ID]
		} else {
			for _, edge := range local.Edges {
				if edge.Target == target.ID {
					parents[edge.Source] = true
				}
			}
		}
		if slices.Contains(req.Include, "neighbors") {
			ids := []string{}
			for id := range parents {
				ids = append(ids, id)
			}
			sort.Strings(ids)
			for _, id := range ids {
				n.Upstream = append(n.Upstream, NodeLocator{n.Scope, id})
			}
			for _, edge := range local.Edges {
				if edge.Source == target.ID {
					n.Downstream = append(n.Downstream, NodeLocator{n.Scope, edge.Target})
				}
			}
		}
		if slices.Contains(req.Include, "outputs") {
			n.AvailableOutputs = s.inspectOutputs(local, parents, scope, actions)
		}
		out.Nodes = append(out.Nodes, n)
	}
	return safeCopilot(out)
}
func inspectMissing() error {
	return errs.NewKey(errs.CodeNotFound, "workflow.copilot.node_unavailable", "节点或作用域不存在或不可用")
}
func (s *Service) inspectScope(root workflow.Graph, path []string, actions workflow.ActionSchema) (workflow.Graph, *workflow.ItemScope, error) {
	current := root
	var scope *workflow.ItemScope
	for _, id := range path {
		found := false
		for _, n := range current.Nodes {
			if n.ID != id || n.Type != "iteration" {
				continue
			}
			cfg, err := workflow.ReadIteration(n)
			if err != nil {
				return workflow.Graph{}, nil, inspectMissing()
			}
			scope = s.nodes.IterationScope(current, cfg.Input, actions)
			scope.VariableSchema = map[string]map[string]any{}
			for name, v := range cfg.Variables {
				scope.VariableSchema[name] = v.Schema()
			}
			current = cfg.Body(current.Sandbox, n.ID)
			found = true
			break
		}
		if !found {
			return workflow.Graph{}, nil, inspectMissing()
		}
	}
	return current, scope, nil
}
func pointerPart(id string) string { return strings.NewReplacer("~", "~0", "/", "~1").Replace(id) }
func (s *Service) inspectOutputs(g workflow.Graph, parents map[string]bool, scope *workflow.ItemScope, actions workflow.ActionSchema) []OutputReference {
	paths := map[string]bool{}
	for _, n := range g.Nodes {
		if parents[n.ID] {
			root := "$nodes/" + pointerPart(n.ID)
			paths[root] = true
			schema, ok := s.nodes.OutputSchema(n, actions)
			if ok == nil {
				collectOutputPaths(paths, root, schema, 0)
			}
		}
	}
	if scope != nil {
		paths["$item"], paths["$index"] = true, true
		for name := range scope.VariableSchema {
			paths["$vars/"+pointerPart(name)] = true
		}
	}
	// The engine resolves $input fields from the current draft's manual trigger.
	for _, n := range g.Nodes {
		if n.Type == "trigger.manual" && n.Config["input_schema"] != nil {
			paths["$input"] = true
			if raw, err := json.Marshal(n.Config["input_schema"]); err == nil {
				var schema map[string]any
				if json.Unmarshal(raw, &schema) == nil {
					collectOutputPaths(paths, "$input", schema, 0)
				}
			}
			break
		}
	}
	for _, n := range g.Nodes {
		collectReferencePaths(paths, n.Config, scope, parents)
	}
	ordered := slices.Sorted(maps.Keys(paths))
	out := []OutputReference{}
	for _, path := range ordered {
		schema, ok := s.nodes.ScopedPathSchema(g, path, scope, actions)
		if !ok {
			continue
		}
		out = append(out, OutputReference{Path: path, Schema: schema, Known: len(schema) > 0})
	}
	return out
}

func collectOutputPaths(paths map[string]bool, prefix string, schema map[string]any, depth int) {
	if depth >= 4 || len(paths) >= 200 {
		return
	}
	if properties, ok := schema["properties"].(map[string]any); ok {
		for _, key := range sortedKeys(properties) {
			if len(paths) >= 200 {
				break
			}
			raw := properties[key]
			child, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			path := prefix + "/" + pointerPart(key)
			paths[path] = true
			collectOutputPaths(paths, path, child, depth+1)
		}
	}
	if item, ok := schema["items"].(map[string]any); ok && len(paths) < 200 {
		path := prefix + "/0"
		paths[path] = true
		collectOutputPaths(paths, path, item, depth+1)
	}
}

func collectReferencePaths(paths map[string]bool, value any, scope *workflow.ItemScope, parents map[string]bool) {
	switch current := value.(type) {
	case string:
		if workflow.ValidPath(current, scope) {
			if source, mapped := workflow.PathSource(current); mapped && !parents[source] {
				return
			}
			paths[current] = true
		}
	case map[string]any:
		for _, child := range current {
			collectReferencePaths(paths, child, scope, parents)
		}
	case []any:
		for _, child := range current {
			collectReferencePaths(paths, child, scope, parents)
		}
	}
}

func (s *Service) visibleSchemas(ctx context.Context) workflow.ActionSchema {
	return func(id string) json.RawMessage {
		a, ok := s.app.Actions.Get(id)
		if !ok || !action.AllowsActor(auth.MustFromContext(ctx), a.Meta, a.ID) {
			return nil
		}
		return s.actionOutputSchema(id)
	}
}
