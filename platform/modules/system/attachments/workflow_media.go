package attachments

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/status"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

// WorkflowMediaRef reads metadata only. Resolve still verifies the original
// bytes, dimensions and MIME immediately before the model sees an image.
func (s *AttachmentService) WorkflowMediaRef(ctx context.Context, id string) (workflow.MediaRef, error) {
	var ref workflow.MediaRef
	tenantID, userID, err := tenantIdentity(ctx)
	if err != nil {
		return ref, err
	}
	row, err := s.getOwned(ctx, tenantID, id)
	if err != nil || row.Status != status.AttachmentReady || row.SHA256 == "" || s.authorizeDownload(ctx, tenantID, userID, row) != nil {
		return ref, errors.New("附件不可用")
	}
	kind, _, _ := strings.Cut(row.ContentType, "/")
	if kind != "image" && kind != "video" && kind != "audio" {
		return ref, errors.New("需要媒体附件")
	}
	return workflow.MediaRef{AttachmentID: row.ID, Revision: row.SHA256, MediaType: kind, MIME: row.ContentType}, nil
}

// WorkflowInputMediaRef accepts any ready attachment the caller may read and
// reports its authoritative kind and byte size for manual input validation.
// Non image/video/audio content is reported as the generic "file" kind.
func (s *AttachmentService) WorkflowInputMediaRef(ctx context.Context, id string) (workflow.MediaInfo, error) {
	var info workflow.MediaInfo
	tenantID, userID, err := tenantIdentity(ctx)
	if err != nil {
		return info, err
	}
	row, err := s.getOwned(ctx, tenantID, id)
	if err != nil || row.Status != status.AttachmentReady || row.SHA256 == "" || s.authorizeDownload(ctx, tenantID, userID, row) != nil {
		return info, errors.New("附件不可用")
	}
	kind, _, _ := strings.Cut(row.ContentType, "/")
	if kind != "image" && kind != "video" && kind != "audio" {
		kind = "file"
	}
	return workflow.MediaInfo{
		MediaRef: workflow.MediaRef{AttachmentID: row.ID, Revision: row.SHA256, MediaType: kind, MIME: row.ContentType},
		Size:     row.Size,
	}, nil
}

// WorkflowDownload binds the revision check and the original-only transfer
// to the same ready row and AccessPolicy decision as download/prepare.
func (s *AttachmentService) WorkflowDownload(ctx context.Context, id, revision string) (workflow.MediaDelivery, error) {
	view, err := s.prepareDownload(ctx, attachmentDownloadPrepareRequest{ID: id, Variant: "original"}, revision, true)
	if err != nil {
		return workflow.MediaDelivery{}, err
	}
	a := view.Attachment
	kind, _, _ := strings.Cut(a.ContentType, "/")
	return workflow.MediaDelivery{
		MediaRef: workflow.MediaRef{AttachmentID: a.ID, Revision: a.SHA256, MediaType: kind, MIME: a.ContentType},
		MIMEType: a.ContentType, FileSize: a.Size, ThumbAvailable: a.ThumbStatus == string(status.AttachmentThumbReady),
		URL: view.DownloadURL + "?token=" + url.QueryEscape(view.Token), URLExpiresAt: view.ExpiresAt,
	}, nil
}
