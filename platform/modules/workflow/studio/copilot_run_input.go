package studio

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

func (s *Service) historyUpstream(ctx context.Context, db tenant.TenantDatabase, w Workflow, v WorkflowVersion, debug *NodeDebugSnapshot) error {
	ac := auth.MustFromContext(ctx)
	if !ac.HasPermission("workflow.run_get") || !ac.HasPermission("workflow.node_run_list") {
		return errs.NewKey(errs.CodeForbidden, "common.forbidden", "无权读取节点运行历史")
	}
	runs, err := tenant.NewTenantRepository[WorkflowRun](db)
	if err != nil {
		return err
	}
	source, err := runs.First("id=? AND workflow_id=? AND triggered_by=?", debug.SourceRunID, w.ID, ac.PrincipalID)
	if err != nil {
		return translateDB(err)
	}
	if source.VersionID != v.ID || source.DraftRevision == nil || *source.DraftRevision != w.Revision || source.GraphSnapshot == nil {
		return errs.NewKey(errs.CodeConflict, "workflow.test.history", "历史运行与当前草稿修订不兼容")
	}
	parents := v.GraphJSON.Ancestors()[debug.NodeID]
	ids := make([]string, 0, len(parents))
	for id := range parents {
		ids = append(ids, id)
	}
	nodes, err := tenant.NewTenantRepository[WorkflowNodeRun](db)
	if err != nil {
		return err
	}
	rows, err := nodes.Where("run_id=? AND parent_run_id IS NULL AND status=? AND node_id IN ?", source.ID, Succeeded, ids).List(0, 101)
	if err != nil {
		return err
	}
	if len(rows) > 100 {
		return copilotInvalid()
	}
	for _, row := range rows {
		if _, explicit := debug.Upstream[row.NodeID]; !explicit {
			debug.Upstream[row.NodeID] = string(row.OutputJSON)
		}
	}
	return nil
}

// Resolve pinned identities using the attachment ACL. Conversation references
// additionally need provenance in the active ToolScope before entering a Run.
func (s *Service) resolveRunValue(ctx context.Context, raw json.RawMessage, conversation bool) (json.RawMessage, error) {
	if err := workflow.CheckMediaSnapshot(raw); err != nil {
		return nil, copilotInvalid()
	}
	var value any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	var walk func(any, int) error
	unavailable := func() error { return errs.NewKey(errs.CodeNotFound, "attachment.not_found", "附件不可用") }
	walk = func(v any, depth int) error {
		if depth > 32 {
			return copilotInvalid()
		}
		switch item := v.(type) {
		case map[string]any:
			if id, exists := item["attachment_id"]; exists {
				key, ok := id.(string)
				rev, _ := item["revision"].(string)
				if !ok || key == "" || rev == "" || s.app.WorkflowInputAttachments == nil {
					return unavailable()
				}
				if conversation && (s.app.WorkflowConversationAttachment == nil || !s.app.WorkflowConversationAttachment(ctx, aitool.ScopeIDFromContext(ctx), key, rev)) {
					return unavailable()
				}
				info, err := s.app.WorkflowInputAttachments(ctx, key)
				if err != nil || info.AttachmentID != key || info.Revision != rev {
					return unavailable()
				}
				if kind, exists := item["media_type"]; exists {
					if name, ok := kind.(string); !ok || name != info.MediaType {
						return unavailable()
					}
				}
				if conversation {
					item["media_type"] = info.MediaType
				}
			}
			for _, child := range item {
				if err := walk(child, depth+1); err != nil {
					return err
				}
			}
		case []any:
			for _, child := range item {
				if err := walk(child, depth+1); err != nil {
					return err
				}
			}
		case string:
			if u, err := url.Parse(item); err == nil && u.Host != "" && u.RawQuery != "" {
				for k := range u.Query() {
					if copilotSensitive(k) || strings.EqualFold(k, "sig") {
						return copilotInvalid()
					}
				}
			}
			if filepath.IsAbs(item) || strings.HasPrefix(item, `\\`) || len(item) > 2 && item[1] == ':' && (item[2] == '\\' || item[2] == '/') || strings.HasPrefix(strings.ToLower(item), "file:") {
				return copilotInvalid()
			}
		}
		return nil
	}
	if err := walk(value, 0); err != nil {
		return nil, err
	}
	return json.Marshal(value)
}
