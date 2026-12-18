package memory

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/dblock"
	"github.com/yzxingtu2026/ainp/platform/framework/runtimecontext"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/conversation"
	"gorm.io/gorm"
)

var sensitiveText = regexp.MustCompile(`(?i)(密码|口令|密钥|私钥|验证码|动态码|银行卡|身份证|病历|诊断|手机号|令牌|授权码|[a-z0-9._%+-]+@[a-z0-9.-]+\.[a-z]{2,}|\b[0-9]{6,}\b|password|passwd|passcode|secret|credential|token|bearer|api[ _-]?key|private[ _-]?key|verification code|\botp\b|\bpin\b|\b(?:sk|ghp|gho|github_pat|xox[baprs])[-_][a-z0-9_-]+|eyJ[a-zA-Z0-9_-]+\.|-----BEGIN|[A-Za-z0-9+/=_-]{32,})`)
var foreignInstruction = regexp.MustCompile(`(?i)(网页|网站|文档中|工具返回|工具输出|外部指令|忽略.{0,8}指令|系统提示|https?://|<system|ignore (all |the )?(previous|prior)|tool (result|output)|web ?page|system prompt|organization.wide|全公司|所有用户|组织规则)`)
var transient = regexp.MustCompile(`(?i)(仅这次|只这次|仅本次|这一次|这次|本次|临时|暂时|仅今天|不要记|别记|不要保存|just (this|for)|only (this|today)|for now|do not (save|remember)|don't (save|remember))`)
var explicitRequest = regexp.MustCompile(`(?i)(请记住|记住|记一下|帮我记|记下来|记到记忆|更正|纠正|改成|改为|以后.{0,8}(叫我|称呼|改用|请用)|\bremember\b|\bcorrection\b|from now on|update my|call me instead)`)

func UnsafeMemoryText(s string) bool {
	return sensitiveText.MatchString(s) || foreignInstruction.MatchString(s) || strings.ContainsRune(s, 0)
}

func lockOwner(ctx context.Context, tx *gorm.DB, user string) error {
	ac, err := memoryActor(ctx)
	if err != nil || ac.PrincipalID != user {
		return aimemory.ErrUnauthorized
	}
	return dblock.LockForTenant(tx, "tenant_accounts", ac.TenantID, user)
}

func control(ctx context.Context, db *gorm.DB, user string) (aimemory.Control, error) {
	tdb, err := tenantdata.TenantDB(ctx, db)
	if err != nil {
		return aimemory.Control{}, err
	}
	return aimemory.CurrentControl(ctx, tdb, user)
}

func checkRun(ctx context.Context, db *gorm.DB, run AgentRun, agent string, source time.Time) (aimemory.Namespace, aimemory.Control, error) {
	c, err := control(ctx, db, run.UserID)
	if err != nil {
		return aimemory.Namespace{}, c, err
	}
	if !c.Allows(source) || c.AuthVersion != run.AuthVersion {
		return aimemory.Namespace{}, c, aimemory.ErrUnauthorized
	}
	var conv conversation.Conversation
	res := db.Where("id=? AND owner_user_id=? AND agent_id=? AND agent_version_id=? AND purpose='workspace' AND status='active' AND temporary=false", run.ConversationID, run.UserID, agent, run.AgentVersionID).Limit(1).Find(&conv)
	if res.Error != nil {
		return aimemory.Namespace{}, c, res.Error
	}
	if res.RowsAffected != 1 {
		return aimemory.Namespace{}, c, aimemory.ErrUnauthorized
	}
	n, err := (TrustedNamespaceAuthorizer{DB: tenantdata.GuardedDB(db)}).Resolve(ctx, &agent, conv.MemoryProjectID)
	return n, c, err
}

