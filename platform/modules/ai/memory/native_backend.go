package memory

import (
	"context"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/runtimecontext"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"gorm.io/gorm"
)

const maxNativeTopicBytes = 64 * 1024
const maxNativeTopics = 200

// NativeBackend persists topic content only in ai_memory_items. Topic heads and
// MEMORY.md are projections; deleting them cannot delete the underlying facts.
type NativeBackend struct {
	db         tenantdata.GuardedDatabase
	authorizer aimemory.NamespaceAuthorizer
	writer     outbox.Writer
}

func NewNativeBackend(db *gorm.DB, authorizer aimemory.NamespaceAuthorizer, writers ...outbox.Writer) (*NativeBackend, error) {
	if db == nil || authorizer == nil {
		return nil, aimemory.ErrInvalidMemory
	}
	if err := registerMemoryTenantModels(); err != nil {
		return nil, err
	}
	backend := &NativeBackend{db: tenantdata.GuardedDB(db), authorizer: authorizer}
	if len(writers) > 0 {
		backend.writer = writers[0]
	}
	return backend, nil
}

func scopeKey(n aimemory.Namespace) string { return aimemory.ContentHash(n.Key()) }

func (b *NativeBackend) scoped(ctx context.Context, n aimemory.Namespace) (tenantdata.TenantDatabase, string, error) {
	if err := n.Validate(); err != nil {
		return tenantdata.TenantDatabase{}, "", err
	}
	if err := b.authorizer.Authorize(ctx, n); err != nil {
		return tenantdata.TenantDatabase{}, "", err
	}
	db, err := b.db.Tenant(ctx)
	if err != nil {
		return db, "", err
	}
	ctrl, err := aimemory.CurrentControl(ctx, db, n.UserID)
	if err != nil {
		return db, "", err
	}
	if !ctrl.Enabled {
		return db, "", aimemory.ErrUnauthorized
	}
	if trusted, ok := runtimecontext.FromContext(ctx); ok && trusted.ConversationID != "" {
		fresh, err := checkRuntime(ctx, b.db.WithContext(ctx))
		if err != nil || fresh.Key() != n.Key() {
			return db, "", aimemory.ErrUnauthorized
		}
	}
	return db, scopeKey(n), nil
}

type nativeTopicRow struct {
	Path         string
	ItemID       string
	ItemRevision uint64
	Revision     uint64
	ContentHash  string
	Content      string
	Status       string
	UpdatedAt    time.Time
}

func topicRow(db tenantdata.TenantDatabase, n aimemory.Namespace, key, name string) (nativeTopicRow, error) {
	rows, err := tenantdata.TenantRaw[nativeTopicRow](db, `SELECT h.path,h.item_id,i.revision AS item_revision,h.revision,h.content_hash,i.content,h.updated_at
 FROM ai_memory_topic_heads h JOIN ai_memory_items i ON i.tenant_id=h.tenant_id AND i.user_id=h.user_id AND i.id=h.item_id
 WHERE h.tenant_id=? AND h.user_id=? AND h.scope_key=? AND h.path=? AND i.project_id IS NOT DISTINCT FROM ? AND i.status='active' AND i.sensitivity='normal' AND (i.expires_at IS NULL OR i.expires_at>now()) AND (i.valid_from IS NULL OR i.valid_from<=now()) AND (i.valid_to IS NULL OR i.valid_to>now()) LIMIT 1`, n.UserID, key, name, n.ProjectID)
	if err != nil {
		return nativeTopicRow{}, err
	}
	if len(rows) == 0 {
		return nativeTopicRow{}, aimemory.ErrPathNotFound
	}
	return rows[0], nil
}

func toFile(row nativeTopicRow) aimemory.File {
	return aimemory.File{Path: row.Path, Content: row.Content, Revision: row.Revision, ContentHash: row.ContentHash, Status: row.Status, ModifiedAt: row.UpdatedAt}
}

