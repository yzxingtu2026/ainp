package studio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"gorm.io/gorm"
)

func (s *Service) validateAINode(ctx context.Context, n workflow.Node, freeze bool) error {
	key := "prompt"
	switch n.Type {
	case "agent":
		key = "message"
	case "image.generate", "video.generate":
	default:
		return nil
	}
	args, _ := n.Config["arguments"].(map[string]any)
	mapping, _ := n.Config["mapping"].(map[string]any)
	literal, _ := args[key].(string)
	path, _ := mapping[key].(string)
	if strings.TrimSpace(literal) == "" && path == "" {
		failure := admissionCheck(ctx, "arguments", "required_argument", nil, key)
		failure.field = "config.arguments." + key
		return failure
	}
	switch n.Type {
	case "agent":
		if s.app.WorkflowAgent == nil {
			return admissionCheck(ctx, "model_configuration", "agent_configuration", nil)
		}
		c, err := workflow.ReadAgent(n)
		if err != nil {
			return err
		}
		// Only the server may snapshot reference bindings. A re-publish or
		// debug run of a copied graph recomputes them from the selected release.
		if freeze {
			c.ReferenceTools = nil
		}
		tools, err := s.app.WorkflowAgent.ValidateWorkflowAgent(ctx, c)
		if err != nil {
			if c.Mode == workflow.AgentCustom && !auth.MustFromContext(ctx).HasPermission(aimodelruntime.AliasPermission) {
				return admissionCheck(ctx, "permission", "action_permission", err, aimodelruntime.AliasPermission)
			}
			return admissionCheck(ctx, "model_configuration", "agent_configuration", err)
		}
		if freeze && c.Mode != workflow.AgentCustom {
			frozen := make([]any, len(tools))
			for i, id := range tools {
				frozen[i] = id
			}
			n.Config["reference_tools"] = frozen
		}
	case "image.generate", "video.generate":
		if s.app.WorkflowMedia == nil {
			return admissionCheck(ctx, "model_configuration", "media_configuration", nil)
		}
		if n.Config["waive_confirmation"] != true {
			failure := admissionCheck(ctx, "policy", "paid_authorization", nil)
			failure.field = "config.waive_confirmation"
			return failure
		}
		if err := s.app.WorkflowMedia.Validate(ctx, n); err != nil {
			if (args["model_alias"] != nil || mapping["model_alias"] != nil) && !auth.MustFromContext(ctx).HasPermission(aimodelruntime.AliasPermission) {
				return admissionCheck(ctx, "permission", "action_permission", err, aimodelruntime.AliasPermission)
			}
			var failure *aimodelruntime.MediaFailure
			if errors.As(err, &failure) {
				return err
			}
			return admissionCheck(ctx, "model_configuration", "media_configuration", err)
		}
	}
	return nil
}

func (x *nodeRunner) aiPrincipals(ctx context.Context) (*auth.Context, *auth.Context, error) {
	var w Workflow
	if err := x.service.db.WithContext(ctx).First(&w, "id=?", x.run.WorkflowID).Error; err != nil {
		return nil, nil, errors.New("工作流不可用")
	}
	owner, err := x.service.currentOwner(ctx, w.OwnerID)
	if err != nil || (x.run.OwnerAuthVersion != 0 && owner.AuthVersion != x.run.OwnerAuthVersion) {
		return nil, nil, errors.New("工作流创建者授权已失效")
	}
	actor, err := x.service.triggerActor(ctx, x.run)
	if err != nil {
		return nil, nil, errors.New("触发者授权已失效")
	}
	ownerActor := &auth.Context{
		Authenticated: true, Realm: auth.RealmTenant, TenantID: owner.TenantID,
		Principal: owner.Principal, PrincipalID: w.OwnerID, Permissions: owner.Permissions, Roles: owner.Roles,
		OrgID: owner.OrgID, DeptID: owner.DeptID, AuthVersion: owner.AuthVersion,
		ClientSurface: auth.TenantConsoleSurface, Client: "workflow", WorkflowRunID: x.run.ID,
	}
	return ownerActor, actor, nil
}