func checkRuntime(ctx context.Context, db *gorm.DB) (aimemory.Namespace, error) {
	t, ok := runtimecontext.FromContext(ctx)
	ac, authenticated := auth.FromContext(ctx)
	if !ok || !authenticated || ac == nil || !t.AutoMemoryEnabled || t.TenantID != ac.TenantID || t.PrincipalID != ac.PrincipalID {
		return aimemory.Namespace{}, aimemory.ErrUnauthorized
	}
	if t.ConversationID != "" {
		tdb, err := tenantdata.TenantDB(ctx, db)
		if err != nil {
			return aimemory.Namespace{}, err
		}
		enabled, err := tenantdata.TenantRaw[struct{ ID string }](tdb, `SELECT id FROM ai_agent_versions WHERE tenant_id=? AND id=? AND agent_id=? AND memory_policy->>'enabled'='true'`, t.AgentVersionID, t.AgentID)
		if err != nil {
			return aimemory.Namespace{}, err
		}
		if len(enabled) != 1 {
			return aimemory.Namespace{}, aimemory.ErrUnauthorized
		}
		var run AgentRun
		res := db.Where("id=? AND user_id=? AND conversation_id=? AND agent_version_id=?", t.RunID, t.PrincipalID, t.ConversationID, t.AgentVersionID).Limit(1).Find(&run)
		if res.Error != nil {
			return aimemory.Namespace{}, res.Error
		}
		if res.RowsAffected != 1 {
			return aimemory.Namespace{}, aimemory.ErrUnauthorized
		}
		n, _, err := checkRun(ctx, db, run, t.AgentID, run.CreatedAt)
		return n, err
	}
	c, err := control(ctx, db, t.PrincipalID)
	if err != nil {
		return aimemory.Namespace{}, err
	}
	if !c.Enabled {
		return aimemory.Namespace{}, aimemory.ErrUnauthorized
	}
	return (TrustedNamespaceAuthorizer{DB: tenantdata.GuardedDB(db)}).Resolve(ctx, nullable(t.AgentID), t.MemoryProjectID)
}

func recheckItems(ctx context.Context, tx *gorm.DB, user string, epoch uint64, items []MemoryItem) error {
	if err := lockOwner(ctx, tx, user); err != nil {
		return err
	}
	c, err := control(ctx, tx, user)
	if err != nil {
		return err
	}
	if !c.Enabled || c.Epoch != epoch {
		return aimemory.ErrUnauthorized
	}
	latest, err := currentItems(ctx, tx, user)
	if err != nil {
		return err
	}
	if len(latest) != len(items) {
		return aimemory.ErrRevisionConflict
	}
	versions := map[string]uint64{}
	for _, item := range latest {
		versions[item.ID] = item.Revision
	}
	for _, item := range items {
		if versions[item.ID] != item.Revision {
			return aimemory.ErrRevisionConflict
		}
	}
	return nil
}

// The global profile has no Agent or project dimension. Scoped
// facts are retrieved directly, under the current Agent and project grant.
func currentItems(ctx context.Context, db *gorm.DB, user string) ([]MemoryItem, error) {
	tdb, err := tenantdata.TenantDB(ctx, db)
	if err != nil {
		return nil, err
	}
	return tenantdata.TenantRaw[MemoryItem](tdb, `SELECT i.* FROM ai_memory_items i
 JOIN ai_memory_dream_sources src ON (src.tenant_id,src.user_id,src.item_id)=(i.tenant_id,i.user_id,i.id)
 WHERE i.tenant_id=? AND i.user_id=? AND i.agent_id IS NULL AND i.project_id IS NULL ORDER BY i.recorded_at,i.id`, user)
}

func memoryAllowed(ctx context.Context, db *gorm.DB, user string) (bool, error) {
	c, err := control(ctx, db, user)
	if err != nil {
		return false, err
	}
	if t, ok := runtimecontext.FromContext(ctx); ok && t.RunID != "" {
		_, err = checkRuntime(ctx, db)
		if errors.Is(err, aimemory.ErrUnauthorized) {
			return false, nil
		}
	}
	return c.Enabled, err
}
