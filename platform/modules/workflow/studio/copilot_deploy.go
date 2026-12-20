package studio

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type SetEnabledRequest struct {
	RevisionRequest
	Enabled *bool `json:"enabled" validate:"required" title:"目标启用状态"`
}

type DeploymentBinding struct {
	Action  string `json:"action" title:"事件来源动作"`
	Enabled bool   `json:"enabled" title:"绑定开关"`
	Active  bool   `json:"active" title:"工作流可接收此事件"`
}
type DeploymentResult struct {
	Code             string              `json:"code" title:"工作流编码"`
	Revision         int64               `json:"revision" title:"当前修订号"`
	PublishedVersion int64               `json:"published_version" title:"线上版本号（0 表示未发布）"`
	Enabled          bool                `json:"enabled" title:"工作流开关"`
	Bindings         []DeploymentBinding `json:"bindings" title:"实际动作事件绑定"`
	EditPath         string              `json:"edit_path" title:"编辑入口"`
}

func (s *Service) publishAction() action.Action {
	a := copilotWrite(management[DeploymentResult]("publish", "发布工作流", "write", func(ctx context.Context, req RevisionRequest) (any, error) {
		ac := auth.MustFromContext(ctx)
		if ac.ToolInvocationID == "" && ac.AgentRunID == "" && ac.Client != "agent" {
			return s.Publish(ctx, req)
		}
		return s.deploy(ctx, req, nil)
	}), "用户明确要求发布时，取 workflow.inspect 的 code、revision 并预检草稿。核对线上替换和事件绑定后逐次确认；停用的流程发布后仍须另行启用。", "返回实际线上版本、修订号、开关、绑定和编辑入口")
	a.Meta.AI.Risk = "high"
	a.Meta.AI.AlwaysConfirm = true
	return a
}
func (s *Service) setEnabledAction() action.Action {
	a := copilotWrite(management[DeploymentResult]("set_enabled", "启停已发布工作流", "write", func(ctx context.Context, req SetEnabledRequest) (any, error) {
		return s.deploy(ctx, req.RevisionRequest, req.Enabled)
	}), "用户要求启用或停用时，取 workflow.inspect 的 code、revision 和用户指定的 enabled。只切换已发布版本的运行开关，确认卡列出事件接收影响。", "返回实际线上版本、修订号、开关、绑定和编辑入口")
	a.Meta.Permission = "workflow.update"
	a.Meta.AdditionalPermissions = []string{"workflow.get"}
	a.Meta.HTTP = nil
	a.Meta.Idempotency.Mode = "required"
	a.Meta.AI.Risk = "high"
	a.Meta.AI.AlwaysConfirm = true
	return a
}

func deployAction(enabled *bool) string {
	if enabled == nil {
		return "workflow.publish"
	}
	return "workflow.set_enabled"
}

func deploymentBindings(tx tenant.TenantDatabase, id string) ([]WorkflowTrigger, error) {
	repo, err := tenant.NewTenantRepository[WorkflowTrigger](tx)
	if err != nil {
		return nil, err
	}
	return repo.Order("created_at ASC, id ASC").Find("workflow_id = ? AND kind = ?", id, actionEvent)
}

func bindingStates(rows []WorkflowTrigger, enabled bool) []DeploymentBinding {
	out := make([]DeploymentBinding, 0, len(rows))
	for _, b := range rows {
		out = append(out, DeploymentBinding{b.ActionID, b.Enabled, enabled && b.Enabled})
	}
	return out
}

type deploymentPlan struct {
	target       WorkflowVersion
	online       WorkflowVersion
	edit         WorkflowVersion
	bindings     []WorkflowTrigger
	afterEnabled bool
	event        *workflow.ActionEventConfig
	test         string
	effects      graphImpact
	hash         string
}

func (s *Service) authorizeDeployment(ctx context.Context, enabled *bool) error {
	ac := auth.MustFromContext(ctx)
	act, ok := s.app.Actions.Get(deployAction(enabled))
	if !ok || !action.AllowsActor(ac, act.Meta, act.ID) || !ac.HasPermission("workflow.get") {
		return errs.NewKey(errs.CodeForbidden, "common.forbidden", "无权查看或变更该工作流")
	}
	return nil
}

