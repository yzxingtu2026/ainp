package studio

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"

	"slices"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

type EditSummary struct {
	Added        int `json:"added" title:"新增节点数"`
	Updated      int `json:"updated" title:"修改节点数"`
	Removed      int `json:"removed" title:"删除节点数"`
	Connected    int `json:"connected" title:"新增边数"`
	Disconnected int `json:"disconnected" title:"移除边数"`
}
type DraftEdit struct {
	source            *draftScope
	Graph             workflow.Graph
	Name, Description *string
	Aliases           map[string]NodeLocator
	Summary           EditSummary
}
type draftScope struct {
	path      []string
	container *workflow.Node // refreshed on lookup because graph node slices may grow
	graph     workflow.Graph
	children  map[string]*draftScope
	fresh     map[string]bool
	layoutAll bool
	lastOp    map[string]int
	lastField map[string]map[string]int
}

func newScope(g workflow.Graph) *draftScope {
	return &draftScope{graph: g, children: map[string]*draftScope{}, fresh: map[string]bool{}, lastOp: map[string]int{}, lastField: map[string]map[string]int{}}
}
func (s *draftScope) node(id string) (*workflow.Node, error) {
	for i := range s.graph.Nodes {
		if s.graph.Nodes[i].ID == id {
			return &s.graph.Nodes[i], nil
		}
	}
	return nil, fmt.Errorf("unknown node %q", id)
}
func (s *draftScope) child(id string) (*draftScope, error) {
	n, err := s.node(id)
	if err != nil {
		return nil, err
	}
	if child := s.children[id]; child != nil {
		child.container = n
		return child, nil
	}
	if n.Type != "iteration" {
		return nil, fmt.Errorf("scope is not an iteration")
	}
	cfg, err := workflow.ReadIteration(*n)
	if err != nil {
		return nil, err
	}
	child := newScope(cfg.Body(s.graph.Sandbox, id))
	child.container = n
	child.path = append(slices.Clone(s.path), id)
	s.children[id] = child
	return child, nil
}

func (s *draftScope) hasScripts() bool {
	return slices.ContainsFunc(s.graph.Nodes, func(n workflow.Node) bool { return n.Type == "script" })
}

func (s *draftScope) grantSandbox(id string) {
	if s.graph.Sandbox == nil {
		s.graph.Sandbox = &workflow.SandboxGrant{Actions: []string{}}
	}
	grant := s.graph.Sandbox
	if !slices.Contains(grant.Nodes, id) {
		grant.Nodes = append(grant.Nodes, id)
	}
}

func (s *draftScope) revokeSandbox(id string) {
	if grant := s.graph.Sandbox; grant != nil {
		grant.Nodes = slices.DeleteFunc(grant.Nodes, func(node string) bool { return node == id })
	}
}

func (s *draftScope) finish(full bool) error {
	for i := range s.graph.Nodes {
		n := &s.graph.Nodes[i]
		if s.container == nil && n.Type == "script" && s.fresh[n.ID] {
			s.grantSandbox(n.ID)
		}
		if n.Type != "iteration" {
			continue
		}
		if s.children[n.ID] == nil && !(full || s.layoutAll || s.fresh[n.ID]) {
			continue
		}
		child, err := s.child(n.ID)
		if err != nil {
			return err
		}
		if err = child.finish(full || s.layoutAll); err != nil {
			return err
		}
		// Body projects the original container grant onto local scripts. Only
		// the container ID belongs in the persisted graph, even for a copy.
		if child.graph.Sandbox != nil {
			if !child.hasScripts() {
				s.revokeSandbox(n.ID)
			}
		} else if slices.ContainsFunc(child.graph.Nodes, func(local workflow.Node) bool {
			return local.Type == "script" && (s.fresh[n.ID] || child.fresh[local.ID])
		}) {
			s.grantSandbox(n.ID)
		}
		if err = child.storeBody(n); err != nil {
			return err
		}
	}
	return layoutDraft(s.graph, s.fresh, full || s.layoutAll)
}
func (s *draftScope) storeBody(parent *workflow.Node) error {
	raw, err := json.Marshal(map[string]any{"nodes": s.graph.Nodes, "edges": s.graph.Edges})
	if err != nil {
		return err
	}
	parent.Config["graph"], err = decodeValue(raw)
	return err
}
func editError(index int, op DraftOperation, field string, err error) error {
	node := op.Node
	if node == "" {
		node = op.Alias
	}
	if node == "" {
		node = op.From
	}
	location := fmt.Sprintf("operations[%d].%s", index, field)
	detail := cleanCopilot(fmt.Sprintf("scope=%q node=%q: %v", op.Scope, node, err), 0, false).(string)
	return errs.WithSafeDetails(errs.ValidationKey("workflow.copilot.edit_invalid", detail, errs.FieldError{Field: location, Message: detail}), errs.SafeDetails{Field: location, Reason: detail})
}