func (b *NativeBackend) Read(ctx context.Context, n aimemory.Namespace, name string) (aimemory.File, error) {
	if err := aimemory.ValidatePath(name); err != nil {
		return aimemory.File{}, err
	}
	db, key, err := b.scoped(ctx, n)
	if err != nil {
		return aimemory.File{}, err
	}
	if name != "MEMORY.md" {
		if err := b.importLegacy(ctx, db, n, key); err != nil {
			return aimemory.File{}, err
		}
	}
	if name == "MEMORY.md" {
		files, err := b.List(ctx, n, "")
		if err != nil {
			return aimemory.File{}, err
		}
		var out strings.Builder
		out.WriteString("# Memory index\n\n")
		for _, f := range files {
			fmt.Fprintf(&out, "- [%s](%s) (revision %d)\n", f.Path, f.Path, f.Revision)
		}
		content := out.String()
		return aimemory.File{Path: name, Content: content, ContentHash: aimemory.ContentHash(content), Index: true}, nil
	}
	row, err := topicRow(db, n, key, name)
	if err != nil {
		return aimemory.File{}, err
	}
	return toFile(row), nil
}

func (b *NativeBackend) List(ctx context.Context, n aimemory.Namespace, prefix string) ([]aimemory.File, error) {
	if prefix != "" {
		if err := aimemory.ValidateTopicPath(prefix); err != nil {
			return nil, err
		}
	}
	db, key, err := b.scoped(ctx, n)
	if err != nil {
		return nil, err
	}
	if err := b.importLegacy(ctx, db, n, key); err != nil {
		return nil, err
	}
	rows, err := tenantdata.TenantRaw[nativeTopicRow](db, `SELECT h.path,h.item_id,i.revision AS item_revision,h.revision,h.content_hash,i.content,h.updated_at
 FROM ai_memory_topic_heads h JOIN ai_memory_items i ON i.tenant_id=h.tenant_id AND i.user_id=h.user_id AND i.id=h.item_id
 WHERE h.tenant_id=? AND h.user_id=? AND h.scope_key=? AND h.path LIKE ? AND i.project_id IS NOT DISTINCT FROM ? AND i.status='active' AND i.sensitivity='normal' AND (i.expires_at IS NULL OR i.expires_at>now()) AND (i.valid_from IS NULL OR i.valid_from<=now()) AND (i.valid_to IS NULL OR i.valid_to>now()) ORDER BY h.path LIMIT 201`, n.UserID, key, prefix+"%", n.ProjectID)
	if err != nil {
		return nil, err
	}
	if len(rows) > maxNativeTopics {
		return nil, fmt.Errorf("%w: topic limit", aimemory.ErrInvalidMemory)
	}
	out := make([]aimemory.File, 0, len(rows))
	for _, r := range rows {
		out = append(out, toFile(r))
	}
	return out, nil
}

