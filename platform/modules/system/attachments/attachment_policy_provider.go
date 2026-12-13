package attachments

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/attachment"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
)

const SettingKeyAttachmentUploadPolicy = "attachment.upload_policy"

// settingUploadPolicyProvider resolves UploadPolicy from tenant settings (#13).
type settingUploadPolicyProvider struct {
	provider *setting.Provider
}

func NewSettingUploadPolicyProvider(p *setting.Provider) attachment.PolicyProvider {
	return &settingUploadPolicyProvider{provider: p}
}

type uploadPolicyValues struct {
	MaxVideoSizeMB     float64  `json:"max_video_size_mb"`
	MaxSizeMB          float64  `json:"max_size_mb"`
	AllowedExt         []string `json:"allowed_ext"`
	AllowedMIME        []string `json:"allowed_mime"`
	TempRetainHours    float64  `json:"temp_retain_hours"`
	TransferTTLMinutes float64  `json:"transfer_ttl_minutes"`
	MaxUploadsOnce     float64  `json:"max_uploads_once"`
}

func (p *settingUploadPolicyProvider) UploadPolicy(ctx context.Context, tenantID string) (attachment.UploadPolicy, error) {
	base := attachment.DefaultUploadPolicy()
	if p == nil || p.provider == nil || tenantID == "" {
		return base, nil
	}
	eff, err := p.provider.Get(ctx, tenantID, SettingKeyAttachmentUploadPolicy)
	if err != nil {
		// 设置缺失时回落代码默认，不阻断上传
		return base, nil
	}
	raw, err := json.Marshal(eff.Values)
	if err != nil {
		return base, nil
	}
	var vals uploadPolicyValues
	if err := json.Unmarshal(raw, &vals); err != nil {
		return base, nil
	}
	pol := base
	if vals.MaxSizeMB > 0 {
		pol.MaxSizeBytes = int64(vals.MaxSizeMB * 1024 * 1024)
		// Preserve explicit tenant limits saved before the video field existed.
		pol.MaxVideoSizeBytes = pol.MaxSizeBytes
	}
	if vals.MaxVideoSizeMB > 0 {
		pol.MaxVideoSizeBytes = int64(vals.MaxVideoSizeMB * 1024 * 1024)
	}
	if len(vals.AllowedExt) > 0 {
		pol.AllowedExt = normalizeExtList(vals.AllowedExt)
	}
	if len(vals.AllowedMIME) > 0 {
		pol.AllowedMIME = normalizeStringList(vals.AllowedMIME)
	}
	if vals.TempRetainHours > 0 {
		pol.TempRetain = time.Duration(vals.TempRetainHours) * time.Hour
	}
	if vals.TransferTTLMinutes > 0 {
		pol.TransferTTL = time.Duration(vals.TransferTTLMinutes) * time.Minute
	}
	if vals.MaxUploadsOnce > 0 {
		pol.MaxUploadsOnce = int(vals.MaxUploadsOnce)
	}
	return pol, nil
}

func normalizeExtList(items []string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		item = strings.ToLower(strings.TrimSpace(item))
		if item == "" {
			continue
		}
		if !strings.HasPrefix(item, ".") {
			item = "." + item
		}
		out = append(out, item)
	}
	return out
}

func normalizeStringList(items []string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		item = strings.ToLower(strings.TrimSpace(item))
		if item != "" {
			out = append(out, item)
		}
	}
	return out
}

// UploadPolicyView is the API/DTO shape for frontend precheck.
type UploadPolicyView struct {
	MaxVideoSizeBytes int64    `json:"max_video_size_bytes,omitempty" title:"视频大小上限（字节）"`
	MaxSizeBytes      int64    `json:"max_size_bytes" title:"文件大小上限（字节）"`
	AllowedExt        []string `json:"allowed_ext" title:"允许的扩展名" nullable:"true"`
	AllowedMIME       []string `json:"allowed_mime" title:"允许的媒体类型" nullable:"true"`
	TempRetainSec     int64    `json:"temp_retain_sec" title:"临时保留时间（秒）"`
	TransferTTLSec    int64    `json:"transfer_ttl_sec" title:"传输令牌有效期（秒）"`
	MaxUploadsOnce    int      `json:"max_uploads_once" title:"单次上传数量上限"`
}

func toUploadPolicyView(pol attachment.UploadPolicy) UploadPolicyView {
	return UploadPolicyView{
		MaxSizeBytes: pol.MaxSizeBytes, MaxVideoSizeBytes: pol.MaxVideoSizeBytes,
		AllowedExt:     append([]string(nil), pol.AllowedExt...),
		AllowedMIME:    append([]string(nil), pol.AllowedMIME...),
		TempRetainSec:  int64(pol.TempRetain / time.Second),
		TransferTTLSec: int64(pol.TransferTTL / time.Second),
		MaxUploadsOnce: pol.MaxUploadsOnce,
	}
}
