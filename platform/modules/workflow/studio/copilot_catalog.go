package studio

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow/connector"
)

type CatalogSearchRequest struct {
	Query  string   `json:"query,omitempty" validate:"omitempty,max=200" title:"名称、用途或逻辑编码"`
	Kinds  []string `json:"kinds,omitempty" validate:"omitempty,max=5,dive,oneof=node action agent model connector" title:"资源类型"`
	Limit  int      `json:"limit,omitempty" validate:"omitempty,min=1,max=50" title:"每页数量"`
	Cursor string   `json:"cursor,omitempty" validate:"omitempty,max=2048" title:"上一页游标"`
}
type CatalogDescribeRequest struct {
	SchemaPath string   `json:"schema_path,omitempty" validate:"omitempty,max=1024" title:"单资源 JSON Pointer，如 /input_schema/properties/arguments/properties/references/items"`
	Kind       string   `json:"kind" validate:"required,oneof=node action agent model connector" title:"资源类型"`
	IDs        []string `json:"ids" validate:"required,min=1,max=8,dive,required,max=256" title:"搜索返回的逻辑键"`
}
type CatalogItem struct {
	Kind    string `json:"kind" title:"资源类型"`
	ID      string `json:"id" title:"逻辑键"`
	Title   string `json:"title" title:"标题"`
	Purpose string `json:"purpose" title:"用途"`
	Risk    string `json:"risk" title:"风险"`
}
type CatalogSearchResult struct {
	Items      []CatalogItem `json:"items" title:"候选摘要"`
	NextCursor string        `json:"next_cursor,omitempty" title:"下一页游标"`
}
type CatalogDescription struct {
	CatalogItem
	InputSchema       json.RawMessage `json:"input_schema,omitempty" title:"节点配置输入结构"`
	ActionInputSchema json.RawMessage `json:"action_input_schema,omitempty" title:"业务动作或连接器参数结构"`
	OutputSchema      json.RawMessage `json:"output_schema,omitempty" title:"输出结构"`
	ReferencePaths    []string        `json:"reference_paths" title:"引用路径模板"`
	MinimalConfig     map[string]any  `json:"minimal_config" title:"最小合法节点配置，未知时为空"`
	ExampleStatus     string          `json:"example_status" title:"示例状态，validated 或 unknown"`
	Constraints       any             `json:"constraints,omitempty" title:"实际能力约束，未知时为空"`
	Notices           []string        `json:"notices" title:"费用、副作用与授权提示"`
}
type CatalogDescribeResult struct {
	SchemaPath string               `json:"schema_path,omitempty" title:"已展开的 JSON Pointer"`
	Schema     any                  `json:"schema,omitempty" title:"指定子结构，可沿 properties 或 items 继续钻取"`
	Items      []CatalogDescription `json:"items" title:"按请求顺序返回的资源说明"`
}
type catalogEntry struct {
	item                       CatalogItem
	nodeType                   string
	input, actionInput, output json.RawMessage
	config                     map[string]any
	constraints                any
	effect                     string
}

