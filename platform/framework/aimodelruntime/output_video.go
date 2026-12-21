package aimodelruntime

import (
	"context"
	"fmt"
	"regexp"
)

// VideoMetadata contains only measured container properties. No media payload
// or address can be represented here.
type VideoMetadata struct {
	ThumbReady bool   `json:"-"` // current attachment variant, never sent to the model
	MediaType  string `json:"media_type"`
	SizeBytes  int64  `json:"size_bytes"`
	DurationMS int64  `json:"duration_ms,omitempty"`
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
}

// VideoAttachmentLookup reads authorized metadata only. A missing attachment
// returns (nil, nil), while authorization and storage failures return errors.
type VideoAttachmentLookup func(context.Context, string) (*ContentPart, error)

var mediaReferenceID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func (p ContentPart) validateOutputVideo(role Role) error {
	if p.Type != PartOutputVideo || role != RoleAssistant || !mediaReferenceID.MatchString(p.VideoAttachmentID) || !mediaReferenceID.MatchString(p.AttachmentRevision) {
		return fmt.Errorf("output_video requires a bounded assistant attachment reference")
	}
	if p.Audio != nil || p.AudioAttachmentID != "" || p.Text != "" || p.ImageAttachmentID != "" || p.ImageDetail != "" || p.FileAttachmentID != "" || p.ToolCallID != "" || p.RetryOfToolCallID != "" || p.ToolName != "" || p.Presentation != nil || len(p.Arguments) != 0 || len(p.Result) != 0 || p.ResolvedImage != nil || p.DerivedSource != nil {
		return fmt.Errorf("output_video only accepts a video reference and metadata")
	}
	v := p.Video
	if v == nil || (v.MediaType != "video/mp4" && v.MediaType != "video/quicktime") || v.SizeBytes <= 0 || v.DurationMS < 0 || v.Width < 0 || v.Height < 0 {
		return fmt.Errorf("invalid video metadata")
	}
	return nil
}

func (p ContentPart) ProjectOutputVideo() (ContentPart, error) {
	if err := p.validateOutputVideo(RoleAssistant); err != nil {
		return ContentPart{}, err
	}
	v := p.Video
	summary := fmt.Sprintf("视频附件 %s，%s，%d 字节", p.VideoAttachmentID, v.MediaType, v.SizeBytes)
	if v.DurationMS > 0 {
		summary += fmt.Sprintf("，%d 毫秒", v.DurationMS)
	}
	if v.Width > 0 && v.Height > 0 {
		summary += fmt.Sprintf("，%d×%d", v.Width, v.Height)
	}
	return ContentPart{Type: PartOutputText, Text: summary + "。视频内容不进入模型上下文，前端按附件播放。请依据生成提示词和摘要描述成果，不要声称看过画面。"}, nil
}

func VideoFailureSummary(category string) string {
	switch category {
	case "invalid_request":
		return "视频生成参数无效，请检查提示词、时长、分辨率和参考帧。"
	case "capability_not_supported":
		return "当前视频模型不支持所选参数或参考帧，请调整参数或更换默认视频模型。"
	case "model_protocol_unsupported":
		return "视频模型所在供应商的协议不支持视频生成，请改用 ark_video 或 dashscope_video 类型供应商收录视频模型。"
	case "model_unavailable", "model_not_found", "authentication_failed", "permission_denied":
		return "视频模型不可用，请检查租户的默认视频模型和服务配置。"
	case "attachment_unavailable":
		return "视频或参考帧附件不可用，请检查附件并重试。"
	case "timeout":
		return "视频生成超时，请稍后重试或在设置中调整视频任务超时。"
	case "cancelled":
		return "视频生成已取消。"
	case "provider_unavailable", "rate_limited":
		return "视频服务暂时不可用，请稍后重试。"
	default:
		return "视频生成失败，请检查配置后重试。"
	}
}
