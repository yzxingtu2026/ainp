package studio

import (
	"context"
	"net/url"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

type mediaRequest struct {
	AttachmentID string `json:"attachment_id" validate:"required,uuid" title:"附件标识"`
	Revision     string `json:"revision,omitempty" validate:"omitempty,len=64,hexadecimal" title:"附件版本（旧记录可省略）"`
}

func mediaResolveAction(s *Service) action.Action {
	a := management[workflow.MediaDelivery]("media_resolve", "获取媒体原文件", "read", s.resolveMedia)
	audit := true
	a.Meta.Audit = &audit
	a.Meta.Permission = "workflow.run_get"
	a.Meta.AI.Risk = "high"
	a.Meta.AI.ExclusionReason = action.AIExcludeSensitiveCredential
	return a
}

func (s *Service) resolveMedia(ctx context.Context, req mediaRequest) (any, error) {
	ac := auth.MustFromContext(ctx)
	if ac.WorkflowRunID != "" || ac.AgentRunID != "" || ac.ToolInvocationID != "" {
		return nil, errs.NewKey(errs.CodeForbidden, "common.forbidden", "禁止将交付地址写入运行记录")
	}
	d, err := s.download(ctx, req.AttachmentID, req.Revision)
	if err != nil {
		return nil, err
	}
	source, _ := s.app.WorkflowMedia.(workflow.OriginalURLProvider)
	d.ResolveOriginal(ctx, source)
	return d, nil
}

func (s *Service) download(ctx context.Context, id, revision string) (workflow.MediaDelivery, error) {
	unavailable := errs.NewKey(errs.CodeNotFound, "attachment.not_found", "附件不可用")
	if s.app.WorkflowDownload == nil {
		return workflow.MediaDelivery{}, unavailable
	}
	d, err := s.app.WorkflowDownload(ctx, id, revision)
	if err != nil || d.AttachmentID != id || d.Revision == "" || revision != "" && d.Revision != revision {
		return workflow.MediaDelivery{}, unavailable
	}
	// Use the configured canonical API origin only. No request Host, graph
	// field or model result can select where transfer credentials are sent.
	if s.app.Config != nil && strings.HasPrefix(d.URL, "/") {
		base, err := url.Parse(s.app.Config.MCP.BaseURL)
		if err == nil && base.Scheme == "https" && base.Hostname() != "" && base.User == nil {
			d.URL = "https://" + base.Host + d.URL
		}
	}
	return d, nil
}