func copilotRead[Output, Input any](verb, name, permission, summary string, handler action.TypedHandler[Input]) action.Action {
	a := management[Output](verb, name, "read", handler)
	a.Meta.Permission = permission
	a.Meta.WorkflowExcluded = true
	a.Meta.InteractiveOnly = true
	a.Meta.AI.ExposeTool = true
	a.Meta.AI.ExclusionReason = ""
	a.Meta.AI.ToolTitle = name
	a.Meta.AI.Summary = summary
	a.Meta.AI.HumanDescription = summary
	a.Meta.AI.ResultSummary = "返回当前账号许可的有界只读查询结果"
	a.Meta.AI.Tags = []string{"工作流", "编排", "目录", "视频", "workflow"}
	return a
}
func (s *Service) copilotActions() []action.Action {
	return []action.Action{
		copilotRead[CatalogSearchResult]("catalog_search", "搜索工作流配置目录", "workflow.node_catalog", "编排前按中文名称、描述或编码搜索可用节点、业务动作、已发布智能体、生成模型及连接器。query 来自用户意图，kinds 可收窄范围。仅返回摘要与游标，随后把 kind 和 id 传给 workflow.catalog_describe；候选不代表获准执行。", s.CatalogSearch),
		copilotRead[CatalogDescribeResult]("catalog_describe", "查看工作流配置说明", "workflow.node_catalog", "把 workflow.catalog_search 返回的同一 kind 的 ids（最多8个）传入，获取输入输出、必填可选字段、最小配置及真实模型约束。结构截断时只传一个 id 并用 schema_path JSON Pointer 钻取，如 /input_schema/properties/arguments/properties/references/items，可继续追加 /properties/字段名。example_status=unknown 时须补齐配置，未知能力不可猜测；随后用 workflow.inspect 查草稿引用。只读查询不执行或授权任何节点。", s.CatalogDescribe),
		copilotRead[ValidationResult]("validate", "预检工作流", "workflow.get", "在编辑、试跑或发布前，使用 workflow.inspect 的 code、revision 和目标 mode（draft/run/publish）只读检查草稿。按 errors 的 scope、node_id、field 与候选局部 apply，冲突后重新 inspect。deferred 项在执行时校验。", s.Validate),
		copilotRead[InspectResult]("inspect", "检查工作流局部结构", "workflow.get", "code 来自 workflow.list，先用 view=outline 获取 revision 与节点定位，再用 view=node、node_ids=[{scope:[],node_id:...}] 及 include 选择 config/bindings/neighbors/outputs/inputs。循环内部 scope 填容器节点ID路径。仅返回草稿结构和可引用输出，已发布 input_schema 单列；正式运行参数仍经 workflow.get 获取。", s.Inspect),
	}
}