// importLegacy adds pointers to current normal-sensitivity facts. It never
// copies their content or changes the existing retrieval source. Revoked and
// superseded items disappear from reads through the active-status join.
func (b *NativeBackend) importLegacy(ctx context.Context, db tenantdata.TenantDatabase, n aimemory.Namespace, key string) error {
	type legacy struct {
		ID         string
		Content    string
		Summary    string
		RecordedAt time.Time
	}
	rows, err := tenantdata.TenantRaw[legacy](db, `SELECT i.id,i.content,i.summary,i.recorded_at FROM ai_memory_items i
 WHERE i.tenant_id=? AND i.user_id=? AND i.status='active' AND i.sensitivity='normal' AND (i.expires_at IS NULL OR i.expires_at>now()) AND (i.valid_from IS NULL OR i.valid_from<=now()) AND (i.valid_to IS NULL OR i.valid_to>now()) AND i.project_id IS NOT DISTINCT FROM ?
 AND (i.agent_id IS NULL OR i.agent_id=?) AND NOT EXISTS
 (SELECT 1 FROM ai_memory_topic_heads h WHERE h.tenant_id=i.tenant_id AND h.user_id=i.user_id AND h.scope_key=? AND h.item_id=i.id)
 AND NOT EXISTS
 (SELECT 1 FROM ai_memory_topic_changes c WHERE c.tenant_id=i.tenant_id AND c.user_id=i.user_id AND c.item_id=i.id AND c.scope_key<>? AND c.idempotency_key NOT LIKE 'legacy:%')
 ORDER BY i.recorded_at DESC LIMIT 201`, n.UserID, n.ProjectID, n.AgentID, key, key)
	if err != nil {
		return err
	}
	if len(rows) > maxNativeTopics {
		return fmt.Errorf("%w: legacy topic limit", aimemory.ErrInvalidMemory)
	}
	if len(rows) == 0 {
		return nil
	}
	return db.Transaction(func(tx tenantdata.TenantDatabase) error {
		if err := ensureNativeNamespace(tx, n, key); err != nil {
			return err
		}
		for _, r := range rows {
			name := "legacy/" + r.ID + ".md"
			hash := aimemory.ContentHash(r.Content)
			if err := tenantdata.TenantExec(tx, `INSERT INTO ai_memory_topic_heads(tenant_id,user_id,scope_key,path,item_id,revision,content_hash,created_at,updated_at) VALUES (?,?,?,?,?,1,?,?,?) ON CONFLICT DO NOTHING`, n.UserID, key, name, r.ID, hash, r.RecordedAt, r.RecordedAt); err != nil {
				return err
			}
			if err := tenantdata.TenantExec(tx, `INSERT INTO ai_memory_topic_changes(tenant_id,user_id,scope_key,idempotency_key,path,revision,item_id,content_hash,created_at) VALUES (?,?,?,?,?,1,?,?,?) ON CONFLICT DO NOTHING`, n.UserID, key, "legacy:"+r.ID, name, r.ID, hash, r.RecordedAt); err != nil {
				return err
			}
		}
		return nil
	})
}

