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
func mediaOutputSchema(kind string) json.RawMessage {
	var root map[string]any
	_ = json.Unmarshal(action.SchemaFor[MediaOutput](), &root)
	root["required"] = []string{"attachment_id"}
	fields := root["properties"].(map[string]any)
	mark := func(spec map[string]any) {
		props := spec["properties"].(map[string]any)
		props["attachment_id"].(map[string]any)["x-ainp-media"] = kind
		props["media_type"].(map[string]any)["enum"] = []string{kind}
	}
	mark(root)
	item := fields["media"].(map[string]any)
	item["x-ainp-media"] = kind
	mark(item)
	if kind == "image" {
		for _, name := range []string{"duration", "fps", "has_audio", "cover"} {
			delete(fields, name)
		}
		image := fields["images"].(map[string]any)["items"].(map[string]any)
		image["title"], image["x-ainp-media"] = "生成图片", kind
		// Early multi-image snapshots contained ID-only array items.
		image["required"] = []string{"attachment_id"}
		mark(image)
	} else {
		delete(fields, "images")
		delete(fields, "count")
		delete(fields, "requested_count")
		delete(fields, "returned_count")
		cover := fields["cover"].(map[string]any)["properties"].(map[string]any)
		cover["variant"].(map[string]any)["enum"] = []string{"thumb"}
	}
	raw, _ := json.Marshal(root)
	return raw
}