func (s *Service) catalogEntries(ctx context.Context) ([]catalogEntry, error) {
	ac := auth.MustFromContext(ctx)
	catalogAction, _ := s.app.Actions.Get("workflow.node_catalog")
	if !action.AllowsActor(ac, catalogAction.Meta, catalogAction.ID) {
		return nil, errs.NewKey(errs.CodeForbidden, "common.forbidden", "无权查看节点目录")
	}
	c, err := readCatalog(ctx, s.app)
	if err != nil {
		return nil, err
	}
	entries := []catalogEntry{}
	nodeTypes := map[string]workflow.NodeType{}
	for _, n := range c.NodeTypes {
		nodeTypes[n.ID] = n
		effect := "unknown"
		if e, ok := s.nodes.Extension(n.ID); ok && e.ActionID != "" {
			a, found := s.app.Actions.Get(e.ActionID)
			if !found || !action.AllowsActor(ac, a.Meta, a.ID) {
				continue
			}
			if e.Paid {
				if !paidExtensionAllowed(a.Meta) {
					continue
				}
				effect = "paid"
				if e.RequiresPayment != nil && !e.RequiresPayment(ctx) {
					effect = "read"
				}
			} else if s.allowNodeAction(ctx, a.Meta) != nil {
				continue
			}
		}
		if n.ID == "script" && !ac.HasPermission("workflow.script_execute") {
			continue
		}
		if _, ok := workflow.MediaKindForNode(n.ID); ok {
			effect = "paid"
		}
		entries = append(entries, catalogEntry{item: CatalogItem{"node", n.ID, n.Title, n.Description, "unknown"}, nodeType: n.ID, input: n.ConfigSchema, output: n.OutputSchema, config: nodeExample(n.ID), effect: effect})
	}
	var actionExample map[string]any
	for _, item := range c.Actions {
		a, _ := s.app.Actions.Get(item.ActionID)
		if !item.WorkflowCandidate || s.allowNodeAction(ctx, a.Meta) != nil {
			continue
		}
		config := map[string]any{"action_id": item.ActionID}
		if args, ok := emptyInput(item.InputSchema); ok {
			config["arguments"] = args
			if actionExample == nil {
				actionExample = config
			}
		} else {
			config = nil
		}
		entries = append(entries, catalogEntry{item: CatalogItem{"action", item.ActionID, item.Name, item.Description, item.Risk}, nodeType: "action", input: nodeTypes["action"].ConfigSchema, actionInput: item.InputSchema, output: item.OutputSchema, config: config, effect: item.SideEffect})
	}
	for i := range entries {
		if entries[i].item.Kind == "node" && entries[i].nodeType == "action" {
			entries[i].config = actionExample
			break
		}
	}
	for _, r := range c.Agent.Releases {
		entries = append(entries, catalogEntry{item: CatalogItem{"agent", r.Code + "@" + strconv.Itoa(r.Version), r.Name, localized(ctx, "workflow.copilot.agent_purpose", "已发布智能体"), "medium"}, nodeType: "agent", input: nodeTypes["agent"].ConfigSchema, output: nodeTypes["agent"].OutputSchema, config: map[string]any{"mode": "reference", "agent_code": r.Code, "agent_version": r.Version, "arguments": map[string]any{"message": "Hello"}}, effect: "paid"})
	}
	for _, m := range c.MediaModels {
		kind, ok := workflow.MediaKindForModel(m.Kind)
		if !ok {
			continue
		}
		typ := kind.NodeType
		purpose := localized(ctx, "workflow.copilot.model_"+string(m.Kind), kind.Title+"模型")
		for _, mode := range m.Modes {
			purpose += " · " + mode.Title
		}
		entries = append(entries, catalogEntry{item: CatalogItem{"model", m.Alias, m.DisplayName, purpose, "medium"}, nodeType: typ, input: nodeTypes[typ].ConfigSchema, output: nodeTypes[typ].OutputSchema, config: modelExample(m), constraints: m, effect: "paid"})
	}
	// The same repository and Action access checks back connector_list/capability_preview.
	if s.canInspectConnector(ctx) {
		repo, err := s.connectors(ctx)
		if err != nil {
			return nil, err
		}
		rows, err := repo.Order("code").Find("enabled = ? AND snapshot_version > 0", true)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			var capabilities []connector.Capability
			if json.Unmarshal(r.Snapshot, &capabilities) != nil {
				continue
			}
			for _, cap := range capabilities {
				entries = append(entries, catalogEntry{item: CatalogItem{"connector", r.Code + "/" + cap.Name, r.Name + " · " + cap.Name, cap.Description, cap.Risk}, nodeType: "connector.call", input: nodeTypes["connector.call"].ConfigSchema, actionInput: cap.InputSchema, config: map[string]any{"connector_code": r.Code, "capability": cap.Name, "fingerprint": cap.Fingerprint}, effect: cap.SideEffect})
			}
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entryKey(entries[i].item) < entryKey(entries[j].item) })
	return entries, nil
}
func entryKey(item CatalogItem) string { return item.Kind + ":" + item.ID }

type catalogCursor struct {
	After string `json:"after"`
	Query string `json:"query"`
}

