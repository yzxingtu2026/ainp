package memory

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	"github.com/yzxingtu2026/ainp/platform/framework/prompt"
	"github.com/yzxingtu2026/ainp/platform/framework/runtimecontext"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"gorm.io/gorm"
)

// A native extraction sees only this Run's delta. File tools propose one
// typed batch; they never edit an existing user fact or publish partial work.
type proposalBackend struct {
	mu      sync.Mutex
	body    string
	invalid bool
}

func (*proposalBackend) Read(context.Context, aimemory.Namespace, string) (aimemory.File, error) {
	return aimemory.File{}, aimemory.ErrPathNotFound
}
func (*proposalBackend) List(context.Context, aimemory.Namespace, string) ([]aimemory.File, error) {
	return nil, nil
}
func (p *proposalBackend) Write(_ context.Context, _ aimemory.Namespace, r aimemory.TopicWriteRequest) (aimemory.File, aimemory.Change, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if r.Path != "delta.md" || len(r.Content) > maxNativeTopicBytes || r.Content == "" || p.body != "" && p.body != r.Content {
		p.invalid = true
		return aimemory.File{}, aimemory.Change{}, aimemory.ErrInvalidMemory
	}
	p.body = r.Content
	return aimemory.File{Path: r.Path, Content: r.Content, Revision: 1}, aimemory.Change{}, nil
}
func (p *proposalBackend) Edit(context.Context, aimemory.Namespace, aimemory.EditRequest) (aimemory.File, aimemory.Change, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.invalid = true
	return aimemory.File{}, aimemory.Change{}, aimemory.ErrInvalidMemory
}

func (s *MemoryExtractionService) nativeProposal(ctx context.Context, run AgentRun, n aimemory.Namespace, e MemoryEvaluation, policy aimemory.Policy, body []byte) (any, error) {
	resolved, err := s.nativeModelResolver(ctx, policy.ExtractionModelAlias)
	if err != nil {
		return nil, err
	}
	ctx = runtimecontext.WithTrusted(ctx, &runtimecontext.TrustedRuntimeContext{TenantID: run.TenantID, PrincipalID: run.UserID, AgentID: *n.AgentID, AgentVersionID: run.AgentVersionID, RunID: run.ID, ConversationID: run.ConversationID, AutoMemoryEnabled: true, MemoryProjectID: n.ProjectID})
	stage := &proposalBackend{}
	// Eino cursors are offsets into the supplied slice, not conversation
	// sequence numbers. A retried attempt gets a fresh slice and cursor.
	cfg := einoadapter.NativeMemoryConfig{Backend: stage, Store: s.nativeStore, Namespace: n, SessionID: fmt.Sprintf("%s:%d", e.ID, e.Attempts), RunID: run.ID, Model: resolved.EinoModel()}
	cfg.WritePolicy = func(context.Context) (string, error) {
		return prompt.MustGet("ai/memory-extraction") + "\n" + prompt.Render("ai/memory-native-write", map[string]any{"Schema": string(memoryCandidateSchema())}), nil
	}
	if err := einoadapter.ExtractNativeMemoryMessages(ctx, cfg, []einoadapter.NativeMemoryMessage{{Role: "user", Text: string(body)}}); err != nil {
		return nil, fmt.Errorf("native extraction failed")
	}
	stage.mu.Lock()
	defer stage.mu.Unlock()
	if stage.invalid || stage.body == "" {
		return nil, fmt.Errorf("invalid native extraction batch")
	}
	return aimodelruntime.GenerateResponse{FinishReason: aimodelruntime.FinishCompleted, Output: []aimodelruntime.OutputItem{{Type: aimodelruntime.PartOutputText, Text: stage.body}}}, nil
}

// Dream may organize an existing fact under a new path. A generated summary
// cannot become an independent user statement or supersede a source item.
type dreamTopics struct{ *NativeBackend }

