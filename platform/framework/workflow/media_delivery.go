package workflow

import (
	"context"
	"net/url"
	"strings"
	"time"
)

// MediaDelivery is a sensitive response, never a node output or a graph value.
type MediaDelivery struct {
	MediaRef
	MIMEType             string     `json:"mime_type" title:"原文件 MIME 类型"`
	FileSize             int64      `json:"file_size" title:"原文件大小（字节）"`
	URL                  string     `json:"url" title:"原文件临时下载地址"`
	URLExpiresAt         string     `json:"url_expires_at" title:"原文件链接过期时间"`
	OriginalURL          *string    `json:"original_url" nullable:"true" title:"供应商原始地址"`
	OriginalURLExpiresAt *time.Time `json:"original_url_expires_at" nullable:"true" title:"供应商地址过期时间"`
	OriginalURLReason    string     `json:"original_url_reason" title:"供应商地址可用性说明"`
	ThumbAvailable       bool       `json:"thumb_available" title:"已有缩略图或视频封面"`
}

type MediaDownload func(ctx context.Context, id, revision string) (MediaDelivery, error)

// OriginalURLProvider is optional. Only a trusted protocol implementation
// capable of reissuing a source for the authorized tenant + immutable revision
// may opt in. Never derive a source from node arguments or a stored URL.
type OriginalURLProvider interface {
	OriginalImageURL(context.Context, MediaRef) (address string, expires time.Time, allowed bool)
}

func (d *MediaDelivery) ResolveOriginal(ctx context.Context, provider OriginalURLProvider) {
	d.OriginalURL, d.OriginalURLExpiresAt = nil, nil
	d.OriginalURLReason = "供应商仅返回文件或无法重新提供原始地址"
	if d.MediaType == "audio" {
		d.OriginalURLReason = "音频协议不允许交付供应商地址"
		return
	}
	if d.MediaType != "image" {
		d.OriginalURLReason = "视频协议不允许交付供应商地址"
		return
	}
	if provider == nil {
		return
	}
	address, expires, allowed := provider.OriginalImageURL(ctx, d.MediaRef)
	if !allowed {
		d.OriginalURLReason = "供应商未授权外传原始地址"
		return
	}
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || address == d.URL || strings.HasPrefix(u.Path, "/api/v1/attachments/transfer/") {
		return
	}
	if !expires.After(time.Now()) {
		d.OriginalURLReason = "供应商原始地址已过期"
		return
	}
	d.OriginalURL, d.OriginalURLExpiresAt = &address, &expires
	d.OriginalURLReason = "供应商允许临时访问"
}