func (s *Service) CatalogSearch(ctx context.Context, req CatalogSearchRequest) (any, error) {
	entries, err := s.catalogEntries(ctx)
	if err != nil {
		return nil, err
	}
	kinds := slices.Clone(req.Kinds)
	sort.Strings(kinds)
	ac := auth.MustFromContext(ctx)
	permissions := slices.Clone(ac.Permissions)
	sort.Strings(permissions)
	fingerprint, _ := json.Marshal([]any{ac.TenantID, ac.PrincipalID, ac.Realm, ac.ClientSurface, permissions, strings.ToLower(strings.TrimSpace(req.Query)), kinds})
	hash := fmt.Sprintf("%x", sha256.Sum256(fingerprint))
	var cursor catalogCursor
	if req.Cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(req.Cursor)
		if err != nil || json.Unmarshal(raw, &cursor) != nil || cursor.Query != hash || cursor.After == "" {
			return nil, copilotInvalid()
		}
	}
	limit := req.Limit
	if limit == 0 {
		limit = 20
	}
	out := CatalogSearchResult{Items: []CatalogItem{}}
	terms := strings.Fields(strings.ToLower(req.Query))
	for _, e := range entries {
		if entryKey(e.item) <= cursor.After || len(kinds) > 0 && !slices.Contains(kinds, e.item.Kind) {
			continue
		}
		text := strings.ToLower(e.item.ID + " " + e.item.Title + " " + e.item.Purpose)
		matches := true
		for _, term := range terms {
			if !strings.Contains(text, term) {
				matches = false
				break
			}
		}
		if !matches {
			continue
		}
		if len(out.Items) == limit {
			raw, _ := json.Marshal(catalogCursor{entryKey(out.Items[len(out.Items)-1]), hash})
			out.NextCursor = base64.RawURLEncoding.EncodeToString(raw)
			break
		}
		out.Items = append(out.Items, e.item)
	}
	return safeCopilot(out)
}
func (s *Service) CatalogDescribe(ctx context.Context, req CatalogDescribeRequest) (any, error) {
	entries, err := s.catalogEntries(ctx)
	if err != nil {
		return nil, err
	}
	byKey := map[string]catalogEntry{}
	for _, e := range entries {
		byKey[entryKey(e.item)] = e
	}
	out := CatalogDescribeResult{Items: []CatalogDescription{}}
	for _, id := range req.IDs {
		e, ok := byKey[req.Kind+":"+id]
		if !ok {
			return nil, errs.NewKey(errs.CodeNotFound, "workflow.copilot.unavailable", "资源不存在或当前不可用")
		}
		d := CatalogDescription{CatalogItem: e.item, InputSchema: e.input, ActionInputSchema: e.actionInput, OutputSchema: e.output, MinimalConfig: e.config, Constraints: e.constraints, ExampleStatus: "unknown", ReferencePaths: []string{"$nodes/<node_id>"}, Notices: []string{localized(ctx, "workflow.copilot.discovery_only", "候选须在执行时重新鉴权，示例只校验配置结构与语义，未授权付费或外部调用。")}}
		// For scripts the output shape belongs to the instance. Project the
		// example's own contract and paths alongside its minimal config.
		if e.nodeType == "script" {
			d.OutputSchema, _ = json.Marshal(e.config["output_schema"])
			d.Notices = append(d.Notices, localized(ctx, "workflow.node.script.example", "total 仅为示例。实际输出字段由各脚本的 output_schema 声明。"))
		}
		valid := e.config != nil && s.nodes.ValidateConfig(e.nodeType, e.config) == nil
		if valid && e.item.Kind == "model" {
			valid = s.app.WorkflowMedia != nil && s.app.WorkflowMedia.Validate(ctx, workflow.Node{Type: e.nodeType, Config: e.config}) == nil
		}
		var output struct{ Properties map[string]json.RawMessage }
		if json.Unmarshal(d.OutputSchema, &output) == nil {
			for _, key := range slices.Sorted(maps.Keys(output.Properties)) {
				d.ReferencePaths = append(d.ReferencePaths, "$nodes/<node_id>/"+pointerPart(key))
			}
		}
		if valid {
			d.ExampleStatus = "validated"
		} else {
			d.MinimalConfig = nil
		}
		if e.effect != "read" && e.effect != "none" {
			d.Notices = append(d.Notices, localized(ctx, "workflow.copilot.effect_"+e.effect, localized(ctx, "workflow.copilot.effect_unknown", "费用与副作用未知，请查看执行策略。")))
		}
		if !valid {
			d.Notices = append(d.Notices, localized(ctx, "workflow.copilot.example_unknown", "缺少生成合法示例所需的业务值或能力信息，请按输入结构补齐。"))
		}
		if req.SchemaPath != "" {
			if len(req.IDs) != 1 {
				return nil, copilotInvalid()
			}
			schema, err := catalogSubschema(d, req.SchemaPath)
			if err != nil {
				return nil, err
			}
			return safeCopilot(CatalogDescribeResult{Items: []CatalogDescription{}, SchemaPath: req.SchemaPath, Schema: schema})
		}
		d.Notices = append(d.Notices, localized(ctx, "workflow.copilot.schema_drill", "结构截断时保留 kind、单个 id，使用 schema_path JSON Pointer 钻取，如 /input_schema/properties/arguments/properties/references/items；继续追加 /properties/字段名 可展开更深层。"))
		out.Items = append(out.Items, d)
	}
	return safeCopilot(out)
}
func copilotInvalid() error {
	return errs.ValidationKey("workflow.copilot.invalid", "查询参数或游标无效，请重新搜索")
}

