package attachments

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/attachment"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/status"
	"github.com/yzxingtu2026/ainp/platform/framework/storage"
	"github.com/yzxingtu2026/ainp/platform/modules/system/attachments/jobs"
	"github.com/yzxingtu2026/ainp/platform/modules/system/attachments/model"
	"gorm.io/gorm"
)

// CreateGeneratedAudio accepts only supported, self-describing audio containers.
func (s *AttachmentService) CreateGeneratedAudio(ctx context.Context, id, name, contentType string, data []byte) (AttachmentView, error) {
	if _, _, err := tenantIdentity(ctx); err != nil {
		return AttachmentView{}, err
	}
	if len(data) == 0 || len(data) > attachment.DefaultAudioSizeBytes || contentType == "" || attachment.GeneratedAudioMIME(data) != contentType {
		return AttachmentView{}, errors.New("invalid generated audio")
	}
	return s.CreateGenerated(ctx, id, name, contentType, bytes.NewReader(data), int64(len(data)))
}

// CreateGenerated stores server-produced bytes as a normal tenant attachment.
// The caller owns the reader and must supply its known byte size.
func (s *AttachmentService) CreateGenerated(ctx context.Context, id, name, contentType string, body io.Reader, size int64) (AttachmentView, error) {
	actor := auth.MustFromContext(ctx)
	isAudio := strings.HasPrefix(contentType, "audio/")
	uploader := actor.Principal.Kind
	if isAudio {
		uploader = attachmentPrincipal(ctx).Kind
	}
	if id == "" {
		id = uuid.NewString()
	}
	repos, err := newAttachmentRepositories(ctx, s.db)
	if err != nil {
		return AttachmentView{}, err
	}
	if existing, err := repos.attachments.GetByID(id); err == nil {
		if (attachment.IsVideoMIME(contentType) || isAudio) && (existing.UploaderID != actor.PrincipalID || existing.UploaderKind != string(uploader) || existing.Status != status.AttachmentReady || existing.ContentType != contentType) {
			return AttachmentView{}, errors.New("generated media unavailable")
		}
		return toAttachmentView(existing), nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return AttachmentView{}, err
	}
	objectID := id
	var video aimodelruntime.VideoMetadata
	if isAudio || strings.HasPrefix(contentType, "video/") {
		objectID = "" // Concurrent media saves stage independent objects.
	}
	if strings.HasPrefix(contentType, "video/") {
		body, video, err = generatedVideoMetadata(body, size, contentType)
		if err != nil {
			return AttachmentView{}, err
		}
	}
	key, err := storage.BuildKey(storage.KeyParts{TenantID: actor.TenantID, Namespace: "attachments", ObjectID: objectID})
	if err != nil {
		return AttachmentView{}, err
	}
	hasher := sha256.New()
	info, err := s.store.Put(ctx, storage.PutRequest{Key: key, Body: io.TeeReader(body, hasher), Size: size, ContentType: contentType})
	if err != nil {
		return AttachmentView{}, err
	}
	now := time.Now().UTC()
	thumb := status.AttachmentThumbSkipped
	preview := status.AttachmentThumbSkipped
	if s.outbox != nil && attachment.IsThumbMediaMIME(contentType) {
		thumb = status.AttachmentThumbPending
	}
	if s.outbox != nil && attachment.IsImageMIME(contentType) {
		preview = status.AttachmentThumbPending
	}
	row := model.Attachment{
		ID: id, Provider: info.Provider, ObjectKey: key,
		VideoDurationMS: video.DurationMS, VideoWidth: video.Width, VideoHeight: video.Height,
		OriginalName: name, ContentType: contentType, Size: info.Size,
		SHA256: hex.EncodeToString(hasher.Sum(nil)), Status: status.AttachmentReady,
		UploaderID: actor.PrincipalID, UploaderKind: string(uploader),
		ClientSurface: actor.ClientSurface, Audience: actor.Audience,
		ThumbStatus: &thumb, ThumbUpdatedAt: &now, PreviewStatus: &preview, PreviewUpdatedAt: &now,
	}
	if thumb == status.AttachmentThumbPending {
		err = outbox.WithinTx(ctx, s.db, s.outbox, func(tx *gorm.DB, writer outbox.Writer) error {
			txRepos, repoErr := newAttachmentRepositories(ctx, tx)
			if repoErr != nil {
				return repoErr
			}
			if createErr := txRepos.attachments.Create(&row); createErr != nil {
				return createErr
			}
			_, appendErr := writer.Append(ctx, tx, outbox.AppendInput{EventType: jobs.EventAttachmentReadyV1, AggregateType: "attachment", AggregateID: row.ID, Payload: jobs.GenerateThumbPayload{AttachmentID: row.ID, ContentType: contentType}})
			return appendErr
		})
	} else {
		err = repos.attachments.Create(&row)
	}
	if err != nil {
		if isAudio || video.MediaType != "" {
			existing, lookupErr := repos.attachments.GetByID(id)
			if lookupErr == nil && existing.UploaderID == row.UploaderID && existing.UploaderKind == row.UploaderKind && existing.ContentType == contentType && existing.Status == status.AttachmentReady {
				if existing.ObjectKey != key {
					_ = s.store.Delete(ctx, key)
				}
				return toAttachmentView(existing), nil
			}
		}
		_ = s.store.Delete(ctx, key)
		return AttachmentView{}, err
	}
	return toAttachmentView(row), nil
}

// LookupGeneratedAudio checks the original owner even when the actor can manage
// other users' attachments. Recovery must never adopt someone else's output.
func (s *AttachmentService) LookupGeneratedAudio(ctx context.Context, id string) (*aimodelruntime.ContentPart, error) {
	tenant, user, err := tenantIdentity(ctx)
	if err != nil {
		return nil, err
	}
	repos, err := newAttachmentRepositories(ctx, s.db)
	if err != nil {
		return nil, err
	}
	row, err := repos.attachments.GetByID(id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if row.TenantID != tenant || row.Status != status.AttachmentReady || row.UploaderID != user || row.UploaderKind != string(attachmentPrincipal(ctx).Kind) {
		return nil, errors.New("generated audio unavailable")
	}
	if err := s.authorizeDownload(ctx, tenant, user, &row); err != nil {
		return nil, err
	}
	part := aimodelruntime.ContentPart{Type: aimodelruntime.PartOutputAudio, AudioAttachmentID: row.ID, AttachmentRevision: row.SHA256, Audio: &aimodelruntime.AudioMetadata{MediaType: row.ContentType, SizeBytes: row.Size}}
	if _, err := part.ProjectOutputAudio(); err != nil {
		return nil, err
	}
	return &part, nil
}
