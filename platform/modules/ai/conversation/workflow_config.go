package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	agentpkg "github.com/yzxingtu2026/ainp/platform/modules/ai/agent"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/tooling"
)

var errWorkflowModel = errors.New("model_alias：请选择已启用、有权使用且支持流式文本的语言模型")
var errWorkflowTool = errors.New("tools：工具不可用、无权限、需要确认或不支持后台执行")

func (s *AgentRuntimeService) workflowModelsForActor(ctx context.Context) ([]aimodelruntime.ChatModelOption, error) {
	catalog, ok := s.workflowModels.(interface {
		WorkflowChatModels(context.Context) ([]aimodelruntime.ChatModelOption, error)
	})
	if !ok || !auth.MustFromContext(ctx).HasPermission(aimodelruntime.AliasPermission) {
		return []aimodelruntime.ChatModelOption{}, nil
	}
	return catalog.WorkflowChatModels(ctx)
}

func (s *AgentRuntimeService) SetWorkflowKnowledge(resolver workflow.KnowledgeResolver) {
	s.workflowKnowledge = resolver
}

func (s *AgentRuntimeService) WorkflowAgentCatalog(ctx context.Context) (workflow.AgentCatalog, error) {
	out := workflow.AgentCatalog{Tools: []workflow.AgentTool{}}
	ac, err := runActor(ctx)
	if err != nil {
		return out, err
	}
	out.Models, err = s.workflowModelsForActor(ctx)
	if err != nil {
		return out, err
	}
	out.Releases, err = agentpkg.VisibleWorkflowReleases(ctx, s.db.WithContext(ctx), ac.PrincipalID)
	if err != nil {
		return out, err
	}
	if s.workflowKnowledge != nil {
		out.Knowledge, err = s.workflowKnowledge.WorkflowKnowledge(ctx, "", nil)
		if err != nil {
			return out, err
		}
	}
	byAgent := map[string][]workflow.KnowledgeOption{}
	byAlias := map[string]int{}
	for i := range out.Releases {
		release := &out.Releases[i]
		if _, ok := byAgent[release.AgentID]; !ok && s.workflowKnowledge != nil && len(out.Knowledge) > 0 {
			byAgent[release.AgentID], err = s.workflowKnowledge.WorkflowKnowledge(ctx, release.AgentID, nil)
			if err != nil {
				return out, err
			}
		}
		release.Knowledge = byAgent[release.AgentID]
		if _, ok := byAlias[release.ModelAlias]; !ok && s.workflowModels != nil {
			byAlias[release.ModelAlias] = 0
			if model, e := s.workflowModels.Resolve(ctx, release.ModelAlias, aimodelruntime.ChatRequirements()); e == nil {
				option, _ := aimodelruntime.ProjectChat(model)
				byAlias[release.ModelAlias] = option.MaxImages
			}
		}
		release.MaxImages = byAlias[release.ModelAlias]
	}
	if s.tools != nil {
		registry := s.tools.Registry()
		if err := registry.Refresh(ctx); err != nil {
			return out, err
		}
		for _, d := range registry.List() {
			var selection workflowAgentVersion
			title, err := s.addWorkflowTool(ctx, ac, &selection, d.ID)
			if err == nil {
				out.Tools = append(out.Tools, workflow.AgentTool{Key: d.ID, Title: title})
			}
		}
	}
	return out, nil
}

func (s *AgentRuntimeService) workflowCandidate(ctx context.Context, ac *auth.Context, d aitool.Definition) bool {
	registry := s.tools.Registry()
	if !registry.IsBindable(d.ID) || !workflowToolAllowed(d) || !d.VisibleToActor(ac) {
		return false
	}
	if meta, ok := registry.SlotMetadata(d.ID); ok && meta.ClientFulfillment {
		return false
	}
	projected, visible, err := registry.Project(ctx, aitool.RuntimeScope{TenantID: ac.TenantID, PrincipalID: ac.PrincipalID, PrincipalKind: string(ac.Principal.Kind), Realm: string(ac.Realm), ClientSurface: ac.ClientSurface, Audience: ac.Audience, SessionID: ac.SessionID, AuthVersion: ac.AuthVersion}, d)
	return err == nil && visible && workflowToolAllowed(projected) && projected.VisibleToActor(ac)
}

