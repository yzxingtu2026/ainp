package aimodelruntime

import (
	"net/url"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
)

type videoProfile struct {
	firstFrame bool
	lastFrame  bool
	reference  bool
	resolution bool
	duration   bool
	ratio      bool
	audio      bool
	watermark  bool
}

// PrepareVideoIntent keeps provider-specific switches out of the public request.
// Explicit unsupported intent fails instead of being silently ignored.
func PrepareVideoIntent(req VideoGenerateRequest, model *aimodel.ResolvedModel) (VideoGenerateRequest, error) {
	profile := videoProfile{firstFrame: true}
	if model != nil {
		name, _ := videoPinnedProfile(model)
		if name == "" {
			if endpoint, err := url.Parse(aimodel.NormalizeEndpoint(model.BaseURL)); err == nil {
				host := strings.ToLower(endpoint.Hostname())
				switch {
				case strings.HasSuffix(host, ".volces.com"):
					name = "ark"
				case strings.HasSuffix(host, ".aliyuncs.com"):
					name = "bailian"
				}
			}
		}
		switch name {
		case "ark":
			profile = videoProfile{firstFrame: true, lastFrame: true, reference: true, resolution: true, duration: true, ratio: true, audio: true, watermark: true}
		case "bailian":
			return prepareBailianVideoIntent(req)
		case "":
		default:
			return req, &RuntimeError{Category: ErrorInvalidRequest, Stage: "resolve", Message: "unknown video profile"}
		}
	}
	unsupported := func(field string) error {
		return &RuntimeError{Category: ErrorCapabilityNotSupported, Stage: "resolve", Message: field + " is not supported by video profile"}
	}
	for _, ref := range req.References {
		switch ref.Role {
		case VideoFirstFrame:
			if !profile.firstFrame {
				return req, unsupported("first_frame")
			}
		case VideoLastFrame:
			if !profile.lastFrame {
				return req, unsupported("last_frame")
			}
		case VideoReferenceImage:
			if !profile.reference {
				return req, unsupported("reference_image")
			}
		}
	}
	if req.Resolution != "" && !profile.resolution {
		return req, unsupported("resolution")
	}
	if req.Duration != 0 && !profile.duration {
		return req, unsupported("duration")
	}
	if req.Ratio != "" && !profile.ratio {
		return req, unsupported("ratio")
	}
	if req.GenerateAudio != nil && *req.GenerateAudio && !profile.audio {
		return req, unsupported("generate_audio")
	}
	if req.Watermark != nil && *req.Watermark && !profile.watermark {
		return req, unsupported("watermark")
	}
	if !profile.audio {
		req.GenerateAudio = nil
	}
	if !profile.watermark {
		req.Watermark = nil
	}
	return req, nil
}

func videoPinnedProfile(model *aimodel.ResolvedModel) (string, bool) {
	if model == nil {
		return "", false
	}
	raw, ok := model.Config["video_profile"]
	if !ok {
		return "", false
	}
	value, ok := raw.(string)
	if !ok {
		return "invalid", true
	}
	return strings.ToLower(strings.TrimSpace(value)), true
}
