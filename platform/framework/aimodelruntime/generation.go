package aimodelruntime

import (
	"errors"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
)

// GenerationModel is the public, allowlisted part of a resolved generation target.
type GenerationModel struct {
	Alias       string                         `json:"alias"`
	DisplayName string                         `json:"display_name"`
	Kind        aimodel.ModelType              `json:"kind"`
	Default     bool                           `json:"default"`
	Parameters  map[string]GenerationParameter `json:"parameters"`
	Modes       []GenerationMode               `json:"modes"`
}

type GenerationParameter struct {
	Sizing    *ImageSizing `json:"sizing,omitempty"`
	Title     string       `json:"title"`
	Type      string       `json:"type"`
	Enum      []string     `json:"enum,omitempty"`
	Minimum   int          `json:"minimum,omitempty"`
	Maximum   int          `json:"maximum,omitempty"`
	Special   []int        `json:"special,omitempty"`
	Pattern   string       `json:"pattern,omitempty"`
	MaxLength int          `json:"maxLength,omitempty"`
	Default   any          `json:"default,omitempty"`
}

type GenerationMode struct {
	Title     string               `json:"title"`
	MinImages int                  `json:"min_images"`
	MaxImages int                  `json:"max_images"`
	Roles     []VideoReferenceRole `json:"roles,omitempty"`
	// Empty means unrestricted. "omit" forbids an explicit ratio.
	Ratio string `json:"ratio,omitempty"`
}

// GenerationTarget never crosses a serialization boundary. Compare the final
// Resolver snapshot before creating an invocation, including in-place edits.
type GenerationTarget struct {
	model                                            GenerationModel
	provider, deployment, remote, protocol, endpoint string
}

func (t *GenerationTarget) Check(m *aimodel.ResolvedModel) error {
	if t == nil {
		return nil
	}
	_, fresh, err := ProjectGeneration(m)
	if err != nil || !reflect.DeepEqual(t, fresh) {
		return &RuntimeError{Category: ErrorCapabilityNotSupported, Stage: "resolve", Message: "model_alias：模型已变更，请刷新后重新选择"}
	}
	return nil
}

var errGeneration = errors.New("model_alias：模型能力不足，请重新选择已启用的生成模型")
var pixelSize = regexp.MustCompile(`^[1-9][0-9]*[x*][1-9][0-9]*$`)

func (p GenerationParameter) MatchesText(value string) bool {
	if p.Pattern == speakerURI.String() {
		return speakerURI.MatchString(value)
	}
	if p.Pattern == speakerID.String() {
		return speakerID.MatchString(value)
	}
	if p.Pattern == presetName.String() {
		return presetName.MatchString(value)
	}
	if p.MaxLength > 0 {
		return utf8.ValidString(value) && strings.TrimSpace(value) != "" && utf8.RuneCountInString(value) <= p.MaxLength
	}
	if strings.TrimSpace(value) == "" || len(value) > 32 {
		return false
	}
	if p.Sizing != nil {
		return p.Sizing.Matches(value)
	}
	if p.Pattern != "" {
		return p.Pattern == pixelSize.String() && pixelSize.MatchString(value)
	}
	return slices.Contains(p.Enum, value)
}

func choice(title string, values ...string) GenerationParameter {
	return GenerationParameter{Type: "string", Title: title, Enum: slices.Clone(values)}
}
func flag(title string, value bool) GenerationParameter {
	return GenerationParameter{Type: "boolean", Title: title, Default: value}
}
func count(title string, low, high int) GenerationParameter {
	return GenerationParameter{Type: "integer", Title: title, Minimum: low, Maximum: high}
}

func ProjectGeneration(m *aimodel.ResolvedModel) (GenerationModel, *GenerationTarget, error) {
	out := GenerationModel{Parameters: map[string]GenerationParameter{}}
	if m == nil || m.Limits.Validate() != nil {
		return out, nil, errGeneration
	}
	out.Kind = m.ModelType
	switch m.ModelType {
	case aimodel.ModelTypeSpeech, aimodel.ModelTypeAudio:
		if !out.audio(m) {
			return GenerationModel{}, nil, errGeneration
		}
	case aimodel.ModelTypeImage:
		if !aimodel.Satisfies(m.Capabilities, aimodel.ImageRequirements(false)) || !out.image(m) {
			return GenerationModel{}, nil, errGeneration
		}
	case aimodel.ModelTypeVideo:
		if !aimodel.Satisfies(m.Capabilities, aimodel.VideoRequirements(false)) || !out.video(m) {
			return GenerationModel{}, nil, errGeneration
		}
	default:
		return GenerationModel{}, nil, errGeneration
	}
	return out, &GenerationTarget{out, m.ProviderID, m.DeploymentID, m.RemoteModelID, m.Protocol, m.BaseURL}, nil
}

func maxReferences(m *aimodel.ResolvedModel, limit int) int {
	if !slices.Contains(m.Capabilities.InputModalities, aimodel.ModalityImage) {
		return 0
	}
	if n := m.Limits.MaxInputImages; n > 0 && n < int64(limit) {
		return int(n)
	}
	return limit
}