// Action choices only narrow the existing Contract's progressive discovery
// scope. They never become exact bindings or directly projected schemas.
func (s *AgentRuntimeService) addWorkflowTool(ctx context.Context, ac *auth.Context, spec *workflowAgentVersion, id string) (string, error) {
	registry := s.tools.Registry()
	d, ok := registry.Get(id)
	if !ok || !workflowToolAllowed(d) || !d.VisibleToActor(ac) || d.Source == aitool.SourceMeta {
		return "", errWorkflowTool
	}
	if d.Source == aitool.SourceAction {
		if s.contracts == nil || s.workflowActions == nil || slices.Contains(spec.actions, id) {
			return "", errWorkflowTool
		}
		contract, ok := s.contracts.Get("system.operations", "1.0.0")
		if !ok || !slices.Contains(contract.AllowedToolSources, string(d.Source)) || !slices.Contains(contract.AllowedToolCapabilities, d.Capability) {
			return "", errWorkflowTool
		}
		a, ok := s.workflowActions.Get(d.RuntimeRef)
		if !ok || !action.RunSafe(a.Meta) || !a.Meta.WorkflowCandidate() {
			return "", errWorkflowTool
		}
		if len(spec.actions) == 0 {
			group := registry.BindingGroup(tooling.ActionCallToolID)
			for _, member := range group {
				if !s.workflowCandidate(ctx, ac, member) {
					return "", errWorkflowTool
				}
				spec.tools = append(spec.tools, member.ID)
			}
			if !slices.Contains(spec.tools, tooling.ActionCallToolID) || !slices.Contains(spec.tools, "meta:tool.search") {
				return "", errWorkflowTool
			}
			spec.sources = []string{string(aitool.SourceAction)}
		}
		if !slices.Contains(spec.capabilities, d.Capability) {
			spec.capabilities = append(spec.capabilities, d.Capability)
		}
		spec.actions = append(spec.actions, id)
		return d.TitleForHuman, nil
	}
	group := registry.BindingGroup(id)
	if len(group) == 0 || group[0].ID != id {
		return "", errWorkflowTool
	}
	var titles []string
	for _, member := range group {
		if !s.workflowCandidate(ctx, ac, member) || slices.Contains(spec.tools, member.ID) {
			return "", errWorkflowTool
		}
		spec.tools = append(spec.tools, member.ID)
		titles = append(titles, member.TitleForHuman)
	}
	return strings.Join(titles, "、"), nil
}

func (s *AgentRuntimeService) ValidateWorkflowAgent(ctx context.Context, c workflow.AgentConfig) ([]string, error) {
	images := 0
	if c.Arguments != nil && c.Mapping["references"] == "" {
		for _, ref := range c.Arguments.References {
			if ref.MediaType == "image" {
				images++
			}
		}
	}
	spec, err := s.workflowSpec(ctx, c, "", images)
	if err != nil {
		return nil, err
	}
	return spec.tools, nil
}

