package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
)

type NativeCoordination struct{ backend *NativeBackend }

var _ aimemory.Coordinator = (*NativeCoordination)(nil)

func NewNativeCoordination(backend *NativeBackend) *NativeCoordination {
	return &NativeCoordination{backend: backend}
}

func (c *NativeCoordination) scoped(ctx context.Context, n aimemory.Namespace) (tenantdata.TenantDatabase, string, error) {
	return c.backend.scoped(ctx, n)
}
func ensureNativeNamespace(db tenantdata.TenantDatabase, n aimemory.Namespace, key string) error {
	return tenantdata.TenantExec(db, `INSERT INTO ai_memory_namespaces(tenant_id,user_id,scope_key,agent_id,project_id,organization_id) VALUES (?,?,?,?,?,?) ON CONFLICT DO NOTHING`, n.UserID, key, n.AgentID, n.ProjectID, n.OrganizationID)
}
func (c *NativeCoordination) AcquireLock(ctx context.Context, n aimemory.Namespace, name string, ttl time.Duration) (func(context.Context) error, bool, error) {
	if name == "" || len(name) > 480 || ttl <= 0 {
		return nil, false, aimemory.ErrInvalidMemory
	}
	db, key, err := c.scoped(ctx, n)
	if err != nil {
		return nil, false, err
	}
	owner := uuid.NewString()
	until := time.Now().UTC().Add(ttl)
	var acquired bool
	err = db.Transaction(func(tx tenantdata.TenantDatabase) error {
		if err := ensureNativeNamespace(tx, n, key); err != nil {
			return err
		}
		if _, err := tenantdata.TenantRaw[struct{ ScopeKey string }](tx, `SELECT scope_key FROM ai_memory_namespaces WHERE tenant_id=? AND user_id=? AND scope_key=? FOR UPDATE`, n.UserID, key); err != nil {
			return err
		}
		rows, err := tenantdata.TenantRaw[struct {
			Owner     string
			ExpiresAt *time.Time
		}](tx, `SELECT owner,expires_at FROM ai_memory_coordination WHERE tenant_id=? AND user_id=? AND scope_key=? AND key=?`, n.UserID, key, "lock:"+name)
		if err != nil {
			return err
		}
		if len(rows) > 0 && rows[0].Owner != "" && rows[0].ExpiresAt != nil && rows[0].ExpiresAt.After(time.Now().UTC()) {
			return nil
		}
		if err := tenantdata.TenantExec(tx, `INSERT INTO ai_memory_coordination(tenant_id,user_id,scope_key,key,owner,expires_at,updated_at) VALUES (?,?,?,?,?,?,now()) ON CONFLICT (tenant_id,user_id,scope_key,key) DO UPDATE SET owner=EXCLUDED.owner,expires_at=EXCLUDED.expires_at,value=NULL,updated_at=now()`, n.UserID, key, "lock:"+name, owner, until); err != nil {
			return err
		}
		acquired = true
		return nil
	})
	if err != nil || !acquired {
		return nil, acquired, err
	}
	return func(releaseCtx context.Context) error {
		rdb, rkey, err := c.scoped(releaseCtx, n)
		if err != nil {
			return err
		}
		return tenantdata.TenantExec(rdb, `DELETE FROM ai_memory_coordination WHERE tenant_id=? AND user_id=? AND scope_key=? AND key=? AND owner=?`, n.UserID, rkey, "lock:"+name, owner)
	}, true, nil
}
func (c *NativeCoordination) Get(ctx context.Context, n aimemory.Namespace, name string) ([]byte, bool, error) {
	if name == "" || len(name) > 480 {
		return nil, false, aimemory.ErrInvalidMemory
	}
	db, key, err := c.scoped(ctx, n)
	if err != nil {
		return nil, false, err
	}
	rows, err := tenantdata.TenantRaw[struct{ Value []byte }](db, `SELECT value FROM ai_memory_coordination WHERE tenant_id=? AND user_id=? AND scope_key=? AND key=? AND owner IS NULL AND (expires_at IS NULL OR expires_at>now())`, n.UserID, key, "kv:"+name)
	if err != nil || len(rows) == 0 {
		return nil, false, err
	}
	return rows[0].Value, true, nil
}
func (c *NativeCoordination) Set(ctx context.Context, n aimemory.Namespace, name string, value []byte, ttl time.Duration) error {
	if name == "" || len(name) > 480 || len(value) > 1024*1024 {
		return aimemory.ErrInvalidMemory
	}
	db, key, err := c.scoped(ctx, n)
	if err != nil {
		return err
	}
	var expires *time.Time
	if ttl > 0 {
		t := time.Now().UTC().Add(ttl)
		expires = &t
	}
	return db.Transaction(func(tx tenantdata.TenantDatabase) error {
		if err := ensureNativeNamespace(tx, n, key); err != nil {
			return err
		}
		return tenantdata.TenantExec(tx, `INSERT INTO ai_memory_coordination(tenant_id,user_id,scope_key,key,value,expires_at,updated_at) VALUES (?,?,?,?,?,?,now()) ON CONFLICT (tenant_id,user_id,scope_key,key) DO UPDATE SET value=EXCLUDED.value,owner=NULL,expires_at=EXCLUDED.expires_at,updated_at=now()`, n.UserID, key, "kv:"+name, value, expires)
	})
}
func (c *NativeCoordination) GetAndDelete(ctx context.Context, n aimemory.Namespace, name string) ([]byte, bool, error) {
	if name == "" || len(name) > 480 {
		return nil, false, aimemory.ErrInvalidMemory
	}
	db, key, err := c.scoped(ctx, n)
	if err != nil {
		return nil, false, err
	}
	rows, err := tenantdata.TenantRaw[struct{ Value []byte }](db, `DELETE FROM ai_memory_coordination WHERE tenant_id=? AND user_id=? AND scope_key=? AND key=? AND owner IS NULL AND (expires_at IS NULL OR expires_at>now()) RETURNING value`, n.UserID, key, "kv:"+name)
	if err != nil || len(rows) == 0 {
		return nil, false, err
	}
	return rows[0].Value, true, nil
}
func (c *NativeCoordination) RecordSessionTouch(ctx context.Context, n aimemory.Namespace, session string, at time.Time) error {
	if session == "" || len(session) > 128 {
		return aimemory.ErrInvalidMemory
	}
	db, key, err := c.scoped(ctx, n)
	if err != nil {
		return err
	}
	return db.Transaction(func(tx tenantdata.TenantDatabase) error {
		if err := ensureNativeNamespace(tx, n, key); err != nil {
			return err
		}
		return tenantdata.TenantExec(tx, `INSERT INTO ai_memory_dream_touches(tenant_id,user_id,scope_key,session_id,touched_at) VALUES (?,?,?,?,?) ON CONFLICT (tenant_id,user_id,scope_key,session_id) DO UPDATE SET touched_at=GREATEST(ai_memory_dream_touches.touched_at,EXCLUDED.touched_at)`, n.UserID, key, session, at)
	})
}
func (c *NativeCoordination) ListSessionsTouchedSince(ctx context.Context, n aimemory.Namespace, since time.Time) ([]string, error) {
	db, key, err := c.scoped(ctx, n)
	if err != nil {
		return nil, err
	}
	rows, err := tenantdata.TenantRaw[struct{ SessionID string }](db, `SELECT session_id FROM ai_memory_dream_touches WHERE tenant_id=? AND user_id=? AND scope_key=? AND touched_at>? ORDER BY session_id LIMIT 1001`, n.UserID, key, since)
	if err != nil {
		return nil, err
	}
	if len(rows) > 1000 {
		return nil, aimemory.ErrInvalidMemory
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.SessionID)
	}
	return out, nil
}

