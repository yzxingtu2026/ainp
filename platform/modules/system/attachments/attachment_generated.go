package attachments

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/status"
	"github.com/yzxingtu2026/ainp/platform/framework/storage"
	"github.com/yzxingtu2026/ainp/platform/modules/system/attachments/model"
	"gorm.io/gorm"
)

// CreateGenerated stores server-produced bytes as a normal tenant attachment.
// The caller owns the reader and must supply its known byte size.
func (s *AttachmentService) CreateGenerated(ctx context.Context, id, name, contentType string, body io.Reader, size int64) (AttachmentView, error) {
	actor := auth.MustFromContext(ctx)
	if id == "" {
		id = uuid.NewString()
	}
	repos, err := newAttachmentRepositories(ctx, s.db)
	if err != nil {
		return AttachmentView{}, err
	}
	if existing, err := repos.attachments.GetByID(id); err == nil {
		return toAttachmentView(existing), nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return AttachmentView{}, err
	}
	key, err := storage.BuildKey(storage.KeyParts{TenantID: actor.TenantID, Namespace: "attachments", ObjectID: id})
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
	row := model.Attachment{
		ID: id, Provider: info.Provider, ObjectKey: key,
		OriginalName: name, ContentType: contentType, Size: info.Size,
		SHA256: hex.EncodeToString(hasher.Sum(nil)), Status: status.AttachmentReady,
		UploaderID: actor.PrincipalID, UploaderKind: string(actor.Principal.Kind),
		ClientSurface: actor.ClientSurface, Audience: actor.Audience,
		ThumbStatus: &thumb, ThumbUpdatedAt: &now,
	}
	err = repos.attachments.Create(&row)
	if err != nil {
		_ = s.store.Delete(ctx, key)
		return AttachmentView{}, err
	}
	return toAttachmentView(row), nil
}