// EditDraft applies one bounded batch to a private copy. It performs no I/O.
func EditDraft(g workflow.Graph, req ApplyRequest, r *workflow.Registry, actions workflow.ActionSchema, lang string) (DraftEdit, error) {
	var result DraftEdit
	if len(req.Operations) == 0 || len(req.Operations) > 64 {
		return result, fmt.Errorf("expected 1–64 operations")
	}
	raw, err := json.Marshal(g)
	if err != nil {
		return result, err
	}
	var copy workflow.Graph
	if err = json.Unmarshal(raw, &copy); err != nil {
		return result, err
	}
	root := newScope(copy)
	result.Aliases = map[string]NodeLocator{}
	for i, op := range req.Operations {
		local := root
		if err = op.check(); err == nil {
			for _, id := range op.Scope {
				local, err = local.child(id)
				if err != nil {
					break
				}
			}
		}
		var before map[string]any
		if err == nil {
			if node, found := local.node(op.Node); found == nil {
				raw, _ := json.Marshal(node.Config)
				_ = json.Unmarshal(raw, &before)
			}
			err = local.apply(op, &result)
		}
		if err != nil {
			return DraftEdit{}, editError(i, op, "op", err)
		}
		target := op.Node
		if op.Alias != "" {
			target, before = op.Alias, nil
		}
		if node, found := local.node(target); found == nil {
			raw, _ := json.Marshal(node.Config)
			var after map[string]any
			_ = json.Unmarshal(raw, &after)
			if op.Alias != "" || !reflect.DeepEqual(before, after) || op.Op == "set_trigger" && op.Type != "" {
				if local.lastField[target] == nil {
					local.lastField[target] = map[string]int{}
				}
				if op.Alias != "" {
					local.lastField[target]["config"] = i
				}
				recordConfigFields(local.lastField[target], "config", before, after, i)
			}
		}
		for _, id := range append(slices.Clone(op.Path), op.Node, op.Alias, op.From, op.To) {
			if id != "" {
				local.lastOp[id] = i
			}
		}
	}
	last := len(req.Operations) - 1
	if err = root.finish(req.AutoLayout == "all"); err != nil {
		return DraftEdit{}, editError(last, req.Operations[last], "auto_layout", err)
	}
	// Keep actions across a remove-and-replace batch until all additions are known.
	if grant := root.graph.Sandbox; grant != nil && len(grant.Nodes) == 0 {
		root.graph.Sandbox = nil
	}
	if err = ValidateDraft(root.graph, r, actions, lang); err != nil {
		if issue, ok := err.(*draftNodeError); ok {
			local := root
			for _, id := range issue.scope.path {
				next, e := local.child(id)
				if e != nil {
					break
				}
				local = next
			}
			field := issue.field
			var binding *workflow.BindingError
			if errors.As(issue, &binding) {
				field = "config." + binding.Field
			}
			if i, found := local.operationIndex(issue.node, field); found {
				last = i
			}
			return DraftEdit{}, editError(last, req.Operations[last], issue.field, issue)
		}
		return DraftEdit{}, editError(last, req.Operations[last], "config", err)
	}
	result.source = root
	result.Graph = root.graph
	return result, nil
}
func (s *draftScope) add(op DraftOperation, result *DraftEdit) (*workflow.Node, error) {
	if !workflowCode.MatchString(op.Alias) {
		return nil, fmt.Errorf("invalid alias")
	}
	if _, err := s.node(op.Alias); err == nil {
		return nil, fmt.Errorf("node ID already exists")
	}
	if _, ok := result.Aliases[op.Alias]; ok {
		return nil, fmt.Errorf("alias already used in batch")
	}
	raw, err := json.Marshal(op.Config)
	if err != nil {
		return nil, err
	}
	config := map[string]any{}
	if op.Config != nil {
		v, err := decodeValue(raw)
		if err != nil {
			return nil, err
		}
		config = v.(map[string]any)
	}
	if _, ok := config["graph"]; ok {
		return nil, fmt.Errorf("edit iteration bodies through scope")
	}
	if op.Type == "iteration" {
		config["graph"] = map[string]any{"nodes": []any{}, "edges": []any{}}
	}
	n := workflow.Node{ID: op.Alias, Type: op.Type, Config: config}
	if op.Name != nil {
		n.Name = *op.Name
	}
	if op.Description != nil {
		n.Description = *op.Description
	}
	s.graph.Nodes = append(s.graph.Nodes, n)
	s.fresh[n.ID] = true
	result.Aliases[n.ID] = NodeLocator{append([]string{}, op.Scope...), n.ID}
	result.Summary.Added++
	return &s.graph.Nodes[len(s.graph.Nodes)-1], nil
}
func (s *draftScope) edge(from, to, handle string, remove bool, sum *EditSummary) error {
	if _, err := s.node(from); err != nil {
		return err
	}
	if _, err := s.node(to); err != nil {
		return err
	}
	for i, e := range s.graph.Edges {
		if e.Source == from && e.Target == to && (e.SourceHandle == handle || (e.SourceHandle == "" || e.SourceHandle == "default") && (handle == "" || handle == "default")) {
			if !remove {
				return fmt.Errorf("duplicate edge %s → %s", from, to)
			}
			s.graph.Edges = slices.Delete(s.graph.Edges, i, i+1)
			sum.Disconnected++
			return nil
		}
	}
	if remove {
		return fmt.Errorf("edge does not exist")
	}
	s.graph.Edges = append(s.graph.Edges, workflow.Edge{Source: from, Target: to, SourceHandle: handle})
	sum.Connected++
	return nil
}
func (s *draftScope) apply(op DraftOperation, result *DraftEdit) error {
	sum := &result.Summary
	switch op.Op {
	case "auto_layout":
		if op.Mode != "" && op.Mode != "new" && op.Mode != "all" {
			return fmt.Errorf("unknown layout mode")
		}
		s.layoutAll = s.layoutAll || op.Mode == "all"
		return nil
	case "set_metadata":
		if len(op.Scope) != 0 || op.Name == nil && op.Description == nil || op.Name != nil && strings.TrimSpace(*op.Name) == "" {
			return fmt.Errorf("invalid workflow metadata")
		}
		if op.Name != nil {
			result.Name = op.Name
		}
		if op.Description != nil {
			result.Description = op.Description
		}
		return nil
	case "add_node":
		_, err := s.add(op, result)
		return err
	case "connect":
		if op.Path == nil {
			return s.edge(op.From, op.To, op.Handle, false, sum)
		}
		if op.From != "" || op.To != "" || op.Handle != "" || len(op.Path) < 2 {
			return fmt.Errorf("use path or endpoints")
		}
		for i := 1; i < len(op.Path); i++ {
			if err := s.edge(op.Path[i-1], op.Path[i], "", false, sum); err != nil {
				return err
			}
		}
		return nil
	case "disconnect":
		return s.edge(op.From, op.To, op.Handle, true, sum)
	case "insert_between":
		if err := s.edge(op.From, op.To, op.Handle, true, sum); err != nil {
			return err
		}
		if _, err := s.add(op, result); err != nil {
			return err
		}
		if err := s.edge(op.From, op.Alias, op.Handle, false, sum); err != nil {
			return err
		}
		return s.edge(op.Alias, op.To, "", false, sum)
	}
	n, err := s.node(op.Node)
	if err != nil {
		return err
	}
	switch op.Op {
	case "duplicate_node":
		// Snapshot an edited body without validating temporary intermediate topology.
		if child := s.children[n.ID]; child != nil {
			if err := child.storeBody(n); err != nil {
				return err
			}
		}
		clone := *n
		raw, err := json.Marshal(n.Config)
		if err != nil {
			return err
		}
		config, err := decodeValue(raw)
		if err != nil {
			return err
		}
		clone.Config = config.(map[string]any)
		added, err := s.add(op, result)
		if err != nil {
			return err
		}
		*added = clone
		added.ID = op.Alias
		added.Position = nil
		if sourceBody := s.children[n.ID]; sourceBody != nil {
			cloned, err := s.child(added.ID)
			if err != nil {
				return err
			}
			cloned.fresh = maps.Clone(sourceBody.fresh)
			cloned.layoutAll = sourceBody.layoutAll
		}
		if op.Name != nil {
			added.Name = *op.Name
		}
		return nil
	case "remove_node":
		var refs []string
		for _, e := range s.graph.Edges {
			if e.Source == n.ID || e.Target == n.ID {
				refs = append(refs, e.Source+" → "+e.Target)
			}
		}
		for _, candidate := range s.graph.Nodes {
			if candidate.ID != n.ID && referencesNode(candidate, n.ID) {
				refs = append(refs, candidate.ID)
			}
		}
		if s.container != nil {
			outputs, _ := s.container.Config["output"].(map[string]any)
			for _, field := range sortedKeys(outputs) {
				path, _ := outputs[field].(string)
				if src, ok := workflow.PathSource(path); ok && src == n.ID {
					refs = append(refs, s.container.ID+".output."+field)
				}
			}
		}
		if n.Type == "iteration" {
			child, err := s.child(n.ID)
			if err != nil {
				return err
			}
			if len(child.graph.Nodes) > 0 {
				// Only a scripted container may be removed with its body.
				// Adding a temporary script must not unlock an existing ordinary loop.
				if !child.hasScripts() || (child.graph.Sandbox == nil && !s.fresh[n.ID]) {
					refs = append(refs, "iteration body")
				} else {
					sum.Removed += len(child.graph.Nodes)
					sum.Disconnected += len(child.graph.Edges)
				}
			}
		}
		if len(refs) > 0 {
			return fmt.Errorf("disconnect edges and remove references first: %s", strings.Join(refs, ", "))
		}
		if s.container == nil {
			s.revokeSandbox(n.ID)
		}
		s.graph.Nodes = slices.DeleteFunc(s.graph.Nodes, func(candidate workflow.Node) bool { return candidate.ID == op.Node })
		delete(s.children, op.Node)
		delete(s.fresh, op.Node)
		sum.Removed++
		return nil
	default:
		if err := editNode(n, op); err != nil {
			return err
		}
		sum.Updated++
		return nil
	}
}

