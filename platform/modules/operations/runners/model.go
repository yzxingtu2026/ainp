package runners

import (
	"sync"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
)

type Token struct {
	CanCollect bool       `gorm:"-" json:"can_collect"`
	ID         string     `gorm:"primaryKey" json:"id"`
	TenantID   string     `gorm:"not null" json:"-"`
	Name       string     `json:"name"`
	CreatedBy  string     `json:"-"`
	TokenHash  *string    `json:"-"`
	Prefix     string     `json:"prefix"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	RevokedAt  *time.Time `json:"revoked_at"`
}

func (Token) TableName() string { return "sandbox_runner_tokens" }

type Runner struct {
	ID              string     `gorm:"primaryKey" json:"id"`
	TenantID        string     `gorm:"not null" json:"-"`
	TokenID         string     `json:"-"`
	Name            string     `json:"name"`
	ProtocolVersion int        `json:"protocol_version"`
	Capacity        int        `json:"capacity"`
	Labels          []string   `gorm:"serializer:json;type:jsonb" json:"labels"`
	Status          string     `json:"status"`
	CreatedAt       time.Time  `json:"created_at"`
	LastHeartbeatAt time.Time  `json:"last_heartbeat_at"`
	RevokedAt       *time.Time `json:"revoked_at"`
}

func (Runner) TableName() string { return "sandbox_runners" }

var registerModels = sync.OnceValue(func() error {
	for _, model := range []any{Token{}, Runner{}, Job{}, JobEvent{}} {
		if err := tenant.DefaultRegistry.Register(model, tenant.ModelOptions{Kind: tenant.TenantOwned, InjectOnCreate: true, SystemAccess: true}); err != nil {
			return err
		}
	}
	return nil
})