func (b *NativeBackend) Write(ctx context.Context, n aimemory.Namespace, req aimemory.TopicWriteRequest) (aimemory.File, aimemory.Change, error) {
	if err := req.Validate(); err != nil {
		return aimemory.File{}, aimemory.Change{}, err
	}
	if UnsafeMemoryText(req.Content+"\n"+req.Name+"\n"+req.Path) || len(req.Content) > maxNativeTopicBytes || len(req.IdempotencyKey) > 191 {
		return aimemory.File{}, aimemory.Change{}, aimemory.ErrInvalidMemory
	}
	_, key, err := b.scoped(ctx, n)
	if err != nil {
		return aimemory.File{}, aimemory.Change{}, err
	}
	var file aimemory.File
	var change aimemory.Change
	err = b.db.WithContext(ctx).Transaction(func(raw *gorm.DB) error {
		if err := lockOwner(ctx, raw, n.UserID); err != nil {
			return err
		}
		scoped := *b
		scoped.db = tenantdata.GuardedDB(raw)
		if a, ok := b.authorizer.(TrustedNamespaceAuthorizer); ok {
			a.DB = scoped.db
			scoped.authorizer = a
		}
		if _, _, err := scoped.scoped(ctx, n); err != nil {
			return err
		}
		tx, err := tenantdata.TenantDB(ctx, raw)
		if err != nil {
			return err
		}
		if err := tenantdata.TenantExec(tx, `INSERT INTO ai_memory_namespaces(tenant_id,user_id,scope_key,agent_id,project_id,organization_id) VALUES (?,?,?,?,?,?) ON CONFLICT DO NOTHING`, n.UserID, key, n.AgentID, n.ProjectID, n.OrganizationID); err != nil {
			return err
		}
		// The namespace row is the per-scope transaction lock. It also protects
		// idempotency checks and topic-count limits from concurrent workers.
		if _, err := tenantdata.TenantRaw[struct{ ScopeKey string }](tx, `SELECT scope_key FROM ai_memory_namespaces WHERE tenant_id=? AND user_id=? AND scope_key=? FOR UPDATE`, n.UserID, key); err != nil {
			return err
		}
		prior, err := tenantdata.TenantRaw[struct {
			Path        string
			ItemID      string
			Revision    uint64
			ContentHash string
			Content     string
			UpdatedAt   time.Time
		}](tx, `SELECT c.path,c.item_id,c.revision,c.content_hash,i.content,c.created_at AS updated_at FROM ai_memory_topic_changes c JOIN ai_memory_items i ON i.tenant_id=c.tenant_id AND i.user_id=c.user_id AND i.id=c.item_id WHERE c.tenant_id=? AND c.user_id=? AND c.scope_key=? AND c.idempotency_key=? AND i.status='active' AND (i.expires_at IS NULL OR i.expires_at>now()) AND (i.valid_to IS NULL OR i.valid_to>now()) LIMIT 1`, n.UserID, key, req.IdempotencyKey)
		if err != nil {
			return err
		}
		if len(prior) > 0 {
			p := prior[0]
			if p.Path != req.Path || p.ContentHash != aimemory.ContentHash(req.Content) {
				return aimemory.ErrRevisionConflict
			}
			file = aimemory.File{Path: p.Path, Content: p.Content, Revision: p.Revision, ContentHash: p.ContentHash, ModifiedAt: p.UpdatedAt}
			change = aimemory.Change{Path: p.Path, Revision: p.Revision, ContentHash: p.ContentHash, Content: p.Content, IdempotencyKey: req.IdempotencyKey, CreatedAt: p.UpdatedAt}
			return nil
		}
		current, err := topicRow(tx, n, key, req.Path)
		if err != nil && !errors.Is(err, aimemory.ErrPathNotFound) {
			return err
		}
		rev := uint64(0)
		previousHash := ""
		previousID := ""
		if err == nil {
			rev = current.Revision
			previousHash = current.ContentHash
			previousID = current.ItemID
		}
		if rev != req.ExpectedRevision {
			return aimemory.ErrRevisionConflict
		}
		if rev == 0 {
			count, err := tenantdata.TenantRaw[struct{ Count int }](tx, `SELECT count(*) AS count FROM ai_memory_topic_heads WHERE tenant_id=? AND user_id=? AND scope_key=?`, n.UserID, key)
			if err != nil {
				return err
			}
			if len(count) > 0 && count[0].Count >= maxNativeTopics {
				return aimemory.ErrInvalidMemory
			}
		}
		id := uuid.NewString()
		now := time.Now().UTC()
		hash := aimemory.ContentHash(req.Content)
		if previousID != "" {
			if err := tenantdata.TenantExec(tx, `WITH scoped AS (SELECT ?::text tenant_id) UPDATE ai_memory_items SET status='superseded',valid_to=?,revision=revision+1,updated_at=? WHERE tenant_id=(SELECT tenant_id FROM scoped) AND user_id=? AND id=? AND status='active'`, now, now, n.UserID, previousID); err != nil {
				return err
			}
		}
		if err := tenantdata.TenantExec(tx, `INSERT INTO ai_memory_items(tenant_id,id,user_id,agent_id,type,status,summary,content,confidence,sensitivity,importance,revision,date_precision,observed_at,recorded_at,valid_from,occurred_timezone,explicit_user_intent,attribute_key,attribute_value,created_at,updated_at,supersedes_item_id,project_id,inferred)
 VALUES (?,?,?,?,?,'active',?,?,1,'normal',50,1,'unknown',?,?,?,'',false,'','',?,?,?,?,true)`, id, n.UserID, n.AgentID, "fact", req.Name, req.Content, now, now, now, now, now, nullable(previousID), n.ProjectID); err != nil {
			return err
		}
		if err := tenantdata.TenantExec(tx, `INSERT INTO ai_memory_item_versions(tenant_id,id,user_id,item_id,revision,summary,content,content_hash,created_at) VALUES (?,?,?,?,1,?,?,?,?)`, uuid.NewString(), n.UserID, id, req.Name, req.Content, hash, now); err != nil {
			return err
		}
		var runID *string
		if trusted, ok := runtimecontext.FromContext(ctx); ok && trusted.RunID != "" {
			runID = &trusted.RunID
		}
		if err := tenantdata.TenantExec(tx, `INSERT INTO ai_memory_evidence(tenant_id,id,user_id,item_id,source_kind,run_id,agent_id,actor_user_id,content_hash,source_revision,created_at) VALUES (?,?,?,?,'assistant_inference',?,?,?, ?,1,?)`, uuid.NewString(), n.UserID, id, runID, n.AgentID, n.UserID, hash, now); err != nil {
			return err
		}
		if err := tenantdata.TenantExec(tx, `INSERT INTO ai_memory_topic_heads(tenant_id,user_id,scope_key,path,item_id,revision,content_hash,created_at,updated_at) VALUES (?,?,?,?,?,?,?, ?,?) ON CONFLICT (tenant_id,user_id,scope_key,path) DO UPDATE SET item_id=EXCLUDED.item_id,revision=EXCLUDED.revision,content_hash=EXCLUDED.content_hash,updated_at=EXCLUDED.updated_at`, n.UserID, key, req.Path, id, rev+1, hash, now, now); err != nil {
			return err
		}
		if err := tenantdata.TenantExec(tx, `INSERT INTO ai_memory_topic_changes(tenant_id,user_id,scope_key,idempotency_key,path,revision,item_id,previous_hash,content_hash,created_at) VALUES (?,?,?,?,?,?,?,?,?,?)`, n.UserID, key, req.IdempotencyKey, req.Path, rev+1, id, previousHash, hash, now); err != nil {
			return err
		}
		if b.writer != nil {
			if previousID != "" {
				oldVersion := current.ItemRevision + 1
				if _, err := b.writer.Append(ctx, raw, outbox.AppendInput{EventType: MemoryItemChangedEvent, AggregateType: "ai_memory_item", AggregateID: previousID, AggregateVersion: int64(oldVersion), Payload: map[string]any{"item_id": previousID, "user_id": n.UserID, "status": "superseded", "revision": oldVersion, "action": "native_replace"}}); err != nil {
					return err
				}
			}
			if _, err := b.writer.Append(ctx, raw, outbox.AppendInput{EventType: MemoryItemChangedEvent, AggregateType: "ai_memory_item", AggregateID: id, AggregateVersion: 1, Payload: map[string]any{"item_id": id, "user_id": n.UserID, "status": "active", "revision": 1, "action": "native_write"}}); err != nil {
				return err
			}
		}
		file = aimemory.File{Path: req.Path, Content: req.Content, Revision: rev + 1, ContentHash: hash, ModifiedAt: now}
		change = aimemory.Change{Path: req.Path, Operation: "write", Revision: rev + 1, PreviousHash: previousHash, ContentHash: hash, Content: req.Content, IdempotencyKey: req.IdempotencyKey, CreatedAt: now}
		return nil
	})
	return file, change, err
}

