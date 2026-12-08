package setup

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/idempotency"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/logging"
	"github.com/yzxingtu2026/ainp/platform/framework/mcpserver"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/status"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/migrations"
	"github.com/yzxingtu2026/ainp/platform/modules/system/model"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

const (
	SeedTenantID  = "tenant_demo"
	SeedAccountID = "user_admin"
	SeedRoleID    = "role_admin"
	SeedUsername  = "admin"
	SeedPassword  = "Admin@123"
)

// AutoMigrate 系统域表（开发期 AutoMigrate；正式环境建议版本化迁移）。
func AutoMigrate(db *gorm.DB) error {
	legacySchema := !db.Migrator().HasTable("tenant_accounts") &&
		db.Migrator().HasTable("users") && db.Migrator().HasColumn("users", "password_hash") && db.Migrator().HasColumn("users", "auth_version") &&
		db.Migrator().HasTable("user_roles") && db.Migrator().HasColumn("user_roles", "user_id") &&
		db.Migrator().HasTable("auth_identities") && db.Migrator().HasColumn("auth_identities", "user_id") &&
		db.Migrator().HasTable("auth_sessions") && db.Migrator().HasColumn("auth_sessions", "user_id")
	legacyPartial := db.Migrator().HasTable("tenant_accounts") && !db.Migrator().HasTable("tenant_account_roles") &&
		db.Migrator().HasTable("user_roles") && db.Migrator().HasColumn("auth_sessions", "user_id")
	if legacySchema || legacyPartial {
		return fmt.Errorf("legacy tenant account schema detected; run versioned migrations before AutoMigrate")
	}
	// Existing development databases may contain Account sessions. Apply the
	// idempotent backfill before GORM adds the new NOT NULL columns.
	if db.Migrator().HasTable("auth_sessions") {
		if err := applyPrincipalSessionSchema(db); err != nil {
			return err
		}
	}
	if db.Migrator().HasTable("notification_requests") {
		if err := applyNotificationPrincipalSchema(db); err != nil {
			return err
		}
	}
	if db.Migrator().HasTable("mcp_oauth_grants") && db.Migrator().HasTable("mcp_action_confirmations") {
		if err := applyMCPPrincipalSchema(db); err != nil {
			return err
		}
	}
	if err := db.AutoMigrate(
		&tenant.Tenant{},
		&model.TenantAccount{},
		&model.AuthIdentity{},
		&model.AuthSession{},
		&model.AuthRefreshTokenUse{},
		&model.AuthChallenge{},
		&model.WebSocketHandshakeGrant{},
		&model.Role{},
		&model.RolePermission{},
		&model.AccountRole{},
	); err != nil {
		return err
	}
	// Fresh AutoMigrate databases also need the versioned check constraints.
	if err := applyPrincipalSessionSchema(db); err != nil {
		return err
	}
	if err := ensureAccountConstraints(db); err != nil {
		return err
	}
	// Registered tenant-owned models require an explicit schema-installation exit.
	migrationDB, err := tenant.MigrationDB(db)
	if err != nil {
		return err
	}
	if err := migrationDB.AutoMigrate(&model.TenantSettingValue{}, &model.UserSettingValue{}, &model.Attachment{}, &model.AttachmentLink{}); err != nil {
		return err
	}
	if err := outbox.AutoMigrate(db); err != nil {
		return err
	}
	if err := job.AutoMigrate(db); err != nil {
		return err
	}
	if err := idempotency.AutoMigrate(db); err != nil {
		return err
	}
	if err := mcpserver.AutoMigrate(db); err != nil {
		return err
	}
	if err := ensureActivationStatusConstraints(db); err != nil {
		return err
	}
	if err := ensureAuthVersionConstraint(db); err != nil {
		return err
	}
	if err := ensureAttachmentStatusConstraint(migrationDB); err != nil {
		return err
	}
	if err := ensureAttachmentThumbStatusConstraint(migrationDB); err != nil {
		return err
	}
	if err := ensureAttachmentPreviewStatusConstraint(migrationDB); err != nil {
		return err
	}
	return nil
}

