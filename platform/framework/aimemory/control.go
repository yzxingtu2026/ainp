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
	Enabled           bool
	AutoLearning      bool
	HistoryEnabled    bool
	ExperienceEnabled bool
	WriteCutoff       *time.Time
	HistoryCutoff     *time.Time
	Epoch             uint64
	Cutoff            *time.Time
	AuthVersion       uint64
}

func CurrentControl(ctx context.Context, db tenant.TenantDatabase, user string) (Control, error) {
	ac, ok := auth.FromContext(ctx)
	if !ok || ac == nil || !ac.Authenticated || ac.Realm != auth.RealmTenant || user == "" || user != ac.PrincipalID {
		return Control{}, ErrUnauthorized
	}
	rows, err := tenant.TenantRaw[Control](db, `SELECT a.memory_epoch AS epoch,greatest(a.memory_cutoff,a.memory_access_cutoff) AS cutoff,a.auth_version,
 a.memory_write_cutoff AS write_cutoff,greatest(a.memory_history_cutoff,a.memory_cutoff,a.memory_access_cutoff) AS history_cutoff,
 COALESCE((p.value_json->>'auto_memory_enabled')::boolean,true) AND COALESCE((policy.value_json->>'enabled')::boolean,true) AS enabled,
 COALESCE((p.value_json->>'history_reference_enabled')::boolean,true) AND NOT COALESCE((policy.value_json->>'disable_history_reference')::boolean,false) AS history_enabled,
 NOT COALESCE((policy.value_json->>'disable_auto_learning')::boolean,false) AS auto_learning,
 NOT COALESCE((policy.value_json->>'disable_experience')::boolean,false) AS experience_enabled
 FROM tenant_accounts a LEFT JOIN user_setting_values p ON p.tenant_id=a.tenant_id AND p.account_id=a.id AND p.setting_key='profile.runtime_preferences'
 LEFT JOIN tenant_setting_values policy ON policy.tenant_id=a.tenant_id AND policy.setting_key='ai.memory_policy'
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
const profileSelect = `SELECT p.profile_json,p.source_revision,p.source_items_json,p.updated_at FROM ai_memory_current_profiles p
 WHERE p.tenant_id=? AND p.user_id=? AND p.agent_id IS NULL AND p.status='ready'`
const ManagedProfileSQL = profileSelect + profileSources
const ProfileSQL = profileSelect + ` AND NOT EXISTS (SELECT 1 FROM tenant_setting_values s WHERE s.tenant_id=p.tenant_id AND s.setting_key='ai.memory_policy' AND s.value_json->>'enabled'='false')
 AND NOT EXISTS (SELECT 1 FROM user_setting_values u WHERE u.tenant_id=p.tenant_id AND u.account_id=p.user_id AND u.setting_key='profile.runtime_preferences' AND u.value_json->>'auto_memory_enabled'='false')
` + profileSources
const profileSources = ` AND NOT EXISTS (SELECT 1 FROM jsonb_array_elements(p.source_items_json) r WHERE NOT EXISTS (
 SELECT 1 FROM ai_memory_items i WHERE i.tenant_id=p.tenant_id AND i.user_id=p.user_id AND i.id=r->>'id' AND i.revision=(r->>'revision')::bigint
 AND EXISTS (SELECT 1 FROM ai_memory_dream_sources s WHERE (s.tenant_id,s.user_id,s.item_id)=(i.tenant_id,i.user_id,i.id))
 AND i.status='active' AND i.agent_id IS NULL AND i.project_id IS NULL AND i.sensitivity='normal'
 AND (i.valid_from IS NULL OR i.valid_from<=now()) AND (i.valid_to IS NULL OR i.valid_to>now()) AND (i.expires_at IS NULL OR i.expires_at>now())))
 ORDER BY p.source_revision DESC LIMIT 1`