// Check binding slots, not literal script bodies or arbitrary JSON text that
// happens to look like a workflow path.
func referencesNode(n workflow.Node, id string) bool {
	matches := func(value any) bool {
		path, _ := value.(string)
		source, ok := workflow.PathSource(path)
		return ok && source == id
	}
	mapping, _ := n.Config["mapping"].(map[string]any)
	for _, path := range mapping {
		if matches(path) {
			return true
		}
	}
	if matches(n.Config["condition"]) || matches(n.Config["input"]) || matches(n.Config["source"]) {
		return true
	}
	rules, _ := n.Config["rules"].([]any)
	for _, value := range rules {
		rule, _ := value.(map[string]any)
		right, _ := rule["right"].(map[string]any)
		if matches(rule["left"]) || matches(right["path"]) {
			return true
		}
	}
	groups, _ := n.Config["groups"].([]any)
	for _, value := range groups {
		group, _ := value.(map[string]any)
		paths, _ := group["sources"].([]any)
		if slices.ContainsFunc(paths, matches) {
			return true
		}
	}
	vars, _ := n.Config["variables"].(map[string]any)
	for _, value := range vars {
		decl, _ := value.(map[string]any)
		if matches(decl["source"]) {
			return true
		}
	}
	args, _ := n.Config["arguments"].(map[string]any)
	refs, _ := args["references"].([]any)
	for _, value := range refs {
		ref, _ := value.(map[string]any)
		if matches(ref["path"]) {
			return true
		}
	}
	return workflow.TemplateReferencesNode(n, id)
}

