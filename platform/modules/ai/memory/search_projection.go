package memory

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/logging"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"gorm.io/gorm"
)

// Search may index scoped facts, but profile and day projections must never
// mix them into the personal namespace. Recheck the set under the owner lock.
func scopedIndexItems(ctx context.Context, db *gorm.DB, user string) ([]MemoryItem, error) {
	tdb, err := tenantdata.TenantDB(ctx, db)
	if err != nil {
		return nil, err
	}
	return tenantdata.TenantRaw[MemoryItem](tdb, `SELECT i.* FROM ai_memory_items i
 WHERE i.tenant_id=? AND i.user_id=? AND (i.agent_id IS NOT NULL OR i.project_id IS NOT NULL)
 AND (i.policy_json IS NULL OR EXISTS (SELECT 1 FROM ai_memory_dream_sources s WHERE (s.tenant_id,s.user_id,s.item_id)=(i.tenant_id,i.user_id,i.id)))
 AND i.status='active' AND i.forgotten_at IS NULL AND i.sensitivity='normal'
 AND (i.expires_at IS NULL OR i.expires_at>now()) AND (i.valid_from IS NULL OR i.valid_from<=now()) AND (i.valid_to IS NULL OR i.valid_to>now())
 AND (i.agent_id IS NULL OR EXISTS(SELECT 1 FROM ai_agents a WHERE a.tenant_id=i.tenant_id AND a.id=i.agent_id AND a.status='enabled' AND (a.visibility='tenant' OR a.owner_user_id=i.user_id)))
 AND (i.project_id IS NULL OR EXISTS(SELECT 1 FROM ai_memory_project_grants g WHERE g.tenant_id=i.tenant_id AND g.user_id=i.user_id AND g.project_id=i.project_id AND g.revoked_at IS NULL))
 ORDER BY i.id`, user)
}

const memoryEmbeddingAlias = "default"

func (s *MemoryProjectionService) indexVectors(ctx context.Context, items []MemoryItem, now time.Time) map[string]MemoryProjection {
	rows := map[string]MemoryProjection{}
	if s.embeddings == nil {
		return rows
	}
	// Keep every logical batch below the Runtime byte and item limits. A
	// provider failure leaves lexical projections usable, with no mixed models.
	var deployment string
	var dimensions int
	for len(items) > 0 {
		inputs := make([]aimodelruntime.EmbeddingItem, 0, 64)
		size := 0
		for len(items) > 0 && len(inputs) < 64 && size < 512*1024 {
			item := items[0]
			items = items[1:]
			text := item.Summary + "\n" + item.Content
			if len(text) > aimodelruntime.MaxEmbeddingItemBytes {
				continue
			}
			inputs = append(inputs, aimodelruntime.EmbeddingItem{ID: item.ID, Text: text})
			size += len(text)
		}
		if len(inputs) == 0 {
			continue
		}
		resp, err := s.embeddings.Embed(ctx, aimodelruntime.EmbeddingRequest{ModelAlias: memoryEmbeddingAlias, Inputs: inputs, Purpose: aimodelruntime.EmbeddingPurposeMemory, Preprocessing: aimodelruntime.EmbeddingPreprocessingCosineNorm})
		if err != nil || resp == nil || resp.Model.Alias != memoryEmbeddingAlias || resp.Model.DeploymentID == "" || aimodelruntime.ValidateEmbeddingVectors(inputs, resp.Vectors, resp.Dimensions) != nil || deployment != "" && (deployment != resp.Model.DeploymentID || dimensions != resp.Dimensions) {
			logging.Warn(ctx, "memory vector projection unavailable", "batch_size", len(inputs))
			return nil
		}
		deployment, dimensions = resp.Model.DeploymentID, resp.Dimensions
		for _, vector := range resp.Vectors {
			body, _ := json.Marshal(vector.Vector)
			rows[vector.ID] = MemoryProjection{ID: uuid.NewString(), ItemID: vector.ID, Kind: aimemory.ProjectionVector, Status: aimemory.ProjectionReady, ModelAlias: memoryEmbeddingAlias, DeploymentID: deployment, Dimensions: dimensions, VectorJSON: body, CreatedAt: now, UpdatedAt: now}
		}
	}
	return rows
}