func ensureAttachmentPreviewStatusConstraint(db *gorm.DB) error {
	if err := db.Exec(`UPDATE attachments SET preview_status = NULL WHERE preview_status = ''`).Error; err != nil {
		return err
	}
	return db.Exec(`ALTER TABLE attachments DROP CONSTRAINT IF EXISTS ck_attachments_preview_status;
ALTER TABLE attachments ADD CONSTRAINT ck_attachments_preview_status CHECK (preview_status IS NULL OR preview_status IN ('pending','ready','failed','skipped'))`).Error
}

func applyPrincipalSessionSchema(db *gorm.DB) error {
	migration, err := migrations.Find(58)
	if err != nil {
		return fmt.Errorf("load principal session migration: %w", err)
	}
	if err := db.Exec(migration.SQL).Error; err != nil {
		return fmt.Errorf("apply principal session migration: %w", err)
	}
	return nil
}

func applyNotificationPrincipalSchema(db *gorm.DB) error {
	migration, err := migrations.Find(63)
	if err != nil {
		return fmt.Errorf("load notification principal context migration: %w", err)
	}
	if err := db.Exec(migration.SQL).Error; err != nil {
		return fmt.Errorf("apply notification principal context migration: %w", err)
	}
	return nil
}

func applyMCPPrincipalSchema(db *gorm.DB) error {
	migration, err := migrations.Find(64)
	if err != nil {
		return fmt.Errorf("load MCP principal context migration: %w", err)
	}
	if err := db.Exec(migration.SQL).Error; err != nil {
		return fmt.Errorf("apply MCP principal context migration: %w", err)
	}
	return nil
}

