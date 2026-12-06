package access

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/audit"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/export"
	"github.com/yzxingtu2026/ainp/platform/framework/logging"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/system/access/model"
)

type accountExportRequest struct {
	accountListRequest
	Format         string   `json:"format" validate:"required"`
	VisibleColumns []string `json:"visible_columns,omitempty" validate:"omitempty,dive,required"`
}

func (r accountExportRequest) Validate(ctx context.Context) error {
	return r.accountListRequest.Validate(ctx)
}

var accountExportColumns = []export.ExportColumn{
	{Header: "用户名", Field: "username"},
	{Header: "显示名称", Field: "display_name"},
	{Header: "状态", Field: "status"},
	{Header: "角色", Field: "roles"},
	{Header: "创建时间", Field: "created_at", Formatter: formatExportTime},
	{Header: "更新时间", Field: "updated_at", Formatter: formatExportTime},
}

func formatExportTime(value any) any {
	if date, ok := value.(time.Time); ok {
		return date.Format("2006-01-02 15:04:05")
	}
	return value
}

func selectAccountColumns(visible []string) ([]export.ExportColumn, error) {
	if visible == nil {
		return accountExportColumns, nil
	}
	if len(visible) == 0 {
		return nil, errs.ValidationKey("common.validation_failed", "visible_columns cannot be empty")
	}
	available := make(map[string]export.ExportColumn, len(accountExportColumns))
	for _, column := range accountExportColumns {
		available[column.Field] = column
	}
	seen := make(map[string]bool, len(visible))
	selected := make([]export.ExportColumn, 0, len(visible))
	for _, field := range visible {
		column, ok := available[field]
		if !ok || seen[field] {
			return nil, errs.ValidationKey("common.validation_failed", "invalid visible_columns")
		}
		selected = append(selected, column)
		seen[field] = true
	}
	return selected, nil
}

type accountCursor struct {
	Value string `json:"value"`
	ID    string `json:"id"`
}

func (s *AccountService) exportRows(ctx context.Context, req accountExportRequest, columns []export.ExportColumn) (export.RowIterator, *int64, error) {
	if _, _, err := tenantIdentity(ctx); err != nil {
		return nil, nil, err
	}
	tdb, err := tenant.TenantDB(ctx, s.db)
	if err != nil {
		return nil, nil, err
	}
	field, direction := "u.created_at", "ASC"
	switch req.SortBy {
	case "username":
		field = "u.username"
	case "created_at", "":
	default:
		return nil, nil, errs.ValidationKey("common.validation_failed", "invalid sort_by")
	}
	if req.SortDir == "desc" {
		direction = "DESC"
	}
	keyword, roleID := strings.TrimSpace(req.Keyword), strings.TrimSpace(req.RoleID)
	like := "%" + keyword + "%"
	var count int64
	iterator := &export.BatchIterator{
		Fields: columns, BatchSize: 500,
		Fetch: func(ctx context.Context, cursor string, limit int) ([]map[string]any, string, error) {
			if err := ctx.Err(); err != nil {
				return nil, "", err
			}
			where := `SELECT u.* FROM tenant_accounts u WHERE u.tenant_id = ?
AND (? = '' OR u.username ILIKE ? OR u.display_name ILIKE ?)
AND (? = '' OR u.status = ?)
AND (? = '' OR EXISTS (SELECT 1 FROM tenant_account_roles ur WHERE ur.tenant_id = u.tenant_id AND ur.account_id = u.id AND ur.role_id = ?))`
			args := []any{keyword, like, like, req.Status, req.Status, roleID, roleID}
			if cursor != "" {
				var previous accountCursor
				if err := json.Unmarshal([]byte(cursor), &previous); err != nil {
					return nil, "", err
				}
				operator := ">"
				if direction == "DESC" {
					operator = "<"
				}
				where += fmt.Sprintf(" AND (%s %s ? OR (%s = ? AND u.id > ?))", field, operator, field)
				args = append(args, previous.Value, previous.Value, previous.ID)
			}
			query := where + fmt.Sprintf(" ORDER BY %s %s, u.id ASC LIMIT ?", field, direction)
			args = append(args, limit)
			accounts, err := tenant.TenantRaw[model.TenantAccount](tdb, query, args...)
			if err != nil {
				return nil, "", errs.Wrap(errs.CodeInternal, "export accounts failed", err)
			}
			roleMap, err := s.loadAccountRoles(tdb, accountIDs(accounts))
			if err != nil {
				return nil, "", err
			}
			out := make([]map[string]any, 0, len(accounts))
			for _, account := range accounts {
				view := accountView(account, roleMap[account.ID])
				roleNames := make([]string, 0, len(view.Roles))
				for _, role := range view.Roles {
					roleNames = append(roleNames, role.Name)
				}
				out = append(out, map[string]any{
					"username": view.Username, "display_name": view.DisplayName,
					"status": string(view.Status), "roles": strings.Join(roleNames, ", "),
					"created_at": view.CreatedAt, "updated_at": view.UpdatedAt,
				})
			}
			count += int64(len(out))
			if len(accounts) == 0 {
				return out, "", nil
			}
			last := accounts[len(accounts)-1]
			value := last.CreatedAt.Format(time.RFC3339Nano)
			if field == "u.username" {
				value = last.Username
			}
			next, _ := json.Marshal(accountCursor{Value: value, ID: last.ID})
			return out, string(next), nil
		},
	}
	return iterator, &count, nil
}

