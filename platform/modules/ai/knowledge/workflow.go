package knowledge

import (
	"context"

	"github.com/yzxingtu2026/ainp/platform/framework/aiknowledge"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/agent"
)

// WorkflowKnowledge returns only ready, readable bases. The release's tool
// binding and base bindings are independent constraints, never grants.
func (t *KnowledgeTool) WorkflowKnowledge(ctx context.Context, agentID string, codes []string) ([]workflow.KnowledgeOption, error) {
	ac, err := knowledgeActor(ctx)
	if err != nil {
		return nil, workflow.ErrKnowledgeDenied
	}
	if len(codes) > maxKnowledgeRetrievalScope {
		return nil, workflow.ErrKnowledgeUnavailable
	}
	db := t.db.WithContext(ctx)
	query := db.Model(&KnowledgeBase{}).Select("id,code,name,visibility,account_id,status,current_index_version_id")
	if len(codes) > 0 {
		query = query.Where("code IN ?", codes)
	} else {
		query = query.Where("status=? AND (visibility=? OR account_id=?)", aiknowledge.KnowledgeBaseEnabled, aiknowledge.VisibilityTenant, ac.PrincipalID)
	}
	if agentID != "" {
		enabled := db.Model(&agent.AgentToolBinding{}).Select("agent_id").Where("agent_id=? AND tool_id=? AND status=?", agentID, ToolID, "enabled")
		bound := db.Model(&AgentKnowledgeBinding{}).Select("knowledge_base_id").Where("agent_id IN (?)", enabled)
		query = query.Where("id IN (?)", bound)
	}
	var bases []KnowledgeBase
	if err := query.Order("name,id").Find(&bases).Error; err != nil {
		return nil, workflow.ErrKnowledgeUnavailable
	}
	if len(codes) > 0 && len(bases) != len(codes) {
		if agentID != "" {
			return nil, workflow.ErrKnowledgeDenied
		}
		return nil, workflow.ErrKnowledgeUnavailable
	}
	ids := make([]string, 0, len(bases))
	for _, b := range bases {
		if b.Visibility != aiknowledge.VisibilityTenant && b.AccountID != ac.PrincipalID {
			return nil, workflow.ErrKnowledgeDenied
		}
		if b.CurrentIndexVersionID != nil {
			ids = append(ids, *b.CurrentIndexVersionID)
		}
	}
	var indexes []KnowledgeIndexVersion
	if len(ids) > 0 {
		if err := db.Select("id,knowledge_base_id").Where("id IN ? AND status=?", ids, aiknowledge.IndexReady).Find(&indexes).Error; err != nil {
			return nil, workflow.ErrKnowledgeUnavailable
		}
	}
	ready := map[string]string{}
	for _, v := range indexes {
		ready[v.KnowledgeBaseID] = v.ID
	}
	var out []workflow.KnowledgeOption
	for _, b := range bases {
		if b.Status != aiknowledge.KnowledgeBaseEnabled || b.CurrentIndexVersionID == nil || ready[b.ID] != *b.CurrentIndexVersionID {
			if len(codes) > 0 {
				return nil, workflow.ErrKnowledgeUnavailable
			}
			continue
		}
		out = append(out, workflow.KnowledgeOption{ID: b.ID, Name: b.Name, Code: b.Code, IndexVersionID: ready[b.ID]})
	}
	return out, nil
}