func ensureAccountConstraints(db *gorm.DB) error {
	if err := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS ux_tenant_accounts_tenant_id ON tenant_accounts (tenant_id, id);
CREATE UNIQUE INDEX IF NOT EXISTS ux_roles_tenant_id ON roles (tenant_id, id)`).Error; err != nil {
		return err
	}
	for _, spec := range []struct {
		table, name, definition string
	}{
		{"tenant_account_roles", "fk_tenant_account_roles_account_tenant", "FOREIGN KEY (tenant_id, account_id) REFERENCES tenant_accounts (tenant_id, id) ON DELETE RESTRICT"},
		{"tenant_account_roles", "fk_tenant_account_roles_role_tenant", "FOREIGN KEY (tenant_id, role_id) REFERENCES roles (tenant_id, id) ON DELETE RESTRICT"},
		{"auth_identities", "fk_auth_identities_account_tenant", "FOREIGN KEY (tenant_id, account_id) REFERENCES tenant_accounts (tenant_id, id) ON DELETE RESTRICT"},
		{"auth_sessions", "fk_auth_sessions_account_tenant", "FOREIGN KEY (tenant_id, account_id) REFERENCES tenant_accounts (tenant_id, id) ON DELETE RESTRICT"},
	} {
		statement := fmt.Sprintf(`DO $$ BEGIN
IF NOT EXISTS (
  SELECT 1 FROM pg_constraint WHERE conrelid = '%s'::regclass AND conname = '%s'
) THEN
  ALTER TABLE %s ADD CONSTRAINT %s %s;
END IF;
END $$`, spec.table, spec.name, spec.table, spec.name, spec.definition)
		if err := db.Exec(statement).Error; err != nil {
			return err
		}
	}
	return nil
}

func ensureAttachmentStatusConstraint(db *gorm.DB) error {
	var invalid int64
	if err := db.Model(&model.Attachment{}).Where("status NOT IN ?", []status.AttachmentStatus{
		status.AttachmentPending, status.AttachmentReady, status.AttachmentDeleting, status.AttachmentDeleted, status.AttachmentFailed,
	}).Count(&invalid).Error; err != nil {
		return err
	}
	if invalid > 0 {
		return fmt.Errorf("attachments contains %d invalid status values", invalid)
	}
	return db.Exec(`ALTER TABLE attachments DROP CONSTRAINT IF EXISTS ck_attachments_status;
ALTER TABLE attachments ADD CONSTRAINT ck_attachments_status CHECK (status IN ('pending','ready','deleting','deleted','failed'))`).Error
}

func ensureAttachmentThumbStatusConstraint(db *gorm.DB) error {
	// Normalize legacy empty string to NULL (CHECK forbids '').
	if err := db.Exec(`UPDATE attachments SET thumb_status = NULL WHERE thumb_status = ''`).Error; err != nil {
		return err
	}
	var invalid int64
	if err := db.Model(&model.Attachment{}).Where("thumb_status IS NOT NULL AND thumb_status NOT IN ?", []status.AttachmentThumbStatus{
		status.AttachmentThumbPending, status.AttachmentThumbReady, status.AttachmentThumbFailed, status.AttachmentThumbSkipped,
	}).Count(&invalid).Error; err != nil {
		return err
	}
	if invalid > 0 {
		return fmt.Errorf("attachments contains %d invalid thumb_status values", invalid)
	}
	return db.Exec(`ALTER TABLE attachments DROP CONSTRAINT IF EXISTS ck_attachments_thumb_status;
ALTER TABLE attachments ADD CONSTRAINT ck_attachments_thumb_status CHECK (thumb_status IS NULL OR thumb_status IN ('pending','ready','failed','skipped'))`).Error
}

func ensureAuthVersionConstraint(db *gorm.DB) error {
	var invalid int64
	if err := db.Model(&model.TenantAccount{}).Where("auth_version < 1").Count(&invalid).Error; err != nil {
		return err
	}
	if invalid > 0 {
		return fmt.Errorf("tenant_accounts contains %d invalid auth_version values", invalid)
	}
	return db.Exec("ALTER TABLE tenant_accounts DROP CONSTRAINT IF EXISTS ck_tenant_accounts_auth_version; ALTER TABLE tenant_accounts ADD CONSTRAINT ck_tenant_accounts_auth_version CHECK (auth_version > 0)").Error
}

func ensureActivationStatusConstraints(db *gorm.DB) error {
	for _, spec := range []struct{ table, name string }{
		{"tenants", "ck_tenants_activation_status"},
		{"tenant_accounts", "ck_tenant_accounts_activation_status"},
		{"roles", "ck_roles_activation_status"},
	} {
		var invalid int64
		if err := db.Table(spec.table).Where("status NOT IN ?", []status.ActivationStatus{status.ActivationEnabled, status.ActivationDisabled}).Count(&invalid).Error; err != nil {
			return err
		}
		if invalid > 0 {
			return fmt.Errorf("%s contains %d invalid activation status values", spec.table, invalid)
		}
		statement := fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT IF EXISTS %s; ALTER TABLE %s ADD CONSTRAINT %s CHECK (status IN ('enabled', 'disabled'))", spec.table, spec.name, spec.table, spec.name)
		if err := db.Exec(statement).Error; err != nil {
			return err
		}
	}
	return nil
}

// SeedDemo 幂等写入演示租户 / 管理员 / 角色权限。
// 如果数据库中已存在任何租户（如安装向导创建），则跳过种子数据。
func SeedDemo(ctx context.Context, db *gorm.DB) error {
	var count int64
	if err := db.WithContext(ctx).Model(&tenant.Tenant{}).Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		logging.Info(ctx, "system seed already present, skip")
		return nil
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(SeedPassword), bcrypt.DefaultCost)
	if err != nil {
		return err
	}

	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&tenant.Tenant{
			ID:     SeedTenantID,
			Name:   "演示租户",
			Status: status.ActivationEnabled,
		}).Error; err != nil {
			return err
		}

		if err := tx.Create(&model.TenantAccount{
			ID:           SeedAccountID,
			TenantID:     SeedTenantID,
			Username:     SeedUsername,
			PasswordHash: string(hash),
			DisplayName:  "系统管理员",
			Status:       status.ActivationEnabled,
		}).Error; err != nil {
			return err
		}

		if err := tx.Create(&model.Role{
			ID:        SeedRoleID,
			TenantID:  SeedTenantID,
			Code:      "admin",
			Name:      "管理员",
			Status:    status.ActivationEnabled,
			IsBuiltin: true,
		}).Error; err != nil {
			return err
		}

		if err := tx.Create(&model.AccountRole{
			ID:        uuid.NewString(),
			TenantID:  SeedTenantID,
			AccountID: SeedAccountID,
			RoleID:    SeedRoleID,
		}).Error; err != nil {
			return err
		}

		logging.Info(ctx, "system seed created",
			"tenant_id", SeedTenantID,
			"username", SeedUsername,
		)
		return nil
	})
}
