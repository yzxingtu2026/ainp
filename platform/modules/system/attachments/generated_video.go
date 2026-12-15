package attachments

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"

	mp4 "github.com/abema/go-mp4"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/attachment"
	"github.com/yzxingtu2026/ainp/platform/framework/status"
	"gorm.io/gorm"
)

func generatedVideoMetadata(body io.Reader, size int64, mime string) (io.Reader, aimodelruntime.VideoMetadata, error) {
	invalid := errors.New("invalid generated video container")
	v := aimodelruntime.VideoMetadata{SizeBytes: size, MediaType: mime}
	if size < 12 || size > attachment.DefaultVideoSizeBytes || (mime != "video/mp4" && mime != "video/quicktime") {
		return nil, v, invalid
	}
	source, ok := body.(io.ReadSeeker)
	if !ok {
		data, err := io.ReadAll(io.LimitReader(body, size+1))
		if err != nil || int64(len(data)) != size {
			return nil, v, invalid
		}
		source = bytes.NewReader(data)
	}
	end, err := source.Seek(0, io.SeekEnd)
	if err != nil || end != size {
		return nil, v, invalid
	}
	if _, err = source.Seek(0, io.SeekStart); err != nil {
		return nil, v, err
	}
	var header [12]byte
	if _, err = io.ReadFull(source, header[:]); err != nil || string(header[4:8]) != "ftyp" || (mime == "video/quicktime") != (string(header[8:]) == "qt  ") {
		return nil, v, invalid
	}
	boxes, err := mp4.ExtractBoxesWithPayload(source, nil, []mp4.BoxPath{{mp4.BoxTypeMoov(), mp4.BoxTypeMvhd()}, {mp4.BoxTypeMoov(), mp4.BoxTypeTrak(), mp4.BoxTypeTkhd()}})
	if err != nil {
		return nil, v, invalid
	}
	for _, box := range boxes {
		switch h := box.Payload.(type) {
		case *mp4.Mvhd:
			if h.Timescale > 0 && h.GetDuration() <= math.MaxInt64/1000 && !(h.GetVersion() == 0 && h.GetDuration() == math.MaxUint32) {
				v.DurationMS = int64(h.GetDuration() * 1000 / uint64(h.Timescale))
			}
		case *mp4.Tkhd:
			if v.Width == 0 && h.GetWidthInt() > 0 && h.GetHeightInt() > 0 {
				v.Width = int(h.GetWidthInt())
				v.Height = int(h.GetHeightInt())
			}
		}
	}
	if v.Width == 0 {
		return nil, v, invalid
	}
	_, err = source.Seek(0, io.SeekStart)
	return source, v, err
}

func (s *AttachmentService) LookupGeneratedVideo(ctx context.Context, id string) (*aimodelruntime.ContentPart, error) {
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
	if row.Status != status.AttachmentReady || row.TenantID != tenant || (row.ContentType != "video/mp4" && row.ContentType != "video/quicktime") {
		return nil, fmt.Errorf("generated video unavailable")
	}
	if err := s.authorizeDownload(ctx, tenant, user, &row); err != nil {
		return nil, err
	}
	return &aimodelruntime.ContentPart{
		Type: aimodelruntime.PartOutputVideo, VideoAttachmentID: row.ID, AttachmentRevision: row.SHA256,
		Video: &aimodelruntime.VideoMetadata{
			ThumbReady: row.GetThumbStatus() == status.AttachmentThumbReady && row.ThumbObjectKey != "",
			SizeBytes:  row.Size, MediaType: row.ContentType, DurationMS: row.VideoDurationMS,
			Width: row.VideoWidth, Height: row.VideoHeight,
		},
	}, nil
}