func (g *GenerationModel) image(m *aimodel.ResolvedModel) bool {
	p := g.Parameters
	low, high := 1, maxReferences(m, 4)
	formats := []string{"png", "jpeg", "webp"}
	switch m.Protocol {
	case aimodel.ProtocolOpenAI, aimodel.ProtocolOpenAICompatible:
		if raw, pinned := m.Config["image_profile"]; pinned && raw != "" {
			name, _ := raw.(string)
			if _, ok := imageProfileByName(strings.TrimSpace(name)); !ok {
				return false
			}
		}
		profile := detectImageProfile(m)
		if m.Protocol == aimodel.ProtocolOpenAI {
			high = 0
		}
		p["size"] = GenerationParameter{Title: "尺寸（宽x高）", Type: "string", Pattern: pixelSize.String()}
		if profile.n {
			p["n"] = count("图片数量", 1, 4)
		}
		if profile.background {
			p["background"] = choice("背景", "auto", "transparent", "opaque")
		}
		if profile.watermark {
			p["watermark"] = flag("水印", false)
		}
		if len(profile.outputFormats) > 0 {
			p["output_format"] = choice("输出格式", profile.outputFormats...)
		}
	case aimodel.ProtocolOpenRouterImage:
		params := m.Limits.ImageParameters
		if len(params) == 0 {
			return false
		}
		for _, f := range []struct{ key, wire, title string }{{"size", "resolution", "分辨率"}, {"aspect_ratio", "aspect_ratio", "宽高比"}, {"output_format", "output_format", "输出格式"}} {
			param := params[f.wire]
			if param.Type != "enum" {
				continue
			}
			var values []string
			for _, v := range param.Values {
				if strings.TrimSpace(v) != "" && len(v) <= 32 && (f.key != "output_format" || slices.Contains(formats, v)) {
					values = append(values, v)
				}
			}
			if len(values) > 0 {
				p[f.key] = choice(f.title, values...)
			}
		}
		if n, ok := params["n"]; ok {
			if checkImageCount(params, "n", 1) != nil {
				return false
			}
			p["n"] = count("图片数量", 1, int(min(*n.Max, 16)))
		}
		high = 0
		if ref, ok := params["input_references"]; ok && ref.Min != nil && ref.Max != nil && *ref.Min <= MaxImageReferences {
			low = max(1, int(*ref.Min))
			if checkImageCount(params, "input_references", low) == nil {
				high = maxReferences(m, int(min(*ref.Max, MaxImageReferences)))
			}
		}
	default:
		return false
	}
	if !g.imageSizing(m) {
		return false
	}
	if n, ok := p["n"]; ok {
		n.Default = 1
		p["n"] = n
	}
	g.Modes = []GenerationMode{{Title: "文生图"}}
	if high >= low {
		p["references"] = GenerationParameter{Title: "参考图片", Type: "array", Minimum: low, Maximum: high}
		g.Modes = append(g.Modes, GenerationMode{Title: "图生图", MinImages: low, MaxImages: high})
	}
	return true
}

func (g *GenerationModel) video(m *aimodel.ResolvedModel) bool {
	p := g.Parameters
	frameRatio := ""
	imageLimit := 2
	switch m.Protocol {
	case aimodel.ProtocolDashScopeVideo:
		if detectVideoProfile(m) != "bailian" {
			return false
		}
		p["resolution"] = GenerationParameter{Title: "分辨率", Type: "string", Enum: slices.Clone(bailianResolutions), Default: "1080P"}
		p["duration"] = GenerationParameter{Title: "时长（秒）", Type: "integer", Minimum: 2, Maximum: 15, Default: 5}
		p["ratio"] = GenerationParameter{Title: "宽高比", Type: "string", Enum: slices.Clone(bailianRatios), Default: "16:9"}
		frameRatio = "omit"
	case aimodel.ProtocolArkVideo:
		if detectVideoProfile(m) != "ark" {
			return false
		}
		resolutions, limit, adaptiveFrames, err := arkVideoLimits(m)
		if err != nil {
			return false
		}
		p["resolution"] = choice("分辨率", resolutions...)
		p["duration"] = GenerationParameter{Title: "时长（秒）", Type: "integer", Minimum: 4, Maximum: limit, Special: []int{-1}}
		p["ratio"] = choice("宽高比", arkRatios...)
		p["generate_audio"] = flag("生成音频", true)
		if adaptiveFrames {
			frameRatio = "adaptive"
		}
		imageLimit = MaxVideoReferenceImages
	default:
		return false
	}
	p["watermark"] = flag("水印", false)
	// Named Wan deployments select a task type at the provider. Gateways
	// with opaque model IDs use their declared input capabilities.
	if m.Protocol != aimodel.ProtocolDashScopeVideo || m.RemoteModelID != "wan2.7-i2v" {
		g.Modes = []GenerationMode{{Title: "文生视频"}}
	}
	if m.Protocol == aimodel.ProtocolDashScopeVideo && m.RemoteModelID == "wan2.7-t2v" {
		return true
	}
	if high := maxReferences(m, imageLimit); high > 0 {
		p["references"] = GenerationParameter{Title: "参考图片", Type: "array", Minimum: 1, Maximum: high}
		g.Modes = append(g.Modes, GenerationMode{"首帧", 1, 1, []VideoReferenceRole{VideoFirstFrame}, frameRatio})
		if high >= 2 {
			g.Modes = append(g.Modes, GenerationMode{"首尾帧", 2, 2, []VideoReferenceRole{VideoFirstFrame, VideoLastFrame}, frameRatio})
		}
		if m.Protocol == aimodel.ProtocolArkVideo {
			g.Modes = append(g.Modes, GenerationMode{"多图参考", 1, high, []VideoReferenceRole{VideoReferenceImage}, ""})
		}
	}
	return len(g.Modes) > 0
}