func (x *nodeRunner) pinMedia(ctx context.Context, n workflow.Node, args json.RawMessage) (json.RawMessage, error) {
	var owner, actor *auth.Context
	pin := workflow.PinMediaArguments
	if n.Type == "agent" {
		pin = workflow.PinAgentArguments
	}
	return pin(ctx, args, func(ctx context.Context, id string) (workflow.MediaRef, error) {
		if owner == nil {
			var err error
			owner, actor, err = x.aiPrincipals(ctx)
			if err != nil {
				return workflow.MediaRef{}, err
			}
		}
		if n.Type == "agent" {
			info, err := workflow.AuthorizedMediaInfo(ctx, x.service.app.WorkflowInputAttachments, owner, actor, id)
			if err != nil || info.Size <= 0 {
				return workflow.MediaRef{}, auth.ErrAuthorizationInvalid
			}
			if info.Size > 10<<20 {
				return workflow.MediaRef{}, workflow.ErrAgentAttachmentSize
			}
			return info.MediaRef, nil
		}
		return workflow.AuthorizedMedia(ctx, x.service.app.WorkflowAttachments, owner, actor, id)
	})
}

func (x *nodeRunner) aiActor(ctx context.Context, n workflow.Node, row WorkflowNodeRun) (context.Context, error) {
	ownerActor, actor, err := x.aiPrincipals(ctx)
	if err != nil {
		return ctx, err
	}
	if err := x.service.validateAINode(auth.WithContext(ctx, ownerActor), n, false); err != nil {
		return ctx, err
	}
	return auth.WithContext(ctx, intersectActor(ownerActor, actor, row.ID)), nil
}

func intersectActor(ownerActor, actor *auth.Context, nodeID string) *auth.Context {
	if !actor.HasPermission("*") {
		actor.Permissions = slices.DeleteFunc(slices.Clone(actor.Permissions), func(p string) bool { return !ownerActor.HasPermission(p) })
	} else {
		actor.Permissions = slices.Clone(ownerActor.Permissions)
	}
	actor.Roles = nil
	actor.ActionScope = []string{}
	actor.WorkflowNodeRunID = nodeID
	actor.OnBehalfOf = ownerActor.PrincipalID
	actor.AgentRunID = ""
	return actor
}