func nullable(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

func (b *NativeBackend) Edit(ctx context.Context, n aimemory.Namespace, req aimemory.EditRequest) (aimemory.File, aimemory.Change, error) {
	if err := req.Validate(); err != nil {
		return aimemory.File{}, aimemory.Change{}, err
	}
	old, err := b.Read(ctx, n, req.Path)
	if err != nil {
		return aimemory.File{}, aimemory.Change{}, err
	}
	if old.Revision != req.ExpectedRevision {
		return aimemory.File{}, aimemory.Change{}, aimemory.ErrRevisionConflict
	}
	count := strings.Count(old.Content, req.OldString)
	if count == 0 || (!req.ReplaceAll && count != 1) {
		return aimemory.File{}, aimemory.Change{}, aimemory.ErrRevisionConflict
	}
	limit := 1
	if req.ReplaceAll {
		limit = -1
	}
	content := strings.Replace(old.Content, req.OldString, req.NewString, limit)
	return b.Write(ctx, n, aimemory.TopicWriteRequest{Path: req.Path, Name: path.Base(req.Path), Kind: "fact", Content: content, ExpectedRevision: req.ExpectedRevision, IdempotencyKey: req.IdempotencyKey})
}

// TrustedNamespaceAuthorizer never accepts a caller-supplied tenant or user.
// Agent access is queried on every operation so disabling or hiding an agent
// takes effect before another file read. Project grants are checked against
// the live database, or against an injected project authority when supplied.
type TrustedNamespaceAuthorizer struct {
	DB           tenantdata.GuardedDatabase
	ProjectGrant func(context.Context, string) error
}

func (a TrustedNamespaceAuthorizer) Resolve(ctx context.Context, agentID, projectID *string) (aimemory.Namespace, error) {
	ac, ok := auth.FromContext(ctx)
	if !ok || ac == nil || !ac.Authenticated || ac.Realm != auth.RealmTenant || ac.TenantID == "" || ac.PrincipalID == "" {
		return aimemory.Namespace{}, aimemory.ErrUnauthorized
	}
	n := aimemory.Namespace{TenantID: ac.TenantID, UserID: ac.PrincipalID, AgentID: agentID, ProjectID: projectID}
	return n, a.Authorize(ctx, n)
}
func (a TrustedNamespaceAuthorizer) Authorize(ctx context.Context, n aimemory.Namespace) error {
	ac, ok := auth.FromContext(ctx)
	if !ok || ac == nil || !ac.Authenticated || ac.Realm != auth.RealmTenant || ac.TenantID != n.TenantID || ac.PrincipalID != n.UserID {
		return aimemory.ErrUnauthorized
	}
	if n.OrganizationID != nil {
		return aimemory.ErrUnauthorized
	}
	if n.ProjectID != nil {
		if a.ProjectGrant != nil {
			if err := a.ProjectGrant(ctx, *n.ProjectID); err != nil {
				return aimemory.ErrUnauthorized
			}
		} else {
			db, err := a.DB.Tenant(ctx)
			if err != nil {
				return err
			}
			rows, err := tenantdata.TenantRaw[struct{ ProjectID string }](db, `SELECT project_id FROM ai_memory_project_grants WHERE tenant_id=? AND project_id=? AND user_id=? AND revoked_at IS NULL LIMIT 1`, *n.ProjectID, n.UserID)
			if err != nil {
				return err
			}
			if len(rows) == 0 {
				return aimemory.ErrUnauthorized
			}
		}
	}
	if n.AgentID != nil {
		db, err := a.DB.Tenant(ctx)
		if err != nil {
			return err
		}
		rows, err := tenantdata.TenantRaw[struct{ ID string }](db, `SELECT id FROM ai_agents WHERE tenant_id=? AND id=? AND status='enabled' AND (visibility='tenant' OR owner_user_id=?) LIMIT 1`, *n.AgentID, n.UserID)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return aimemory.ErrUnauthorized
		}
	}
	return nil
}

