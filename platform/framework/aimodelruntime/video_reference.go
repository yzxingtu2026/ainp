package aimodelruntime

import (
	"bytes"
	"encoding/base64"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"net/url"
	"slices"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"
)

// URLs are passed to the provider, never downloaded or persisted by the runtime.
// Dimensions of remote images are validated by the provider.
func decodeVideoReference(ref VideoReference) ([]byte, string, error) {
	sources := 0
	if len(ref.Data) > 0 {
		sources++
	}
	if ref.DataURL != "" {
		sources++
	}
	if ref.URL != "" {
		sources++
	}
	invalid := func() ([]byte, string, error) {
		return nil, "", &RuntimeError{Category: ErrorInvalidRequest, Stage: "request", Message: "视频参考图须为单一公网 HTTP(S) URL 或 JPEG/PNG/BMP/WEBP 数据，且媒体类型须与内容一致"}
	}
	if sources != 1 {
		return invalid()
	}
	if ref.URL != "" {
		if len(ref.URL) > 8192 {
			return invalid()
		}
		u, err := url.Parse(ref.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Fragment != "" {
			return invalid()
		}
		// The platform never downloads this source; DashScope accepts HTTP too.
		// Reuse public-host/credential checks without broadening artifact downloads.
		publicCheck := *u
		publicCheck.Scheme = "https"
		if _, err := aimodel.SafeEndpoint(publicCheck.String()); err != nil {
			return invalid()
		}
		return nil, "", nil
	}
	data := ref.Data
	if ref.DataURL != "" {
		if len(ref.DataURL) > base64.StdEncoding.EncodedLen(MaxImageBytes)+128 {
			return nil, "", &RuntimeError{Category: ErrorInputTooLarge, Stage: "request", Message: "视频参考图不得超过 20MB"}
		}
		header, encoded, ok := strings.Cut(ref.DataURL, ",")
		if !ok || !strings.HasPrefix(header, "data:image/") || !strings.HasSuffix(header, ";base64") {
			return invalid()
		}
		var err error
		data, err = base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return invalid()
		}
		actual := videoImageMediaType(data)
		if header != "data:"+actual+";base64" {
			return invalid()
		}
	}
	if len(data) == 0 || len(data) > MaxImageBytes {
		return nil, "", &RuntimeError{Category: ErrorInputTooLarge, Stage: "request", Message: "视频参考图不得为空或超过 20MB"}
	}
	mediaType := videoImageMediaType(data)
	if mediaType == "" || ref.MediaType != "" && ref.MediaType != mediaType {
		return invalid()
	}
	return data, mediaType, nil
}

func videoImageMediaType(data []byte) string {
	if len(data) >= 2 && string(data[:2]) == "BM" {
		return "image/bmp"
	}
	mediaType := imageMediaType(data)
	if mediaType == "image/svg+xml" {
		return ""
	}
	return mediaType
}

var bailianResolutions = []string{"720P", "1080P"}
var bailianRatios = []string{"16:9", "9:16", "1:1", "4:3", "3:4"}

func prepareBailianVideoIntent(req VideoGenerateRequest) (VideoGenerateRequest, error) {
	invalid := func(message string) (VideoGenerateRequest, error) {
		return req, &RuntimeError{Category: ErrorInvalidRequest, Stage: "request", Message: message}
	}
	if req.Resolution == "" {
		req.Resolution = "1080P"
	}
	if !slices.Contains(bailianResolutions, req.Resolution) {
		return invalid("百炼视频 resolution 仅支持 720P 或 1080P")
	}
	if req.Duration == 0 {
		req.Duration = 5
	}
	if req.Duration < 2 || req.Duration > 15 {
		return invalid("百炼视频 duration 须为 2–15 秒的整数")
	}
	if req.GenerateAudio != nil {
		return req, &RuntimeError{Category: ErrorCapabilityNotSupported, Stage: "request", Message: "百炼 wan2.7 首期不支持显式音频生成开关"}
	}
	first, last := false, false
	req.References = append([]VideoReference(nil), req.References...)
	for i, ref := range req.References {
		switch ref.Role {
		case VideoFirstFrame:
			first = true
		case VideoLastFrame:
			last = true
		default:
			return req, &RuntimeError{Category: ErrorCapabilityNotSupported, Stage: "request", Message: "百炼 wan2.7 首期仅支持首帧和首尾帧，不支持参考生视频"}
		}
		data, mediaType, err := decodeVideoReference(ref)
		if err != nil {
			return req, err
		}
		if len(data) > 0 {
			// Canonical bytes keep runtime input-byte accounting correct for DataURL.
			req.References[i].Data, req.References[i].MediaType = data, mediaType
			req.References[i].DataURL = ""
			if err := validateBailianFrame(data); err != nil {
				return req, err
			}
		}
	}
	if last && !first {
		return invalid("百炼图生视频的尾帧必须同时提供首帧")
	}
	if first {
		req.Ratio = "" // i2v derives the ratio from its first frame.
	} else {
		if req.Ratio == "" {
			req.Ratio = "16:9"
		} else if !slices.Contains(bailianRatios, req.Ratio) {
			return invalid("百炼文生视频 ratio 仅支持 16:9、9:16、1:1、4:3、3:4")
		}
	}
	if req.Watermark == nil {
		off := false
		req.Watermark = &off
	}
	return req, nil
}

func validateBailianFrame(data []byte) error {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 240 || cfg.Height < 240 || cfg.Width > 8000 || cfg.Height > 8000 || cfg.Width > 8*cfg.Height || cfg.Height > 8*cfg.Width {
		return &RuntimeError{Category: ErrorInvalidRequest, Stage: "request", Message: "百炼视频参考图宽高须在 240–8000px、宽高比 1:8～8:1，格式为 JPEG/PNG/BMP/WEBP，大小不超过 20MB"}
	}
	return nil
}