func (d dreamTopics) Write(ctx context.Context, n aimemory.Namespace, r aimemory.TopicWriteRequest) (aimemory.File, aimemory.Change, error) {
	if r.Validate() != nil || UnsafeMemoryText(r.Path+"\n"+r.Content) || len(r.Path) > 512 || len(r.Content) > maxNativeTopicBytes {
		return aimemory.File{}, aimemory.Change{}, aimemory.ErrInvalidMemory
	}
	files, err := d.List(ctx, n, "")
	if err != nil {
		return aimemory.File{}, aimemory.Change{}, err
	}
	var source aimemory.File
	for _, f := range files {
		if f.Path == r.Path && f.Content == r.Content {
			return f, aimemory.Change{}, nil
		}
		if f.Content == r.Content {
			source = f
		}
	}
	if source.Path == "" || r.ExpectedRevision != 0 || len(files) >= maxNativeTopics {
		return aimemory.File{}, aimemory.Change{}, aimemory.ErrUnsafeSource
	}
	now := time.Now().UTC()
	key := scopeKey(n)
	err = d.db.WithContext(ctx).Transaction(func(raw *gorm.DB) error {
		if err := lockOwner(ctx, raw, n.UserID); err != nil {
			return err
		}
		scoped := *d.NativeBackend
		scoped.db = tenantdata.GuardedDB(raw)
		scoped.authorizer = TrustedNamespaceAuthorizer{DB: scoped.db}
		tx, _, err := scoped.scoped(ctx, n)
		if err != nil {
			return err
		}
		current, err := topicRow(tx, n, key, source.Path)
		if err != nil || current.ContentHash != source.ContentHash || current.Revision != source.Revision {
			return aimemory.ErrRevisionConflict
		}
		if err := tenantdata.TenantExec(tx, `INSERT INTO ai_memory_topic_heads(tenant_id,user_id,scope_key,path,item_id,revision,content_hash,created_at,updated_at) VALUES(?,?,?,?,?,1,?,?,?)`, n.UserID, key, r.Path, current.ItemID, current.ContentHash, now, now); err != nil {
			return err
		}
		return tenantdata.TenantExec(tx, `INSERT INTO ai_memory_topic_changes(tenant_id,user_id,scope_key,idempotency_key,path,revision,item_id,content_hash,created_at) VALUES(?,?,?,?,?,1,?,?,?)`, n.UserID, key, r.IdempotencyKey, r.Path, current.ItemID, current.ContentHash, now)
	})
	if err != nil {
		return aimemory.File{}, aimemory.Change{}, err
	}
	return aimemory.File{Path: r.Path, Revision: 1, ContentHash: source.ContentHash, Content: r.Content, ModifiedAt: now}, aimemory.Change{Path: r.Path, Revision: 1, ContentHash: source.ContentHash, IdempotencyKey: r.IdempotencyKey, CreatedAt: now}, nil
}
func (d dreamTopics) Edit(context.Context, aimemory.Namespace, aimemory.EditRequest) (aimemory.File, aimemory.Change, error) {
	return aimemory.File{}, aimemory.Change{}, aimemory.ErrUnsafeSource
}

// Retry Dream independently of the extraction attempt. Terminal delivery can
// follow either immediate writes or a compaction flush.
func (s *MemoryExtractionService) afterEvaluation(ctx context.Context, runID string) error {
	backend, ok := s.nativeBackend.(*NativeBackend)
	if !ok {
		return nil
	}
	db := s.db.WithContext(ctx)
	var e MemoryEvaluation
	res := db.Where("run_id=? AND status='completed' AND completed_at IS NOT NULL AND error_category='' AND candidate_count>0", runID).Limit(1).Find(&e)
	if res.Error != nil || res.RowsAffected != 1 {
		return res.Error
	}
	var run AgentRun
	if err := db.Where("id=? AND status='completed'", runID).First(&run).Error; err != nil {
		return err
	}
	tdb, err := s.db.Tenant(ctx)
	if err != nil {
		return err
	}
	versions, err := tenantdata.TenantRaw[agentVersionProjection](tdb, `SELECT id,agent_id,memory_policy FROM ai_agent_versions WHERE tenant_id=? AND id=?`, run.AgentVersionID)
	if err != nil {
		return err
	}
	if len(versions) != 1 {
		return aimemory.ErrUnauthorized
	}
	var policy aimemory.Policy
	if strictJSON(versions[0].MemoryPolicy, &policy) != nil || !policy.Enabled || policy.Validate() != nil {
		return nil
	}
	n, _, err := checkRun(ctx, db, run, versions[0].AgentID, run.CreatedAt)
	if errors.Is(err, aimemory.ErrUnauthorized) {
		return nil
	}
	if err != nil {
		return err
	}
	ctx = runtimecontext.WithTrusted(ctx, &runtimecontext.TrustedRuntimeContext{TenantID: run.TenantID, PrincipalID: run.UserID, AgentID: *n.AgentID, AgentVersionID: run.AgentVersionID, RunID: run.ID, ConversationID: run.ConversationID, AutoMemoryEnabled: true, MemoryProjectID: n.ProjectID})
	var evidence int64
	if err = db.Model(&MemoryEvidence{}).Where("run_id=? AND user_id=? AND revoked_at IS NULL", run.ID, run.UserID).Count(&evidence).Error; err != nil || evidence == 0 {
		return err
	}
	if err = s.nativeStore.RecordSessionTouch(ctx, n, run.ConversationID, *e.CompletedAt); err != nil {
		return err
	}
	alias := policy.ConsolidationModelAlias
	if alias == "" {
		alias = policy.ExtractionModelAlias
	}
	model, err := s.nativeModelResolver(ctx, alias)
	if err != nil {
		return err
	}
	_, err = einoadapter.RunScheduledNativeDream(ctx, einoadapter.NativeMemoryConfig{Backend: dreamTopics{backend}, Store: s.nativeStore, Namespace: n, SessionID: run.ConversationID, RunID: run.ID, Model: model.EinoModel()}, 24*time.Hour)
	if err != nil {
		return fmt.Errorf("native dream failed")
	}
	return nil
}
