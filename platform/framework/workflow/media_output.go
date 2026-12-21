package workflow

import (
	"encoding/json"
	"errors"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
)

// GeneratedAttachment contains only durable facts about the saved original.
// MIME is the v1 reference field. MIMEType is its output-contract alias.
type GeneratedAttachment struct {
	MediaRef
	MIMEType string `json:"mime_type,omitempty" title:"原文件 MIME 类型"`
	FileSize int64  `json:"file_size,omitempty" title:"原文件大小（字节）"`
	Width    int    `json:"width,omitempty" title:"宽度（像素）"`
	Height   int    `json:"height,omitempty" title:"高度（像素）"`
}

// VideoCover is the existing attachment download/prepare request for a ready
// thumbnail. It cannot be mistaken for an independent image attachment.
type VideoCover struct {
	ID      string `json:"id" title:"视频附件标识"`
	Variant string `json:"variant" title:"封面变体"`
}

type VideoProperties struct {
	Duration *float64    `json:"duration" nullable:"true" title:"实测时长（秒）"`
	FPS      *float64    `json:"fps" nullable:"true" title:"平均帧率（帧/秒）"`
	HasAudio *bool       `json:"has_audio" nullable:"true" title:"包含音轨"`
	Cover    *VideoCover `json:"cover,omitempty" title:"已有封面图片"`
}

type MediaOutput struct {
	DurationMS int64 `json:"duration_ms,omitempty" title:"音频时长（毫秒）"`
	GeneratedAttachment
	Media          *GeneratedAttachment  `json:"media,omitempty" title:"生成素材（首项）"`
	Images         []GeneratedAttachment `json:"images,omitempty" title:"生成图片（按返回顺序）"`
	Count          int                   `json:"count,omitempty" title:"实际图片数量（张）"`
	RequestedCount int                   `json:"requested_count,omitempty" title:"请求图片数量（张）"`
	ReturnedCount  int                   `json:"returned_count,omitempty" title:"供应商返回数量（张）"`
	*VideoProperties
}

func ImageOutput(images []GeneratedAttachment) (MediaOutput, error) {
	if len(images) == 0 {
		return MediaOutput{}, errors.New("生成任务缺少图片结果")
	}
	for i := range images {
		if images[i].AttachmentID == "" || images[i].MediaType != "image" {
			return MediaOutput{}, errors.New("生成图片引用无效")
		}
		images[i].MIMEType = images[i].MIME
	}
	return MediaOutput{GeneratedAttachment: images[0], Media: &images[0], Images: images, Count: len(images)}, nil
}

func VideoOutput(video GeneratedAttachment, props VideoProperties) (MediaOutput, error) {
	if video.AttachmentID == "" || video.MediaType != "video" {
		return MediaOutput{}, errors.New("生成视频引用无效")
	}
	video.MIMEType = video.MIME
	return MediaOutput{GeneratedAttachment: video, Media: &video, VideoProperties: &props}, nil
}

// Delivery credentials intentionally have no selectable variable paths.
// Keep ID-only snapshots readable without claiming a revision for them.
func mediaOutputSchema(kind string, project func(map[string]any)) json.RawMessage {
	var root map[string]any
	_ = json.Unmarshal(action.SchemaFor[MediaOutput](), &root)
	root["required"] = []string{"attachment_id"}
	fields := root["properties"].(map[string]any)
	markMedia(root, kind)
	item := fields["media"].(map[string]any)
	item["x-ainp-media"] = kind
	markMedia(item, kind)
	project(fields)
	raw, _ := json.Marshal(root)
	return raw
}

func imageFields(fields map[string]any) {
	for _, name := range []string{"duration_ms", "duration", "fps", "has_audio", "cover"} {
		delete(fields, name)
	}
	image := fields["images"].(map[string]any)["items"].(map[string]any)
	image["title"], image["x-ainp-media"] = "生成图片", "image"
	// Early multi-image snapshots contained ID-only array items.
	image["required"] = []string{"attachment_id"}
	markMedia(image, "image")
}

func singleAttachment(fields map[string]any) {
	for _, name := range []string{"images", "count", "requested_count", "returned_count"} {
		delete(fields, name)
	}
}

func videoFields(fields map[string]any) {
	singleAttachment(fields)
	delete(fields, "duration_ms")
	cover := fields["cover"].(map[string]any)["properties"].(map[string]any)
	cover["variant"].(map[string]any)["enum"] = []string{"thumb"}
}

func audioFields(fields map[string]any) {
	singleAttachment(fields)
	for _, name := range []string{"duration", "fps", "has_audio", "cover", "width", "height"} {
		delete(fields, name)
	}
	item := fields["media"].(map[string]any)["properties"].(map[string]any)
	delete(item, "width")
	delete(item, "height")
}
func markMedia(spec map[string]any, kind string) {
	props := spec["properties"].(map[string]any)
	props["attachment_id"].(map[string]any)["x-ainp-media"] = kind
	props["media_type"].(map[string]any)["enum"] = []string{kind}
}
