package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/attachment"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/logging"
	"github.com/yzxingtu2026/ainp/platform/framework/status"
	"github.com/yzxingtu2026/ainp/platform/framework/storage"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/system/attachments/model"
)

const TypeGenerateModelPreview = "attachment.generate_model_preview"

func registerModelPreview(a *app.App) error {
	return a.Jobs.Register(job.Definition{
		Type: TypeGenerateModelPreview, SchemaVersion: 1, Queue: job.QueueFile,
		MaxAttempts: 5, Timeout: 90 * time.Second,
		Description: "Generate aspect-preserving model image preview",
	}, job.HandlerFunc{JobType: TypeGenerateModelPreview, Fn: makeModelPreviewHandler(a)})
}

func makeModelPreviewHandler(a *app.App) func(context.Context, job.Envelope, json.RawMessage, job.Reporter) error {
	return func(ctx context.Context, env job.Envelope, payload json.RawMessage, reporter job.Reporter) error {
		var p GenerateThumbPayload
		if json.Unmarshal(payload, &p) != nil || strings.TrimSpace(p.AttachmentID) == "" {
			return job.Permanent(errors.New("attachment_id required"))
		}
		if a.DB == nil || a.Storage == nil {
			return job.Permanent(errors.New("db or storage unavailable"))
		}
		ctx = auth.WithContext(ctx, &auth.Context{
			TenantID: env.TenantID, Realm: auth.NormalizeRealm(env.Realm),
			PrincipalID: env.ActorID, RequestID: env.CorrelationID,
			Authenticated: true, Client: "job",
		})
		tdb, err := tenant.TenantDB(ctx, a.DB)
		if err != nil {
			return job.Permanent(err)
		}
		rows, _ := tenant.NewTenantRepository[model.Attachment](tdb)
		row, err := rows.GetByID(p.AttachmentID)
		if err != nil {
			return job.Retryable(errors.New("database_read_failed"))
		}
		if row.Status != status.AttachmentReady {
			return job.Permanent(errors.New("attachment not ready"))
		}
		if !attachment.IsImageMIME(row.ContentType) || row.GetPreviewStatus() == status.AttachmentThumbSkipped {
			return nil
		}
		if row.GetPreviewStatus() == status.AttachmentThumbReady && row.PreviewObjectKey != "" && row.PreviewSourceSHA256 == row.SHA256 {
			return nil
		}
		_ = reporter.Progress(ctx, 20, "open")
		rc, _, err := a.Storage.Open(ctx, row.ObjectKey)
		if err != nil {
			return markPreviewFailed(ctx, a, row.ID, row.SHA256, thumbOperation("storage_open_failed", err))
		}
		preview, err := attachment.GenerateModelPreview(rc)
		_ = rc.Close()
		if err != nil {
			if ctx.Err() != nil {
				return job.Cancelled(ctx.Err())
			}
			return markPreviewFailed(ctx, a, row.ID, row.SHA256, err)
		}
		if ctx.Err() != nil {
			return job.Cancelled(ctx.Err())
		}
		_ = reporter.Progress(ctx, 70, "put")
		key, err := storage.BuildKey(storage.KeyParts{TenantID: row.TenantID, Namespace: "attachments"})
		if err != nil {
			return markPreviewFailed(ctx, a, row.ID, row.SHA256, thumbOperation("preview_key_failed", err))
		}
		info, err := a.Storage.Put(ctx, storage.PutRequest{Key: key, Body: bytes.NewReader(preview), Size: int64(len(preview)), ContentType: "image/jpeg"})
		if err != nil {
			return markPreviewFailed(ctx, a, row.ID, row.SHA256, thumbOperation("storage_put_failed", err))
		}
		now := time.Now().UTC()
		result := rows.Where("id = ? AND status = ? AND sha256 = ?", row.ID, status.AttachmentReady, row.SHA256).Updates(map[string]any{
			"preview_status": status.AttachmentThumbReady, "preview_object_key": info.Key,
			"preview_content_type": "image/jpeg", "preview_size": info.Size, "preview_source_sha256": row.SHA256,
			"preview_error": "", "preview_error_category": "", "preview_retryable": nil,
			"preview_updated_at": now, "updated_at": now,
		})
		if result.Error != nil || result.RowsAffected != 1 {
			_ = a.Storage.Delete(ctx, info.Key)
			if result.Error != nil {
				return job.Retryable(errors.New("database_update_failed"))
			}
			return job.Cancelled(errors.New("attachment revision changed"))
		}
		if row.PreviewObjectKey != "" && row.PreviewObjectKey != info.Key {
			_ = a.Storage.Delete(ctx, row.PreviewObjectKey)
		}
		_ = reporter.Progress(ctx, 100, "done")
		return nil
	}
}

func markPreviewFailed(ctx context.Context, a *app.App, id, sourceSHA string, cause error) error {
	category, retryable, disposition := ThumbJobDisposition(cause)
	if job.IsCancelled(disposition) {
		return disposition
	}
	message := "model preview generation failed"
	if typed, ok := attachment.AsThumbError(cause); ok {
		message = typed.SafeMessage()
	}
	tdb, err := tenant.TenantDB(ctx, a.DB)
	if err != nil {
		return job.Retryable(errors.New("database_context_failed"))
	}
	rows, _ := tenant.NewTenantRepository[model.Attachment](tdb)
	now := time.Now().UTC()
	result := rows.Where("id = ? AND status = ? AND sha256 = ?", id, status.AttachmentReady, sourceSHA).Updates(map[string]any{
		"preview_status": status.AttachmentThumbFailed, "preview_error": message,
		"preview_error_category": category, "preview_retryable": retryable,
		"preview_updated_at": now, "updated_at": now,
	})
	if result.Error != nil {
		return job.Retryable(errors.New("database_update_failed"))
	}
	logging.Info(ctx, "attachment model preview failed", "attachment_id", id, "error_category", category)
	return disposition
}

// RequeuePendingModelPreviews compensates lost delivery and retryable failures.
func RequeuePendingModelPreviews(ctx context.Context, a *app.App, limit int) (int, error) {
	if a == nil || a.DB == nil || a.Jobs == nil || !a.Jobs.Enabled || a.Jobs.Enqueuer == nil {
		return 0, nil
	}
	if limit <= 0 {
		limit = 50
	}
	if auth.MustFromContext(ctx).TenantID == "" {
		return 0, fmt.Errorf("tenant context required")
	}
	tdb, err := tenant.TenantDB(ctx, a.DB)
	if err != nil {
		return 0, err
	}
	rows, _ := tenant.NewTenantRepository[model.Attachment](tdb)
	pending, err := rows.Where("status = ? AND (preview_status = ? OR (preview_status = ? AND preview_retryable = TRUE))", status.AttachmentReady, status.AttachmentThumbPending, status.AttachmentThumbFailed).Order("updated_at ASC").List(0, limit)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, row := range pending {
		if !attachment.IsImageMIME(row.ContentType) {
			continue
		}
		_, err := a.Jobs.Enqueuer.Enqueue(ctx, job.EnqueueInput{
			Type:           TypeGenerateModelPreview,
			IdempotencyKey: "requeue:" + row.ID + ":" + TypeGenerateModelPreview + ":" + row.UpdatedAt.UTC().Format(time.RFC3339Nano),
			Payload:        GenerateThumbPayload{AttachmentID: row.ID, ContentType: row.ContentType},
		})
		if err == nil {
			n++
		}
	}
	return n, nil
}
