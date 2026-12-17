package studio

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow/httpnode"
)

type HTTPTestRequest struct {
	Config  json.RawMessage            `json:"config" validate:"required" title:"编辑态节点配置"`
	Input   json.RawMessage            `json:"input,omitempty" validate:"omitempty" title:"示例工作流输入"`
	Parents map[string]json.RawMessage `json:"parents,omitempty" validate:"omitempty" title:"示例上游节点输出"`
}

func (s *Service) httpActions() []action.Action {
	preview := management[httpnode.Result]("http_test", "发送测试请求", "external", s.httpTest)
	preview.Meta.Permission = "workflow.update"
	preview.Meta.AI.Risk = "high"
	create := management[CredentialInfo]("credential_create", "创建 HTTP 凭据", "write", s.createCredential)
	create.Meta.AI.ExclusionReason = action.AIExcludeSensitiveCredential
	create.Meta.AI.Risk = "high"
	return []action.Action{preview, create,
		management[pagination.Result[CredentialInfo]]("credential_list", "HTTP 凭据列表", "read", s.listCredentials),
		management[CredentialName]("credential_delete", "删除 HTTP 凭据", "destructive", s.deleteCredential)}
}

func (s *Service) httpTest(ctx context.Context, in HTTPTestRequest) (any, error) {
	var config map[string]any
	decoder := json.NewDecoder(bytes.NewReader(in.Config))
	decoder.UseNumber()
	if err := decoder.Decode(&config); err != nil {
		return nil, errs.Validation("HTTP 配置必须是对象")
	}
	if err := s.nodes.ValidateConfig("http", config); err != nil {
		return nil, errs.Validation(err.Error())
	}
	parents := workflow.Outputs{}
	for k, v := range in.Parents {
		parents[k] = string(v)
	}
	c, err := workflow.HTTPConfig(config, in.Input, parents)
	if err != nil {
		return nil, errs.Validation(err.Error())
	}
	if err := workflow.PrepareHTTPMedia(config, &c, nil); err != nil {
		return nil, errs.Validation(err.Error())
	}
	c.Retries = 0 // The editor sends one test request even when the published node retries.
	return s.sendHTTP(ctx, c)
}
func (s *Service) sendHTTP(ctx context.Context, c httpnode.Config) (httpnode.Result, error) {
	cred, err := s.resolveCredential(ctx, c.CredentialName)
	if err != nil {
		return httpnode.Result{}, err
	}
	result, err := httpnode.Execute(ctx, c, cred)
	if errors.Is(err, httpnode.ErrInternalAddress) {
		return result, errs.ValidationKey("workflow.http_private_address", err.Error())
	}
	if err != nil {
		return result, errs.ValidationKey("workflow.http_failed", err.Error(), errs.FieldError{Field: "config", Message: err.Error()})
	}
	return result, nil
}
func (x *nodeRunner) http(ctx context.Context, n workflow.Node, parents workflow.Outputs, bindings *workflow.NodeBindings) (json.RawMessage, error) {
	ac, err := x.service.triggerActor(ctx, x.run)
	if err != nil {
		return nil, errs.Validation("触发者身份或授权已失效")
	}
	ac.Permissions = nil
	ac.Roles = nil
	ac.ActionScope = []string{}
	c, err := bindings.HTTPConfig(n.Config, x.run.InputJSON, parents, workflow.CurrentItem(ctx))
	if err != nil {
		return nil, err
	}
	if x.run.AgentRunID != "" && x.run.ToolInvocationID != "" {
		c.Retries = 0
	}
	if err := workflow.PrepareHTTPMedia(n.Config, &c, func(ref workflow.MediaRef) (string, error) {
		owner, actor, err := x.aiPrincipals(ctx)
		if err != nil {
			return "", err
		}
		actual, err := workflow.AuthorizedMedia(ctx, x.service.app.WorkflowAttachments, owner, actor, ref.AttachmentID)
		if err != nil || ref.Revision != "" && ref.Revision != actual.Revision {
			return "", errors.New("媒体无权访问或版本已失效")
		}
		view, err := x.service.download(auth.WithContext(ctx, actor), actual.AttachmentID, actual.Revision)
		if err != nil {
			return "", errors.New("媒体交付不可用")
		}
		return view.URL, nil
	}); err != nil {
		return nil, err
	}
	result, err := x.service.sendHTTP(auth.WithContext(ctx, ac), c)
	if err != nil {
		return nil, err
	}
	return json.Marshal(result)
}
