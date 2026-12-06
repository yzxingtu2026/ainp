package access

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/audit"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/export"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"gorm.io/gorm"
)

const accountExportJobType = "export.account.v1"

// GeneratedAttachment persists server-produced bytes through the attachment service.
type GeneratedAttachment func(context.Context, string, string, string, io.Reader, int64) (string, error)

func RegisterAccountAsyncExport(a *app.App, svc *AccountService, save GeneratedAttachment) error {
	if a.Jobs == nil {
		return fmt.Errorf("account export: jobs runtime required")
	}
	if err := a.Jobs.Register(job.Definition{Type: accountExportJobType, SchemaVersion: 1, Queue: job.QueueFile, MaxAttempts: 3, Timeout: 30 * time.Minute, Description: "Export tenant accounts to attachment"}, job.HandlerFunc{JobType: accountExportJobType, Fn: func(ctx context.Context, env job.Envelope, payload json.RawMessage, reporter job.Reporter) error {
		var req accountExportRequest
		if err := json.Unmarshal(payload, &req); err != nil {
			return job.Permanent(err)
		}
		ctx = auth.WithContext(ctx, &auth.Context{TenantID: env.TenantID, Realm: auth.NormalizeRealm(env.Realm), PrincipalID: env.ActorID, Principal: env.Principal, ClientSurface: env.ClientSurface, Audience: env.Audience, RequestID: env.CorrelationID, Authenticated: true, Client: "job"})
		encoder, ok := a.Exporters.Get(req.Format)
		if !ok {
			return job.Permanent(fmt.Errorf("unknown format %q", req.Format))
		}
		columns, err := selectAccountColumns(req.VisibleColumns)
		if err != nil {
			return job.Permanent(err)
		}
		rows, count, err := svc.exportRows(ctx, req, columns)
		if err != nil {
			return err
		}
		_ = reporter.Progress(ctx, 10, "exporting")
		file, err := os.CreateTemp("", "ainp-export-*")
		if err != nil {
			return err
		}
		defer os.Remove(file.Name())
		defer file.Close()
		if err := encoder.Export(ctx, file, rows); err != nil {
			return err
		}
		info, err := file.Stat()
		if err != nil {
			return err
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return err
		}
		_ = reporter.Progress(ctx, 80, "saving")
		contentType := export.ContentType(encoder)
		attachmentID, err := save(ctx, env.ID, "账号列表."+req.Format, contentType, file, info.Size())
		if err != nil {
			return err
		}
		if err := reporter.SetResultRef(ctx, attachmentID); err != nil {
			return err
		}
		if a.Auditor != nil {
			if err := a.Auditor.Write(ctx, audit.Record{TenantID: env.TenantID, ActorID: env.ActorID, ActionID: "system.account_export_async", Permission: ActionAccountList, Result: "success", Summary: accountExportAuditSummary(req, *count)}); err != nil {
				return err
			}
		}
		if a.Outbox != nil {
			err = outbox.WithinTx(ctx, a.DB, a.Outbox.Writer, func(tx *gorm.DB, writer outbox.Writer) error {
				_, appendErr := writer.Append(ctx, tx, outbox.AppendInput{EventType: "notification.requested.v1", AggregateType: "attachment", AggregateID: attachmentID, Payload: map[string]any{
					"definition_key": "system.export_ready", "recipients": []map[string]any{{"type": "user", "id": env.ActorID}},
					"variables": map[string]any{"filename": "账号列表." + req.Format, "attachment_id": attachmentID},
					"locale":    "zh-CN", "idempotency_key": "export-ready:" + env.ID,
				}})
				return appendErr
			})
			if err != nil {
				return err
			}
		}
		return nil
	}}); err != nil {
		return err
	}
	return a.RegisterAction(action.Action{
		ID: "system.account_export_async",
		Handler: action.JSON(func(ctx context.Context, req accountExportRequest) (any, error) {
			if !a.Jobs.Enabled || a.Outbox == nil {
				return nil, errs.ValidationKey("common.validation_failed", "async export unavailable")
			}
			if _, ok := a.Exporters.Get(req.Format); !ok {
				return nil, errs.ValidationKey("common.validation_failed", "invalid format")
			}
			if _, err := selectAccountColumns(req.VisibleColumns); err != nil {
				return nil, err
			}
			run, err := a.Jobs.Enqueuer.Enqueue(ctx, job.EnqueueInput{Type: accountExportJobType, Payload: req})
			if err != nil {
				return nil, err
			}
			return map[string]any{"job_id": run.ID}, nil
		}),
		Meta: action.Metadata{Capability: "system", Permission: ActionAccountList, PermissionGroup: "system.account_management", Name: "异步导出账号列表", Description: "后台导出账号至附件并通知下载", AI: action.ExcludeFromAI(action.AIExcludePendingSafetyReview), HTTP: &action.HTTPMeta{Method: "POST", Path: "/api/v1/system/accounts/export/async"}},
	})
}