// RebuildTopicHeads repairs the projection from append-only change records.
// It never modifies ai_memory_items and does not resurrect revoked facts.
func (b *NativeBackend) RebuildTopicHeads(ctx context.Context, n aimemory.Namespace) error {
	db, key, err := b.scoped(ctx, n)
	if err != nil {
		return err
	}
	return db.Transaction(func(tx tenantdata.TenantDatabase) error {
		if err := tenantdata.TenantExec(tx, `DELETE FROM ai_memory_topic_heads WHERE tenant_id=? AND user_id=? AND scope_key=?`, n.UserID, key); err != nil {
			return err
		}
		return tenantdata.TenantExec(tx, `INSERT INTO ai_memory_topic_heads(tenant_id,user_id,scope_key,path,item_id,revision,content_hash,created_at,updated_at)
 SELECT DISTINCT ON (c.path) c.tenant_id,c.user_id,c.scope_key,c.path,c.item_id,c.revision,c.content_hash,c.created_at,c.created_at
 FROM ai_memory_topic_changes c JOIN ai_memory_items i ON i.tenant_id=c.tenant_id AND i.user_id=c.user_id AND i.id=c.item_id
 WHERE c.tenant_id=? AND c.user_id=? AND c.scope_key=? AND i.status='active' AND i.sensitivity='normal' AND (i.expires_at IS NULL OR i.expires_at>now()) AND (i.valid_from IS NULL OR i.valid_from<=now()) AND (i.valid_to IS NULL OR i.valid_to>now()) ORDER BY c.path,c.revision DESC`, n.UserID, key)
	})
}

// StableIndexPaths is useful for deterministic tests and presentation.
func StableIndexPaths(files []aimemory.File) []string {
	out := make([]string, 0, len(files))
	for _, f := range files {
		out = append(out, f.Path)
	}
	sort.Strings(out)
	return out
}