func RegisterAccountExportAction(a *app.App, svc *AccountService) error {
	if err := a.RegisterAction(action.Action{
		ID: "system.account_export",
		Handler: action.JSON(func(ctx context.Context, req accountExportRequest) (any, error) {
			encoder, ok := a.Exporters.Get(req.Format)
			if !ok {
				return nil, errs.ValidationKey("common.validation_failed", "invalid format")
			}
			columns, err := selectAccountColumns(req.VisibleColumns)
			if err != nil {
				return nil, err
			}
			rows, count, err := svc.exportRows(ctx, req, columns)
			if err != nil {
				return nil, err
			}
			contentType := export.ContentType(encoder)
			return action.BinaryResult{
				ContentType: contentType, Filename: "账号列表." + req.Format,
				Write: func(ctx context.Context, output io.Writer) error {
					err := encoder.Export(ctx, output, rows)
					actor := auth.MustFromContext(ctx)
					result := "success"
					if err != nil {
						result = "failure"
					}
					if a.Auditor != nil {
						if auditErr := a.Auditor.Write(ctx, audit.Record{TenantID: actor.TenantID, ActorID: actor.PrincipalID, ActionID: "system.account_export", Permission: ActionAccountList, Result: result, Summary: accountExportAuditSummary(req, *count)}); auditErr != nil {
							logging.Warn(ctx, "account export audit failed", "error", auditErr)
						}
					}
					return err
				},
			}, nil
		}),
		Meta: action.Metadata{Capability: "system", Permission: ActionAccountList, PermissionGroup: "system.account_management", Name: "导出账号列表", Description: "按当前租户筛选和排序导出账号", Audit: boolPtr(true), AI: action.ExcludeFromAI(action.AIExcludePendingSafetyReview), HTTP: &action.HTTPMeta{Method: "POST", Path: "/api/v1/system/accounts/export"}},
	}); err != nil {
		return err
	}
	return a.RegisterAction(action.Action{
		ID: "system.account_export_options",
		Handler: func(_ context.Context, _ json.RawMessage) (any, error) {
			return map[string]any{"formats": a.Exporters.Formats(), "async_enabled": a.Jobs != nil && a.Jobs.Enabled && a.Outbox != nil}, nil
		},
		Meta: action.Metadata{Capability: "system", Permission: ActionAccountList, PermissionGroup: "system.account_management", Name: "账号导出选项", Description: "获取可用导出格式和执行模式", AI: action.ExcludeFromAI(action.AIExcludePendingSafetyReview), HTTP: &action.HTTPMeta{Method: "POST", Path: "/api/v1/system/accounts/export/options"}},
	})
}

func boolPtr(value bool) *bool { return &value }

func accountExportAuditSummary(req accountExportRequest, count int64) string {
	summary := fmt.Sprintf("format=%s keyword=%q status=%q role_id=%q sort=%s/%s rows=%d", req.Format, req.Keyword, req.Status, req.RoleID, req.SortBy, req.SortDir, count)
	chars := []rune(summary)
	if len(chars) > 500 {
		return string(chars[:500])
	}
	return summary
}