func (s *Service) planDeployment(ctx context.Context, tx tenant.TenantDatabase, w Workflow, req RevisionRequest, enabled *bool) (deploymentPlan, error) {
	var p deploymentPlan
	ac := auth.MustFromContext(ctx)
	if err := s.authorizeDeployment(ctx, enabled); err != nil {
		return p, err
	}
	p.afterEnabled = w.Enabled
	var err error
	p.edit, err = latest(tx, w.ID)
	if err != nil {
		return p, err
	}
	if w.PublishedVersionID != nil {
		versions, err := tenant.NewTenantRepository[WorkflowVersion](tx)
		if err != nil {
			return p, err
		}
		p.online, err = versions.First("id = ? AND workflow_id = ? AND status = ?", *w.PublishedVersionID, w.ID, Published)
		if err != nil {
			return p, err
		}
	}
	p.target = p.edit
	if enabled == nil {
		if p.target.Status != Draft {
			return p, errs.NewKey(errs.CodeConflict, "workflow.no_draft", "没有可发布的草稿")
		}
	} else {
		p.afterEnabled = *enabled
		p.target = p.online
		if *enabled && p.online.ID == "" {
			return p, errs.NewKey(errs.CodeConflict, "workflow.deploy.unpublished", "请先发布工作流")
		}
	}
	p.bindings, err = deploymentBindings(tx, w.ID)
	if err != nil {
		return p, err
	}
	// Evaluate the graph that will actually go live. Stopping remains available
	// if a connector or an execution permission has since been revoked.
	if enabled == nil || *enabled {
		if _, err := s.preflight(ctx, tx, w, p.target.GraphJSON, "publish", enabled == nil); err != nil {
			return p, errs.ValidationKey("workflow.deploy.preflight_failed", "目标图未通过准入校验，请重新检查版本和权限")
		}
	}
	for _, n := range p.target.GraphJSON.Nodes {
		if n.Type == "trigger.action_event" {
			raw, err := json.Marshal(n.Config)
			if err != nil {
				return p, err
			}
			var cfg workflow.ActionEventConfig
			if err = json.Unmarshal(raw, &cfg); err != nil {
				return p, err
			}
			p.event = &cfg
		}
	}
	if len(p.bindings) > 0 || p.event != nil {
		if !ac.HasPermission("workflow.trigger_list") {
			return p, errs.NewKey(errs.CodeForbidden, "common.forbidden", "无权核对事件绑定")
		}
	}
	activeEvents := enabled == nil && p.event != nil || enabled != nil && slices.ContainsFunc(p.bindings, func(b WorkflowTrigger) bool { return b.Enabled })
	if p.afterEnabled && activeEvents {
		owner, err := s.eventOwner(ctx, &WorkflowRun{TriggeredBy: w.OwnerID, ClientSurface: auth.TenantConsoleSurface, Audience: auth.TenantAudience})
		if err != nil {
			return p, err
		}
		run, _ := s.app.Actions.Get("workflow.run")
		if !action.AllowsActor(owner, run.Meta, run.ID) {
			return p, errs.NewKey(errs.CodeForbidden, "common.forbidden", "创建者无权运行此工作流")
		}
		if enabled != nil {
			for _, b := range p.bindings {
				if b.Enabled {
					if err := s.validateBinding(ctx, b.Config); err != nil {
						return p, err
					}
					if err := s.validateBinding(auth.WithContext(ctx, eventSourceAccount(owner)), b.Config); err != nil {
						return p, err
					}
				}
			}
		}
	}
	p.effects, err = s.deploymentGraphImpact(tx, p.online.GraphJSON, p.target.GraphJSON, enabled == nil, p.afterEnabled || enabled == nil)
	if err != nil {
		return p, err
	}
	p.test, err = deploymentTest(ctx, tx, w.ID, p.target.ID, req.Revision)
	if err != nil {
		return p, err
	}
	raw, err := json.Marshal([]any{ac.TenantID, ac.PrincipalID, w.ID, w.OwnerID, req.Code, req.Revision, deployAction(enabled), enabled, w.Enabled, p.online.ID, p.edit.ID, p.target.ID, p.target.GraphJSON, p.bindings, p.effects, p.test})
	if err != nil {
		return p, err
	}
	p.hash = fmt.Sprintf("%x", sha256.Sum256(raw))
	return p, nil
}

func (s *Service) deploy(ctx context.Context, req RevisionRequest, enabled *bool) (any, error) {
	if err := s.authorizeDeployment(ctx, enabled); err != nil {
		return nil, err
	}
	fields := map[string]any{}
	if enabled != nil {
		fields["enabled"] = *enabled
	}
	var result DeploymentResult
	_, err := s.change(ctx, req, fields, func(tx tenant.TenantDatabase, w Workflow, links *gorm.DB) error {
		p, err := s.planDeployment(ctx, tx, w, req, enabled)
		if err != nil {
			return err
		}
		if !aitool.MatchesApprovedImpact(ctx, "action:"+deployAction(enabled), p.hash) {
			return errs.WithSafeDetails(errs.NewKey(errs.CodeConflict, "workflow.deploy.confirm_again", "确认已失效，请重新核对线上版本与事件影响"), errs.SafeDetails{RefreshAction: "workflow.inspect", RefreshRecommended: true})
		}
		if enabled == nil {
			if err = s.publishVersion(ctx, tx, links, w, p.target); err != nil {
				return err
			}
		}
		bindings, err := deploymentBindings(tx, w.ID)
		if err != nil {
			return err
		}
		result = DeploymentResult{req.Code, w.Revision, p.target.Number, p.afterEnabled, bindingStates(bindings, p.afterEnabled && p.target.ID != ""), editorPath(req.Code)}
		return nil
	})
	if err != nil {
		return nil, err
	}
	auth.MustFromContext(ctx).AuditSummary = fmt.Sprintf("revision=%d published_version=%d enabled=%t bindings=%d", result.Revision, result.PublishedVersion, result.Enabled, len(result.Bindings))
	return result, nil
}

func deploymentTest(ctx context.Context, tx tenant.TenantDatabase, id, version string, revision int64) (string, error) {
	if version == "" || !auth.MustFromContext(ctx).HasPermission("workflow.run_list") {
		return "unknown", nil
	}
	runs, err := tenant.NewTenantRepository[WorkflowRun](tx)
	if err != nil {
		return "", err
	}
	runs = runs.Where("workflow_id = ? AND version_id = ? AND trigger_source = ?", id, version, DraftDebug)
	r, err := runs.Clauses(clause.Select{Columns: []clause.Column{{Name: "status"}}}).Order("started_at DESC, id DESC").First("draft_revision = ?", revision)
	if tenant.IsNotFound(err) {
		legacy, err := runs.Exists("draft_revision IS NULL")
		if legacy {
			return "unknown", err
		}
		return "untested", err
	}
	if err != nil {
		return "", err
	}
	switch r.Status {
	case Succeeded:
		return "succeeded", nil
	case Failed:
		return "failed", nil
	}
	return "unknown", nil
}
