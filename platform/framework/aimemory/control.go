package aimemory

import (
	"context"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
)

// Control is read from the current transaction. A cached RuntimeContext or a
// queued job alone never authorizes access.
type Control struct {
	Enabled     bool
	Epoch       uint64
	Cutoff      *time.Time
	AuthVersion uint64
}

func CurrentControl(ctx context.Context, db tenant.TenantDatabase, user string) (Control, error) {
	ac, ok := auth.FromContext(ctx)
	if !ok || ac == nil || !ac.Authenticated || ac.Realm != auth.RealmTenant || user == "" || user != ac.PrincipalID {
		return Control{}, ErrUnauthorized
	}
	rows, err := tenant.TenantRaw[Control](db, `SELECT a.memory_epoch AS epoch,a.memory_cutoff AS cutoff,a.auth_version,
 COALESCE((p.value_json->>'auto_memory_enabled')::boolean,true) AS enabled
 FROM tenant_accounts a LEFT JOIN user_setting_values p ON p.tenant_id=a.tenant_id AND p.account_id=a.id AND p.setting_key='profile.runtime_preferences'
 WHERE a.tenant_id=? AND a.id=? AND a.status='enabled'`, user)
	if err != nil {
		return Control{}, err
	}
	if len(rows) != 1 {
		return Control{}, ErrUnauthorized
	}
	return rows[0], nil
}

func (c Control) Allows(source time.Time) bool {
	return c.Enabled && (c.Cutoff == nil || source.After(*c.Cutoff))
}

// ProfileSQL rejects a whole stale projection, including while a rebuild is
// queued. A global profile may not convey agent- or project-private facts.
const ProfileSQL = `SELECT p.profile_json,p.source_revision,p.source_items_json,p.updated_at FROM ai_memory_current_profiles p
 WHERE p.tenant_id=? AND p.user_id=? AND p.agent_id IS NULL AND p.status='ready'
 AND NOT EXISTS (SELECT 1 FROM user_setting_values u WHERE u.tenant_id=p.tenant_id AND u.account_id=p.user_id AND u.setting_key='profile.runtime_preferences' AND u.value_json->>'auto_memory_enabled'='false')
 AND NOT EXISTS (SELECT 1 FROM jsonb_array_elements(p.source_items_json) r WHERE NOT EXISTS (
 SELECT 1 FROM ai_memory_items i WHERE i.tenant_id=p.tenant_id AND i.user_id=p.user_id AND i.id=r->>'id' AND i.revision=(r->>'revision')::bigint
 AND EXISTS (SELECT 1 FROM ai_memory_dream_sources s WHERE (s.tenant_id,s.user_id,s.item_id)=(i.tenant_id,i.user_id,i.id))
 AND i.status='active' AND i.agent_id IS NULL AND i.project_id IS NULL AND i.sensitivity='normal'
 AND (i.valid_from IS NULL OR i.valid_from<=now()) AND (i.valid_to IS NULL OR i.valid_to>now()) AND (i.expires_at IS NULL OR i.expires_at>now())))
 ORDER BY p.source_revision DESC LIMIT 1`