func (c *NativeCoordination) Acquire(ctx context.Context, n aimemory.Namespace, name, owner string, ttl time.Duration) (aimemory.Lease, bool, error) {
	if name == "" || owner == "" || len(name) > 480 || len(owner) > 128 || ttl <= 0 {
		return aimemory.Lease{}, false, aimemory.ErrInvalidMemory
	}
	db, key, err := c.scoped(ctx, n)
	if err != nil {
		return aimemory.Lease{}, false, err
	}
	lease := aimemory.Lease{Key: name, Owner: owner, ExpiresAt: time.Now().UTC().Add(ttl)}
	var acquired bool
	err = db.Transaction(func(tx tenantdata.TenantDatabase) error {
		if err := ensureNativeNamespace(tx, n, key); err != nil {
			return err
		}
		if _, err := tenantdata.TenantRaw[struct{ ScopeKey string }](tx, `SELECT scope_key FROM ai_memory_namespaces WHERE tenant_id=? AND user_id=? AND scope_key=? FOR UPDATE`, n.UserID, key); err != nil {
			return err
		}
		rows, err := tenantdata.TenantRaw[struct {
			Owner     string
			ExpiresAt *time.Time
		}](tx, `SELECT owner,expires_at FROM ai_memory_coordination WHERE tenant_id=? AND user_id=? AND scope_key=? AND key=?`, n.UserID, key, "lease:"+name)
		if err != nil {
			return err
		}
		if len(rows) > 0 && rows[0].ExpiresAt != nil && rows[0].ExpiresAt.After(time.Now().UTC()) {
			return nil
		}
		if err := tenantdata.TenantExec(tx, `INSERT INTO ai_memory_coordination(tenant_id,user_id,scope_key,key,owner,expires_at,updated_at) VALUES (?,?,?,?,?,?,now()) ON CONFLICT (tenant_id,user_id,scope_key,key) DO UPDATE SET owner=EXCLUDED.owner,expires_at=EXCLUDED.expires_at,value=NULL,updated_at=now()`, n.UserID, key, "lease:"+name, owner, lease.ExpiresAt); err != nil {
			return err
		}
		acquired = true
		return nil
	})
	return lease, acquired, err
}
func (c *NativeCoordination) Release(ctx context.Context, n aimemory.Namespace, lease aimemory.Lease) error {
	if lease.Key == "" || lease.Owner == "" {
		return aimemory.ErrInvalidMemory
	}
	db, key, err := c.scoped(ctx, n)
	if err != nil {
		return err
	}
	return tenantdata.TenantExec(db, `DELETE FROM ai_memory_coordination WHERE tenant_id=? AND user_id=? AND scope_key=? AND key=? AND owner=?`, n.UserID, key, "lease:"+lease.Key, lease.Owner)
}
func (c *NativeCoordination) LoadCursor(ctx context.Context, n aimemory.Namespace, stream string) (aimemory.Cursor, error) {
	if stream == "" || len(stream) > 480 {
		return aimemory.Cursor{}, aimemory.ErrInvalidMemory
	}
	raw, ok, err := c.Get(ctx, n, "cursor:"+stream)
	if err != nil {
		return aimemory.Cursor{}, err
	}
	if !ok {
		return aimemory.Cursor{Stream: stream}, nil
	}
	var cursor aimemory.Cursor
	if err := json.Unmarshal(raw, &cursor); err != nil {
		return aimemory.Cursor{}, err
	}
	if cursor.Stream != stream {
		return aimemory.Cursor{}, fmt.Errorf("%w: cursor stream mismatch", aimemory.ErrRevisionConflict)
	}
	return cursor, nil
}
func (c *NativeCoordination) AdvanceCursor(ctx context.Context, n aimemory.Namespace, expected aimemory.Cursor, next uint64) (aimemory.Cursor, error) {
	if expected.Stream == "" || len(expected.Stream) > 480 {
		return aimemory.Cursor{}, aimemory.ErrInvalidMemory
	}
	db, key, err := c.scoped(ctx, n)
	if err != nil {
		return aimemory.Cursor{}, err
	}
	var updated aimemory.Cursor
	err = db.Transaction(func(tx tenantdata.TenantDatabase) error {
		if err := ensureNativeNamespace(tx, n, key); err != nil {
			return err
		}
		if _, err := tenantdata.TenantRaw[struct{ ScopeKey string }](tx, `SELECT scope_key FROM ai_memory_namespaces WHERE tenant_id=? AND user_id=? AND scope_key=? FOR UPDATE`, n.UserID, key); err != nil {
			return err
		}
		rows, err := tenantdata.TenantRaw[struct{ Value []byte }](tx, `SELECT value FROM ai_memory_coordination WHERE tenant_id=? AND user_id=? AND scope_key=? AND key=?`, n.UserID, key, "kv:cursor:"+expected.Stream)
		if err != nil {
			return err
		}
		current := aimemory.Cursor{Stream: expected.Stream}
		if len(rows) > 0 {
			if err := json.Unmarshal(rows[0].Value, &current); err != nil {
				return err
			}
		}
		if current.Revision != expected.Revision || current.Position != expected.Position || next < current.Position {
			return aimemory.ErrRevisionConflict
		}
		if next == current.Position {
			updated = current
			return nil
		}
		updated = aimemory.Cursor{Stream: expected.Stream, Position: next, Revision: current.Revision + 1}
		raw, err := json.Marshal(updated)
		if err != nil {
			return err
		}
		return tenantdata.TenantExec(tx, `INSERT INTO ai_memory_coordination(tenant_id,user_id,scope_key,key,value,updated_at) VALUES (?,?,?,?,?,now()) ON CONFLICT (tenant_id,user_id,scope_key,key) DO UPDATE SET value=EXCLUDED.value,updated_at=now()`, n.UserID, key, "kv:cursor:"+expected.Stream, raw)
	})
	return updated, err
}