func (s *AgentRuntimeService) workflowSpec(ctx context.Context, c workflow.AgentConfig, alias string, images int) (workflowAgentVersion, error) {
	var spec workflowAgentVersion
	ac, err := runActor(ctx)
	if err != nil || ac.Realm != auth.RealmTenant || s.workflowModels == nil {
		return spec, errWorkflowModel
	}
	if c.Mode == workflow.AgentCustom {
		if !ac.HasPermission(aimodelruntime.AliasPermission) {
			return spec, errWorkflowModel
		}
		spec.options = c.ChatOptions
		if len(c.Tools) > 0 || len(c.KnowledgeCodes) > 0 {
			if s.tools == nil || s.tools.Registry().Refresh(ctx) != nil {
				return spec, errWorkflowTool
			}
			for _, id := range c.Tools {
				if _, err := s.addWorkflowTool(ctx, ac, &spec, id); err != nil {
					return spec, err
				}
			}
		}
		if len(c.KnowledgeCodes) > 0 {
			registry := s.tools.Registry()
			for _, id := range registry.DirectSlotIDs() {
				def, ok := registry.Get(id)
				if ok && s.workflowKnowledgeSlot(def.ID) && workflowToolAllowed(def) && def.VisibleToActor(ac) && registry.AllowsPersistedBinding(def.ID) {
					spec.tools = append(spec.tools, def.ID)
				}
			}
			if !slices.ContainsFunc(spec.tools, s.workflowKnowledgeSlot) {
				return spec, errWorkflowTool
			}
			if err := s.checkWorkflowKnowledge(ctx, c, ""); err != nil {
				return spec, err
			}
		}
		if alias == "" && c.DynamicAlias() {
			candidates, err := s.workflowModelsForActor(ctx)
			if err != nil || len(candidates) == 0 {
				return spec, errWorkflowModel
			}
			for _, model := range candidates {
				if images > model.MaxImages {
					err = errWorkflowVision
					continue
				}
				err = checkWorkflowModel(ctx, model, c.ChatOptions, len(spec.tools) > 0)
				if err == nil {
					return spec, nil
				}
			}
			return spec, err
		}
		if alias == "" && c.Arguments != nil {
			alias = c.Arguments.ModelAlias
		}
		if alias == "" || strings.TrimSpace(alias) != alias {
			return spec, errWorkflowModel
		}
		spec.version.ModelAlias = alias
	} else {
		spec, err = s.workflowVersion(ctx, c)
		if err != nil {
			return spec, err
		}
		if len(spec.version.GenerationConfig) > 0 && json.Unmarshal(spec.version.GenerationConfig, &spec.options) != nil {
			return spec, errors.New("智能体发布版本的模型参数无效")
		}
	}
	requirements := aimodelruntime.ChatRequirements()
	requirements.Features = append(requirements.Features, spec.features...)
	resolved, err := s.workflowModels.Resolve(ctx, spec.version.ModelAlias, requirements)
	if err != nil {
		return spec, errWorkflowModel
	}
	model, err := aimodelruntime.ProjectChat(resolved)
	if err != nil {
		return spec, err
	}
	if images > model.MaxImages {
		return spec, errWorkflowVision
	}
	if images > 0 && !slices.Contains(requirements.Features, aimodel.FeatureVision) {
		requirements.Features = append(requirements.Features, aimodel.FeatureVision)
	}
	model.Alias = spec.version.ModelAlias
	if err = checkWorkflowModel(ctx, model, spec.options, spec.withTools()); err != nil {
		return spec, err
	}
	spec.target = aimodelruntime.NewChatTarget(resolved)
	limits := resolved.Limits
	if spec.options.MaxOutputTokens != nil {
		limits.MaxOutputTokens = *spec.options.MaxOutputTokens
	}
	spec.budget, err = aimodel.ResolveContextBudget(limits)
	if err != nil {
		return spec, errWorkflowModel
	}
	spec.features = requirements.Features
	if spec.withTools() && !slices.Contains(spec.features, aimodel.FeatureToolCalling) {
		spec.features = append(spec.features, aimodel.FeatureToolCalling)
	}
	if spec.options.ReasoningEffort != "" {
		spec.features = append(spec.features, aimodel.FeatureReasoning)
	}
	return spec, nil
}

func (spec workflowAgentVersion) withTools() bool {
	return len(spec.tools) > 0 || len(spec.sources) > 0
}

// ChatModelOption.Check emits only local parameter errors. Convert that closed
// contract to the same safe model/parameter diagnostics as generation nodes.
func checkWorkflowModel(ctx context.Context, model aimodelruntime.ChatModelOption, options aimodelruntime.ChatOptions, tools bool) error {
	err := model.Check(options, tools)
	if err == nil {
		return nil
	}
	parameter, _, _ := strings.Cut(err.Error(), "：")
	category := aimodelruntime.ErrorInvalidRequest
	_, effortSupported := model.Efforts[options.ReasoningEffort]
	if parameter == "tools" || parameter == "reasoning_effort" && !effortSupported {
		category = aimodelruntime.ErrorCapabilityNotSupported
	}
	return aimodelruntime.NewMediaFailure(ctx, &aimodelruntime.RuntimeError{Category: category, Stage: "request", Parameter: parameter}, model.Alias, auth.MustFromContext(ctx).TraceID)
}
