package memory

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"github.com/yzxingtu2026/ainp/platform/framework/runtimecontext"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
)

// TopicReader is the read-only AutoMemory view. It never materializes legacy
// heads. Ordinary facts have their own unbounded-by-topic-count SQL routes.
func (b *NativeBackend) TopicReader() aimemory.Backend { return topicReader{backend: b} }

type topicReader struct{ backend *NativeBackend }

func (r topicReader) files(ctx context.Context, n aimemory.Namespace, path string) ([]aimemory.File, error) {
	db, key, err := r.backend.scoped(ctx, n)
	if err != nil {
		return nil, err
	}
	rows, err := tenantdata.TenantRaw[nativeTopicRow](db, `WITH trusted AS (SELECT ?::text tenant_id), heads AS (
 SELECT h.path,h.item_id,h.revision,h.content_hash,h.updated_at,h.tenant_id,h.user_id FROM ai_memory_topic_heads h
 WHERE h.tenant_id=(SELECT tenant_id FROM trusted) AND h.user_id=? AND h.scope_key=? AND h.path NOT LIKE 'legacy/%'
 UNION ALL
 SELECT d.path,d.item_id,d.revision,d.content_hash,d.updated_at,d.tenant_id,d.user_id FROM ai_memory_dream_topics d
 WHERE d.tenant_id=(SELECT tenant_id FROM trusted) AND d.user_id=? AND (d.scope_key=? OR d.scope_key=?)
 ) SELECT h.path,h.item_id,i.revision AS item_revision,h.revision,h.content_hash,h.updated_at,i.status,
 CASE WHEN ?='' THEN left(i.summary||' '||i.content,128) ELSE i.content END AS content
 FROM heads h JOIN ai_memory_items i ON i.tenant_id=h.tenant_id AND i.user_id=h.user_id AND i.id=h.item_id
 WHERE (?='' OR h.path=?)
 AND (i.agent_id IS NULL OR i.agent_id=?) AND i.project_id IS NOT DISTINCT FROM ?
 AND i.sensitivity='normal' AND i.forgotten_at IS NULL
 AND (i.expires_at IS NULL OR i.expires_at>now()) AND (i.valid_from IS NULL OR i.valid_from<=now()) AND (i.valid_to IS NULL OR i.valid_to>now())
 ORDER BY h.path LIMIT 200`, n.UserID, key, n.UserID, key, scopeKey(aimemory.Namespace{TenantID: n.TenantID, UserID: n.UserID}), path, path, path, n.AgentID, n.ProjectID)
	if err != nil {
		return nil, err
	}
	files := make([]aimemory.File, 0, len(rows))
	for _, row := range rows {
		if aimemory.ValidateTopicPath(row.Path) != nil || path != "" && aimemory.ContentHash(row.Content) != row.ContentHash {
			continue
		}
		f := toFile(row)
		f.ItemID, f.ItemRevision = row.ItemID, row.ItemRevision
		files = append(files, f)
	}
	// Experience lessons are first-class index entries so topic selection and
	// the MEMORY.md projection surface them like any other authorized memory.
	raw := r.backend.db.WithContext(ctx)
	trusted, _ := runtimecontext.FromContext(ctx)
	if experienceVisible(ctx, raw, n.UserID, n, trusted) {
		notes, err := experienceNotes(ctx, raw, n)
		if err != nil {
			return nil, err
		}
		seen := map[string]bool{}
		for _, f := range files {
			seen[f.ItemID] = true
		}
		for _, note := range notes {
			id := dreamRefID(note)
			if seen[id] {
				continue
			}
			seen[id] = true
			content := note.Title + "\n" + note.Summary
			f := aimemory.File{
				Path:    "dream/experience-" + strings.TrimPrefix(id, dreamRefPrefix) + ".md",
				Content: content, Revision: 1, ContentHash: aimemory.ContentHash(content),
				ModifiedAt: note.CreatedAt, ItemID: id, ItemRevision: 1,
			}
			if aimemory.ValidateTopicPath(f.Path) != nil || path != "" && f.Path != path {
				continue
			}
			files = append(files, f)
		}
	}
	// The index covers every unexpired memory, not only topic-backed ones;
	// status is annotated, never used to exclude.
	tdb, err := tenantdata.TenantDB(ctx, raw)
	if err != nil {
		return nil, err
	}
	items, err := tenantdata.TenantRaw[nativeTopicRow](tdb, `SELECT i.id AS item_id, i.revision, i.revision AS item_revision, i.status, i.summary||chr(10)||i.content AS content, i.updated_at
 FROM ai_memory_items i
 WHERE i.tenant_id=? AND i.user_id=? AND i.forgotten_at IS NULL AND i.sensitivity='normal'
 AND (i.agent_id IS NULL OR i.agent_id=?) AND i.project_id IS NOT DISTINCT FROM ?
 AND (i.expires_at IS NULL OR i.expires_at>now()) AND (i.valid_from IS NULL OR i.valid_from<=now()) AND (i.valid_to IS NULL OR i.valid_to>now())
 ORDER BY i.updated_at DESC LIMIT 200`, n.UserID, n.AgentID, n.ProjectID)
	if err != nil {
		return nil, err
	}
	covered := map[string]bool{}
	for _, f := range files {
		covered[f.ItemID] = true
	}
	for _, row := range items {
		if covered[row.ItemID] {
			continue
		}
		covered[row.ItemID] = true
		f := aimemory.File{
			Path:    "memory/" + row.ItemID + ".md",
			Content: row.Content, Revision: row.Revision,
			ContentHash: aimemory.ContentHash(row.Content), Status: row.Status, ModifiedAt: row.UpdatedAt,
			ItemID: row.ItemID, ItemRevision: row.ItemRevision,
		}
		if aimemory.ValidateTopicPath(f.Path) != nil || path != "" && f.Path != path {
			continue
		}
		files = append(files, f)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}

func (r topicReader) List(ctx context.Context, n aimemory.Namespace, prefix string) ([]aimemory.File, error) {
	if prefix != "" {
		return nil, aimemory.ErrInvalidMemory
	}
	return r.files(ctx, n, "")
}
func (r topicReader) Read(ctx context.Context, n aimemory.Namespace, path string) (aimemory.File, error) {
	if err := aimemory.ValidatePath(path); err != nil {
		return aimemory.File{}, err
	}
	if path == "MEMORY.md" {
		files, err := r.List(ctx, n, "")
		if err != nil {
			return aimemory.File{}, err
		}
		var index strings.Builder
		for _, f := range files {
			if f.Status != "" && f.Status != "active" {
				fmt.Fprintf(&index, "- [%s](%s) (revision %d, status=%s)\n", f.Path, f.Path, f.Revision, f.Status)
				continue
			}
			fmt.Fprintf(&index, "- [%s](%s) (revision %d)\n", f.Path, f.Path, f.Revision)
		}
		return aimemory.File{Path: path, Content: index.String(), Index: true, ContentHash: aimemory.ContentHash(index.String())}, nil
	}
	files, err := r.files(ctx, n, path)
	if err != nil {
		return aimemory.File{}, err
	}
	if len(files) != 1 {
		return aimemory.File{}, aimemory.ErrPathNotFound
	}
	return files[0], nil
}
func (topicReader) Write(context.Context, aimemory.Namespace, aimemory.TopicWriteRequest) (aimemory.File, aimemory.Change, error) {
	return aimemory.File{}, aimemory.Change{}, aimemory.ErrUnauthorized
}
func (topicReader) Edit(context.Context, aimemory.Namespace, aimemory.EditRequest) (aimemory.File, aimemory.Change, error) {
	return aimemory.File{}, aimemory.Change{}, aimemory.ErrUnauthorized
}
