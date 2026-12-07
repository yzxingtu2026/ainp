package aimodelruntime

import (
	"net/url"
	"slices"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
)

// imageProfile is the wire contract of one provider family: which intent fields
// it accepts and which output format it fixes. Endpoint detection only supplies
// a default; a deployment can pin config.image_profile when a gateway proxies a
// known provider under its own host.
type imageProfile struct {
	name              string
	n                 bool
	background        bool
	watermark         bool
	outputFormats     []string
	fixedOutputFormat string
}

var (
	openAIImageProfile  = imageProfile{name: "openai", n: true, background: true, outputFormats: []string{"png", "jpeg", "webp"}}
	arkImageProfile     = imageProfile{name: "ark", background: true, watermark: true, outputFormats: []string{"png", "jpeg"}}
	bailianImageProfile = imageProfile{name: "bailian", n: true, watermark: true, fixedOutputFormat: "png"}
)

func imageProfileByName(name string) (imageProfile, bool) {
	switch name {
	case "openai":
		return openAIImageProfile, true
	case "ark":
		return arkImageProfile, true
	case "bailian":
		return bailianImageProfile, true
	}
	return imageProfile{}, false
}

func detectImageProfile(model *aimodel.ResolvedModel) imageProfile {
	if model == nil {
		return openAIImageProfile
	}
	if pinned, ok := model.Config["image_profile"].(string); ok {
		if profile, found := imageProfileByName(strings.TrimSpace(pinned)); found {
			return profile
		}
	}
	u, err := url.Parse(aimodel.NormalizeEndpoint(model.BaseURL))
	if err != nil {
		return openAIImageProfile
	}
	host, path := strings.ToLower(u.Hostname()), strings.ToLower(u.Path)
	switch {
	case strings.HasSuffix(host, ".volces.com"):
		return arkImageProfile
	case strings.HasSuffix(host, ".aliyuncs.com") && strings.Contains(path, "/compatible-mode"):
		return bailianImageProfile
	}
	return openAIImageProfile
}

// applyImageProfile drops intent the provider cannot express and rejects an
// explicit value that contradicts its contract. Watermark is always sent
// explicitly for providers that accept it, defaulting to off.
func applyImageProfile(req ImageGenerateRequest, profile imageProfile) (ImageGenerateRequest, error) {
	out := req
	out.Size = strings.ReplaceAll(req.Size, "*", "x")
	// aspect_ratio belongs to the OpenRouter image API, not to generations endpoints.
	out.AspectRatio = ""
	if !profile.n {
		if req.N > 1 {
			return out, imageParameterError("n", "is not supported by this provider; request a single image")
		}
		out.N = 0
	}
	switch {
	case req.OutputFormat == "" || req.OutputFormat == profile.fixedOutputFormat:
		out.OutputFormat = ""
	case slices.Contains(profile.outputFormats, req.OutputFormat):
	default:
		return out, imageParameterError("output_format", "must be one of "+strings.Join(profile.outputFormats, ", "))
	}
	if !profile.background {
		if req.Background != "" && req.Background != "auto" {
			return out, imageParameterError("background", "is not supported by this provider")
		}
		out.Background = ""
	}
	if !profile.watermark {
		out.Watermark = nil
	} else if out.Watermark == nil {
		off := false
		out.Watermark = &off
	}
	return out, nil
}