// Required business values cannot be invented from a JSON Schema.
func emptyInput(raw json.RawMessage) (map[string]any, bool) {
	var schema struct {
		Required []string `json:"required"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &schema) != nil || len(schema.Required) > 0 {
		return nil, false
	}
	return map[string]any{}, true
}
func nodeExample(id string) map[string]any {
	if kind, ok := workflow.MediaKindForNode(id); ok {
		return map[string]any{"waive_confirmation": false, "arguments": map[string]any{kind.InputField: "Hello"}}
	}
	switch id {
	case "script":
		return map[string]any{
			"language":      "python",
			"source":        "from ainp_io import arguments, emit\nemit({'total': arguments['a'] + arguments['b']})",
			"arguments":     map[string]any{"a": 12, "b": 4},
			"output_schema": map[string]any{"type": "object", "properties": map[string]any{"total": map[string]any{"type": "integer"}}, "required": []any{"total"}, "additionalProperties": false},
		}
	case "trigger.manual", "end", "iteration.break", "iteration.continue":
		return map[string]any{}
	case "agent":
		return map[string]any{"mode": "custom", "output_mode": "text", "arguments": map[string]any{"message": "Hello"}}
	case "branch":
		return map[string]any{"condition": "$input/ready"}
	case "aggregate":
		return map[string]any{"groups": []any{map[string]any{"name": "result", "sources": []any{"$nodes/source/text"}}}}
	case "iteration":
		return map[string]any{"input": "$input/items", "output": map[string]any{}, "graph": map[string]any{"nodes": []any{}, "edges": []any{}}}
	case "iteration.set_variable":
		return map[string]any{"target": "result", "operation": "set", "value": ""}
	case "http":
		return map[string]any{"method": "GET", "url": "${$input/url}"}
	}
	return nil
}
func modelExample(m aimodelruntime.GenerationModel) map[string]any {
	// An image-only model needs a real accessible reference before an example can be validated.
	if !slices.ContainsFunc(m.Modes, func(mode aimodelruntime.GenerationMode) bool { return mode.MinImages == 0 }) {
		return nil
	}
	kind, ok := workflow.MediaKindForModel(m.Kind)
	if !ok {
		return nil
	}
	cfg := nodeExample(kind.NodeType)
	args := cfg["arguments"].(map[string]any)
	args["model_alias"] = m.Alias
	return cfg
}

func (s *Service) canInspectConnector(ctx context.Context) bool {
	ac := auth.MustFromContext(ctx)
	list, _ := s.app.Actions.Get("workflow.connector_list")
	preview, _ := s.app.Actions.Get("workflow.capability_preview")
	return action.AllowsActor(ac, list.Meta, list.ID) && action.AllowsActor(ac, preview.Meta, preview.ID)
}

// Resolve only schema roots of an already-authorized catalog entry. Returning
// the subtree near the result root also keeps it within Tool Runtime's depth.
func catalogSubschema(d CatalogDescription, path string) (any, error) {
	if len(path) > 1024 || !strings.HasPrefix(path, "/") || !workflow.ValidPath("$input"+path) {
		return nil, copilotInvalid()
	}
	parts := strings.Split(path[1:], "/")
	roots := map[string]json.RawMessage{"input_schema": d.InputSchema, "action_input_schema": d.ActionInputSchema, "output_schema": d.OutputSchema}
	raw, ok := roots[parts[0]]
	var value any
	if !ok || json.Unmarshal(raw, &value) != nil {
		return nil, copilotInvalid()
	}
	for _, part := range parts[1:] {
		key := strings.NewReplacer("~1", "/", "~0", "~").Replace(part)
		switch current := value.(type) {
		case map[string]any:
			value, ok = current[key]
		case []any:
			index, err := strconv.Atoi(key)
			ok = err == nil && index >= 0 && index < len(current) && strconv.Itoa(index) == key
			if ok {
				value = current[index]
			}
		default:
			ok = false
		}
		if !ok {
			return nil, copilotInvalid()
		}
	}
	return value, nil
}