// Locate a candidate diagnostic in the batch using the same final node IDs and nested scopes as EditDraft.
func (edit DraftEdit) locateOperations(report *ValidationResult) {
	for _, group := range [][]Diagnostic{report.Errors, report.Warnings, report.Deferred} {
		for i := range group {
			d := &group[i]
			scope := edit.source
			for _, container := range d.Scope {
				scope = scope.children[container]
				if scope == nil {
					break
				}
			}
			if scope != nil {
				if index, ok := scope.operationIndex(d.NodeID, d.Field); ok {
					d.OpIndex = &index
				}
			}
		}
	}
}

// Record changed leaves so later edits to unrelated fields and edges cannot
// claim a binding or parameter diagnostic. Arrays are edited as whole fields.
func recordConfigFields(fields map[string]int, path string, before, after any, index int) {
	if reflect.DeepEqual(before, after) {
		return
	}
	old, oldMap := before.(map[string]any)
	next, nextMap := after.(map[string]any)
	if oldMap && nextMap {
		for key := range old {
			recordConfigFields(fields, path+"."+key, old[key], next[key], index)
		}
		for key := range next {
			if _, exists := old[key]; !exists {
				fields[path+"."+key] = index
			}
		}
		return
	}
	fields[path] = index
}

func (s *draftScope) operationIndex(node, field string) (int, bool) {
	if field != "config" && !strings.HasPrefix(field, "config.") {
		index, ok := s.lastOp[node]
		return index, ok
	}
	index, found := 0, false
	paths := []string{field}
	// Mapping takes precedence over retained argument literals at execution.
	if strings.HasPrefix(field, "config.arguments.") {
		paths = append(paths, strings.Replace(field, "config.arguments.", "config.mapping.", 1))
	}
	for path, candidate := range s.lastField[node] {
		for _, target := range paths {
			if path == target || strings.HasPrefix(target, path+".") || strings.HasPrefix(path, target+".") {
				if !found || candidate > index {
					index, found = candidate, true
				}
			}
		}
	}
	return index, found
}
