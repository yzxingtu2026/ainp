package studio

import (
	"context"
	"encoding/json"
	"sort"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/capability"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

type ActionNode struct {
	ActionID              string                  `json:"action_id" title:"动作标识"`
	Name                  string                  `json:"name" title:"名称"`
	Description           string                  `json:"description" title:"动作描述"`
	Capability            string                  `json:"capability" title:"能力分组"`
	WorkflowCandidate     bool                    `json:"workflow_candidate" title:"工作流面板候选"`
	InputSchema           json.RawMessage         `json:"input_schema" title:"输入参数"`
	OutputSchema          json.RawMessage         `json:"output_schema" title:"输出参数"`
	Risk                  string                  `json:"risk" title:"风险"`
	SideEffect            string                  `json:"side_effect" title:"副作用"`
	RequiresConfirmation  bool                    `json:"requires_confirmation" title:"需要确认"`
	EventFields           action.CompletionFields `json:"event_fields" title:"可映射事件字段"`
	EventTriggerCandidate bool                    `json:"event_trigger_candidate" title:"可用作事件触发器"`
}

// RunnerOption intentionally excludes operational metadata from the editor.
type RunnerOption struct {
	Name   string   `json:"name" title:"运行器名称"`
	Labels []string `json:"labels" title:"运行器标签"`
}

type Catalog struct {
	Runners     []RunnerOption                   `json:"runners" title:"在线运行器选项"`
	Agent       workflow.AgentCatalog            `json:"agent" title:"智能体配置选项"`
	MediaModels []aimodelruntime.GenerationModel `json:"media_models" title:"可用生成模型"`
	NodeTypes   []workflow.NodeType              `json:"node_types" title:"节点类型"`
	Actions     []ActionNode                     `json:"actions" title:"动作目录"`
	Groups      []CatalogGroup                   `json:"groups" title:"分组目录"`
}

// CatalogGroup 统一节点分类与能力分组的展示形态：id 作 key，title 已本地化。
type CatalogGroup struct {
	ID    string `json:"id" title:"分组标识"`
	Title string `json:"title" title:"分组名称"`
	Kind  string `json:"kind" title:"分组类型"`
	Icon  string `json:"icon,omitempty" title:"分组图标"`
}

const fallbackGroupIcon = "mdi:puzzle-outline"

func localized(ctx context.Context, key, fallback string) string {
	if key != "" {
		if v := i18n.T(i18n.FromCtx(ctx), key); v != key {
			return v
		}
	}
	return fallback
}

func catalog(a *app.App) action.TypedHandler[struct{}] {
	return func(ctx context.Context, _ struct{}) (any, error) {
		out, err := readCatalog(ctx, a)
		if err != nil {
			return nil, err
		}
		out.Runners = []RunnerOption{}
		ac := auth.MustFromContext(ctx)
		if a.RunnerDirectory != nil && ac.Authenticated && auth.NormalizeRealm(ac.Realm) == auth.RealmTenant && ac.TenantID != "" {
			online, err := a.RunnerDirectory.OnlineRunners(ctx, ac.TenantID)
			if err != nil {
				return nil, err
			}
			for _, r := range online {
				out.Runners = append(out.Runners, RunnerOption{Name: r.Name, Labels: append([]string{}, r.Labels...)})
			}
		}
		return out, nil
	}
}

// readCatalog is the shared actor-scoped source for the editor and Copilot.
func readCatalog(ctx context.Context, a *app.App) (Catalog, error) {
	out := Catalog{NodeTypes: a.WorkflowNodes.List(), Actions: []ActionNode{}, Groups: []CatalogGroup{}}
	if a.WorkflowAgent != nil {
		var err error
		out.Agent, err = a.WorkflowAgent.WorkflowAgentCatalog(ctx)
		if err != nil {
			return Catalog{}, err
		}
	}
	if a.WorkflowMedia != nil {
		var err error
		out.MediaModels, err = a.WorkflowMedia.Catalog(ctx)
		if err != nil {
			return Catalog{}, err
		}
	}
	ac := auth.MustFromContext(ctx)
	for i, n := range out.NodeTypes {
		if n.ID == "script" {
			out.NodeTypes[i].ConfigSchema = localizeInputSchema(ctx, n.ConfigSchema)
		}
		out.NodeTypes[i].Title = localized(ctx, n.TitleKey, n.Title)
		out.NodeTypes[i].Description = localized(ctx, n.DescriptionKey, n.Description)
		if e, ok := a.WorkflowNodes.Extension(n.ID); ok && e.ActionID != "" {
			if bound, ok := a.Actions.Get(e.ActionID); ok && bound.Meta.AI != nil && action.AllowsActor(ac, bound.Meta, bound.ID) {
				out.NodeTypes[i].InputSchema = localizeInputSchema(ctx, action.ToolInputSchema(bound.Meta.AI.InputSchema))
			}
		}
	}
	for _, a := range a.Actions.List() {
		if !action.AllowsActor(ac, a.Meta, a.ID) {
			continue
		}
		item := ActionNode{ActionID: a.ID, Name: localized(ctx, a.Meta.NameKey, a.Meta.Name), Description: localized(ctx, a.Meta.DescriptionKey, a.Meta.Description), Capability: a.Meta.Capability, WorkflowCandidate: a.Meta.WorkflowCandidate()}
		if ai := a.Meta.AI; ai != nil {
			item.InputSchema = localizeInputSchema(ctx, action.ToolInputSchema(ai.InputSchema))
			item.OutputSchema = ai.OutputSchema
			item.Risk = ai.Risk
			item.SideEffect = ai.SideEffect
			item.RequiresConfirmation = ai.RequiresConfirmation
			item.EventTriggerCandidate = a.Meta.EmitsCompletion()
			item.EventFields = a.Meta.CompletionFields
		}
		out.Actions = append(out.Actions, item)
	}
	sort.Slice(out.Actions, func(i, j int) bool { return out.Actions[i].ActionID < out.Actions[j].ActionID })
	out.Groups = catalogGroups(ctx, out, a.Capabilities)
	return out, nil
}

func catalogGroups(ctx context.Context, out Catalog, capabilities *capability.Registry) []CatalogGroup {
	groups := []CatalogGroup{}
	seen := map[string]bool{}
	for _, n := range out.NodeTypes {
		if n.Category == "" || seen["category:"+n.Category] {
			continue
		}
		seen["category:"+n.Category] = true
		groups = append(groups, CatalogGroup{ID: n.Category, Kind: "category", Title: localized(ctx, "workflow.category."+n.Category, n.Category)})
	}
	for _, item := range out.Actions {
		if item.Capability == "" || seen["capability:"+item.Capability] {
			continue
		}
		seen["capability:"+item.Capability] = true
		group := CatalogGroup{ID: item.Capability, Kind: "capability", Title: item.Capability, Icon: fallbackGroupIcon}
		if c, ok := capabilities.Get(item.Capability); ok {
			if title := localized(ctx, c.NameKey, c.Name); title != "" {
				group.Title = title
			}
			if c.Icon != "" {
				group.Icon = c.Icon
			}
		}
		groups = append(groups, group)
	}
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].Kind != groups[j].Kind {
			return groups[i].Kind == "category"
		}
		if groups[i].Kind == "category" {
			if ri, rj := categoryRank(groups[i].ID), categoryRank(groups[j].ID); ri != rj {
				return ri < rj
			}
		}
		return groups[i].ID < groups[j].ID
	})
	return groups
}

func categoryRank(id string) int {
	switch id {
	case "trigger":
		return 0
	case "control":
		return 1
	case "action":
		return 2
	}
	return 3
}