func (x *nodeRunner) aiNode(ctx context.Context, n workflow.Node, row WorkflowNodeRun, resumed bool) (json.RawMessage, error) {
	if resumed && n.Type == "agent" {
		if len(row.OutputJSON) > 0 && string(row.OutputJSON) != "null" && string(row.OutputJSON) != "{}" {
			return row.OutputJSON, nil
		}
		if x.service.app.WorkflowAgent != nil {
			ac := *auth.MustFromContext(ctx)
			ac.WorkflowRunID, ac.WorkflowNodeRunID = x.run.ID, row.ID
			id, err := x.service.app.WorkflowAgent.InterruptWorkflowAgent(auth.WithContext(ctx, &ac))
			if err != nil {
				return nil, errors.New("无法收尾上次智能体运行")
			}
			if id != "" {
				return nil, fmt.Errorf("上次智能体运行已中断（%s）", id)
			}
		}
		return nil, errors.New("上次模型调用结果未知，请核对后重新运行")
	}
	ctx, err := x.aiActor(ctx, n, row)
	if err != nil {
		return nil, err
	}
	if n.Type != "agent" {
		req, err := workflow.NewMediaRequest(n, row.InputJSON)
		if err != nil {
			return nil, err
		}
		req.Resume = resumed
		if n.Type == "video.generate" {
			if row.VideoTask != nil && row.VideoTask.terminal() {
				return nil, errors.New(i18n.T(i18n.FromCtx(ctx), "workflow.video_check"))
			}
			req.ObserveVideo = func(ctx context.Context, event aimodelruntime.VideoTaskEvent) error {
				return x.writeVideo(ctx, row.ID, map[string]any{}, func(node *WorkflowNodeRun) error {
					return node.observe(event)
				})
			}
		}
		if n.Type == "image.generate" {
			if resumed && len(row.OutputJSON) > 0 {
				var checkpoint workflow.MediaOutput
				if json.Unmarshal(row.OutputJSON, &checkpoint) != nil {
					return nil, errors.New("图片结果清单无效")
				}
				req.ReturnedCount = checkpoint.ReturnedCount
			}
			req.RecordCount = func(count int) error {
				raw, err := json.Marshal(map[string]int{"returned_count": count})
				if err != nil {
					return err
				}
				return x.checkpointAI(x.service.db.WithContext(ctx), row.ID, raw)
			}
		}
		out, failure := x.service.app.WorkflowMedia.Generate(ctx, req)
		if failure != nil && out.Count == 0 {
			return nil, failure
		}
		raw, err := json.Marshal(out)
		if err != nil {
			return nil, err
		}
		return raw, failure
	}
	config, err := workflow.ReadAgent(n)
	if err != nil {
		return nil, err
	}
	request, err := config.Request(row.InputJSON)
	if err != nil {
		return nil, err
	}
	request.Refresh = func(ctx context.Context) (*auth.Context, error) {
		var current WorkflowRun
		if err := x.service.db.WithContext(ctx).Select("status", "worker_attempt").First(&current, "id=?", row.RunID).Error; err != nil {
			return nil, err
		}
		if current.Status == Cancelled {
			return nil, workflow.ErrRunCancelled
		}
		if current.Status != Running || current.WorkerAttempt != x.run.WorkerAttempt {
			return nil, errors.New("工作流运行状态已变化")
		}

		owner, actor, err := x.aiPrincipals(ctx)
		if err != nil {
			return nil, err
		}
		if len(config.KnowledgeCodes) > 0 {
			if _, err := x.service.app.WorkflowAgent.ValidateWorkflowAgent(auth.WithContext(ctx, owner), config); err != nil {
				return nil, err
			}
		}
		for _, ref := range request.References {
			actual, err := workflow.AuthorizedMediaInfo(ctx, x.service.app.WorkflowInputAttachments, owner, actor, ref.AttachmentID)
			if err != nil || actual.MediaRef != ref {
				return nil, workflow.ErrAgentReferences
			}
		}
		return intersectActor(owner, actor, row.ID), nil
	}
	ctx, cancel := config.Context(ctx, row.StartedAt)
	defer cancel()
	out, err := x.service.app.WorkflowAgent.RunWorkflowAgent(ctx, request, func(tx *gorm.DB, out workflow.AgentOutput) error {
		encoded, err := json.Marshal(out)
		if err != nil {
			return err
		}
		if x.mediaGraph {
			if err := workflow.CheckMediaSnapshot(encoded); err != nil {
				return err
			}
		}
		return x.checkpointAI(tx, row.ID, encoded)
	})
	if err != nil {
		if out.AgentRunID != "" {
			return nil, fmt.Errorf("%s（智能体运行 %s）", err, out.AgentRunID)
		}
		return nil, err
	}
	return json.Marshal(out)
}

func (x *nodeRunner) checkpointAI(tx *gorm.DB, nodeID string, encoded json.RawMessage) error {
	current := tx.Model(&WorkflowRun{}).Select("id").Where("id=? AND worker_attempt=? AND status=?", x.run.ID, x.run.WorkerAttempt, Running)
	result := tx.Model(&WorkflowNodeRun{}).Where("id=? AND run_id IN (?) AND status=?", nodeID, current, Running).Update("output_json", json.RawMessage(encoded))
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errors.New("工作流节点已结束")
	}
	return nil
}
