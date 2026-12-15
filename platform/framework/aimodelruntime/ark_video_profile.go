package aimodelruntime

import (
	"encoding/base64"
	"slices"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
)

func videoReferenceURL(ref VideoReference) (string, error) {
	sources := 0
	for _, present := range []bool{len(ref.Data) > 0, ref.DataURL != "", ref.URL != ""} {
		if present {
			sources++
		}
	}
	if sources != 1 {
		return "", arkVideoParameterError("参考图必须且只能提供字节、base64 data-URL 或公网 URL 之一。")
	}
	if ref.URL != "" {
		if len(ref.URL) > 8192 {
			return "", arkVideoParameterError("参考图 URL 过长。")
		}
		if _, err := aimodel.SafeEndpoint(ref.URL); err != nil {
			return "", arkVideoParameterError("参考图须使用 HTTPS 公网 URL。")
		}
		return ref.URL, nil
	}
	data, mediaType, err := decodeImageReference(ImageReference{Data: ref.Data, DataURL: ref.DataURL})
	if err != nil {
		return "", arkVideoParameterError("参考图须为受支持的图片，data-URL 格式须小写且内容匹配。")
	}
	if ref.MediaType != "" && ref.MediaType != mediaType {
		return "", arkVideoParameterError("参考图 media_type 与图片内容不一致。")
	}
	return "data:" + mediaType + ";base64," + base64.StdEncoding.EncodeToString(data), nil
}

func arkVideoParameterError(message string) *RuntimeError {
	return &RuntimeError{Category: ErrorInvalidRequest, Stage: "request", Message: message}
}

var arkRatios = []string{"16:9", "4:3", "1:1", "3:4", "9:16", "21:9", "adaptive"}

func arkVideoLimits(model *aimodel.ResolvedModel) ([]string, int, bool, error) {
	// Endpoint IDs conceal the model family. A deployment can pin the family;
	// otherwise unsupported/unknown families fail closed rather than guessing.
	family, _ := model.Config["video_model_family"].(string)
	if family == "" {
		family = strings.ToLower(model.RemoteModelID)
	}
	family = strings.TrimPrefix(strings.ReplaceAll(strings.ToLower(strings.TrimSpace(family)), ".", "-"), "doubao-")
	is25 := family == "seedance-2-5" || strings.HasPrefix(family, "seedance-2-5-")
	is20 := family == "seedance-2-0" || strings.HasPrefix(family, "seedance-2-0-")
	if !is25 && !is20 {
		return nil, 0, false, &RuntimeError{Category: ErrorCapabilityNotSupported, Stage: "resolve", Message: "请选择 Seedance 2.5/2.0 系列；Endpoint ID 须在 config.video_model_family 指定模型档位。"}
	}
	resolutions := []string{"480p", "720p", "1080p", "4k"}
	if strings.Contains(family, "flash") || strings.Contains(family, "fast") || strings.Contains(family, "mini") {
		resolutions = resolutions[:2]
	}
	maxDuration := 15
	if is25 {
		maxDuration = 30
	}
	return resolutions, maxDuration, is25, nil
}

func prepareArkVideoIntent(req VideoGenerateRequest, model *aimodel.ResolvedModel) (VideoGenerateRequest, error) {
	resolutions, maxDuration, is25, err := arkVideoLimits(model)
	if err != nil {
		return req, err
	}
	if req.Resolution != "" && !slices.Contains(resolutions, req.Resolution) {
		return req, arkVideoParameterError("当前 Seedance 档位的 resolution 仅支持 " + strings.Join(resolutions, "、") + "，请降低分辨率或切换模型。")
	}
	if req.Duration != 0 && req.Duration != -1 && (req.Duration < 4 || req.Duration > maxDuration) {
		message := "Seedance 2.0 的 duration 须为 4–15 秒或 -1（智能时长）。"
		if is25 {
			message = "Seedance 2.5 的 duration 须为 4–30 秒或 -1（智能时长）。"
		}
		return req, arkVideoParameterError(message)
	}
	if req.Ratio != "" && !slices.Contains(arkRatios, req.Ratio) {
		return req, arkVideoParameterError("ratio 须为 16:9、4:3、1:1、3:4、9:16、21:9 或 adaptive。")
	}
	var first, last, reference bool
	for _, ref := range req.References {
		switch ref.Role {
		case VideoFirstFrame:
			first = true
		case VideoLastFrame:
			last = true
		case VideoReferenceImage:
			reference = true
		}
	}
	if last && !first || reference && (first || last) {
		return req, arkVideoParameterError("尾帧须搭配首帧，reference_image 不可与首帧/尾帧混用。")
	}
	if is25 && first {
		if req.Ratio != "" && req.Ratio != "adaptive" {
			return req, arkVideoParameterError("Seedance 2.5 首帧/首尾帧生视频仅支持 ratio=adaptive，请移除指定宽高比或设为 adaptive。")
		}
		req.Ratio = "adaptive"
	}
	if req.GenerateAudio == nil {
		on := true
		req.GenerateAudio = &on
	}
	if req.Watermark == nil {
		off := false
		req.Watermark = &off
	}
	return req, nil
}
