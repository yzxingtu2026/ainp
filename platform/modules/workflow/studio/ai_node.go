package studio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"gorm.io/gorm"
)

func (s *Service) validateAINode(ctx context.Context, n workflow.Node) error {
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
		return fmt.Errorf("节点 %s：需要设置或映射 %s", n.ID, key)
	}
	switch n.Type {
	case "agent":
		if s.app.WorkflowAgent == nil {
			return errors.New("智能体服务不可用")
		}
		code, _ := n.Config["agent_code"].(string)
		return s.app.WorkflowAgent.ValidateWorkflowAgent(ctx, code, configInt(n, "agent_version", 0))
	case "image.generate", "video.generate":
		if s.app.WorkflowMedia == nil {
			return errors.New("媒体生成服务不可用")
		}
		if n.Config["waive_confirmation"] != true {
			return errors.New("请显式授权工作流执行付费生成")
		}
		if err := s.app.WorkflowMedia.Validate(ctx, n); err != nil {
			return fmt.Errorf("节点 %s：%w", n.ID, err)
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

func (x *nodeRunner) pinMedia(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	var owner, actor *auth.Context
	return workflow.PinMediaArguments(ctx, args, func(ctx context.Context, id string) (workflow.MediaRef, error) {
		if owner == nil {
			var err error
			owner, actor, err = x.aiPrincipals(ctx)
			if err != nil {
				return workflow.MediaRef{}, err
			}
		}
		return workflow.AuthorizedMedia(ctx, x.service.app.WorkflowAttachments, owner, actor, id)
	})
}

func (x *nodeRunner) aiActor(ctx context.Context, n workflow.Node, row WorkflowNodeRun) (context.Context, error) {
	ownerActor, actor, err := x.aiPrincipals(ctx)
	if err != nil {
		return ctx, err
	}
	if err := x.service.validateAINode(auth.WithContext(ctx, ownerActor), n); err != nil {
		return ctx, err
	}
	if !actor.HasPermission("*") {
		actor.Permissions = slices.DeleteFunc(slices.Clone(actor.Permissions), func(p string) bool { return !ownerActor.HasPermission(p) })
	} else {
		actor.Permissions = slices.Clone(ownerActor.Permissions)
	}
	actor.Roles = nil
	actor.ActionScope = []string{}
	actor.WorkflowNodeRunID = row.ID
	actor.OnBehalfOf = ownerActor.PrincipalID
	actor.AgentRunID = ""
	return auth.WithContext(ctx, actor), nil
}

func (x *nodeRunner) aiNode(ctx context.Context, n workflow.Node, row WorkflowNodeRun, resumed bool) (json.RawMessage, error) {
	if resumed {
		if n.Type == "agent" && len(row.OutputJSON) > 0 && string(row.OutputJSON) != "null" && string(row.OutputJSON) != "{}" {
			return row.OutputJSON, nil
		}
		if n.Type == "agent" && x.service.app.WorkflowAgent != nil {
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
		out, err := x.service.app.WorkflowMedia.Generate(ctx, n.Type, row.InputJSON)
		if err != nil {
			return nil, err
		}
		return json.Marshal(out)
	}
	var input struct {
		Message string `json:"message"`
	}
	if err = json.Unmarshal(row.InputJSON, &input); err != nil {
		return nil, errors.New("模型节点输入格式无效")
	}
	if strings.TrimSpace(input.Message) == "" {
		return nil, errors.New("智能体节点缺少输入消息")
	}
	if template, _ := n.Config["message_template"].(string); template != "" {
		input.Message = strings.ReplaceAll(template, "{{message}}", input.Message)
	}
	seconds := configInt(n, "timeout_seconds", 120)
	if seconds < 1 || seconds > 600 {
		return nil, errors.New("智能体超时设置无效")
	}
	ctx, cancel := context.WithDeadline(ctx, row.StartedAt.Add(time.Duration(seconds)*time.Second))
	defer cancel()
	code, _ := n.Config["agent_code"].(string)
	out, err := x.service.app.WorkflowAgent.RunWorkflowAgent(ctx, code, configInt(n, "agent_version", 0), input.Message, func(tx *gorm.DB, out workflow.AgentOutput) error {
		encoded, err := json.Marshal(out)
		if err != nil {
			return err
		}
		if x.mediaGraph {
			if err := workflow.CheckMediaSnapshot(encoded); err != nil {
				return err
			}
		}
		current := tx.Model(&WorkflowRun{}).Select("id").Where("id=? AND worker_attempt=? AND status=?", x.run.ID, x.run.WorkerAttempt, Running)
		result := tx.Model(&WorkflowNodeRun{}).Where("id=? AND run_id IN (?) AND status=?", row.ID, current, Running).Update("output_json", json.RawMessage(encoded))
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("工作流节点已结束")
		}
		return nil
	})
	if err != nil {
		if out.AgentRunID != "" {
			return nil, fmt.Errorf("%s（智能体运行 %s）", err, out.AgentRunID)
		}
		return nil, err
	}
	return json.Marshal(out)
}
