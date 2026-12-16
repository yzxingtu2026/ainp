package aimodelruntime

import (
	"math/big"
	"slices"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
)

type ImagePreset struct {
	Ratio string `json:"ratio"`
	Tier  string `json:"tier"`
	Size  string `json:"size"`
}

type ImageSizing struct {
	Custom  bool                     `json:"custom"`
	Limits  aimodel.ImagePixelLimits `json:"limits"`
	Presets []ImagePreset            `json:"presets,omitempty"`
	Native  []string                 `json:"native,omitempty"`
}

var imageRatios = []string{"16:9", "9:16", "1:1", "4:3", "3:4"}
var imageTiers = []string{"1K", "1.5K", "2K"}
var imageSizes = [5][3]string{
	{"1536x864", "2048x1152", "2560x1440"},
	{"864x1536", "1152x2048", "1440x2560"},
	{"1024x1024", "1536x1536", "2048x2048"},
	{"1280x960", "1792x1344", "2304x1728"},
	{"960x1280", "1344x1792", "1728x2304"},
}

func tighter(a, b int64) int64 {
	if a == 0 {
		return b
	}
	return min(a, b)
}

func pixelSizing(m *aimodel.ResolvedModel) ImageSizing {
	s := ImageSizing{Custom: true}
	if m.Limits.ImagePixels != nil {
		s.Limits = *m.Limits.ImagePixels
	}
	// Ark Seedream 5.5, image generation (not layer decomposition).
	// https://www.volcengine.com/docs/ark/seedream-5-5
	if detectImageProfile(m).name == "ark" && m.RemoteModelID == "doubao-seedream-5-5-261028" {
		s.Limits.MinPixels = max(s.Limits.MinPixels, 921600)
		s.Limits.MaxPixels = tighter(s.Limits.MaxPixels, 8294400)
		s.Limits.MaxAspect = tighter(s.Limits.MaxAspect, 16)
		s.Native = slices.Clone(imageTiers)
	}
	return s
}

// Bound the input before parsing. Products and aspect comparisons are exact,
// even for a legacy 32-byte string with a very long single dimension.
func (s ImageSizing) Matches(value string) bool {
	if slices.Contains(s.Native, value) {
		return true
	}
	if !s.Custom || len(value) > 32 || !pixelSize.MatchString(value) {
		return false
	}
	width, height, _ := strings.Cut(strings.ReplaceAll(value, "*", "x"), "x")
	w, _ := new(big.Int).SetString(width, 10)
	h, _ := new(big.Int).SetString(height, 10)
	inRange := func(n *big.Int, low, high int64) bool {
		return n.Cmp(big.NewInt(low)) >= 0 && (high == 0 || n.Cmp(big.NewInt(high)) <= 0)
	}
	p := s.Limits
	if p.Step > 1 {
		step := big.NewInt(p.Step)
		if new(big.Int).Mod(w, step).Sign() != 0 || new(big.Int).Mod(h, step).Sign() != 0 {
			return false
		}
	}
	if p.MaxAspect > 0 {
		limit := big.NewInt(p.MaxAspect)
		if w.Cmp(new(big.Int).Mul(h, limit)) > 0 || h.Cmp(new(big.Int).Mul(w, limit)) > 0 {
			return false
		}
	}
	return inRange(w, p.MinWidth, p.MaxWidth) && inRange(h, p.MinHeight, p.MaxHeight) && inRange(new(big.Int).Mul(w, h), p.MinPixels, p.MaxPixels)
}

func (g *GenerationModel) imageSizing(m *aimodel.ResolvedModel) bool {
	size, hasSize := g.Parameters["size"]
	ratio, hasRatio := g.Parameters["aspect_ratio"]
	if hasRatio {
		slices.SortStableFunc(ratio.Enum, func(a, b string) int {
			rank := func(v string) int {
				if i := slices.Index(imageRatios, v); i >= 0 {
					return i
				}
				return len(imageRatios)
			}
			return rank(a) - rank(b)
		})
		if slices.Contains(ratio.Enum, "1:1") {
			ratio.Default = "1:1"
		}
		g.Parameters["aspect_ratio"] = ratio
	}
	if !hasSize {
		return true
	}
	if size.Pattern != "" {
		s := pixelSizing(m)
		if s.Limits.Validate() != nil {
			return false
		}
		for i, ratio := range imageRatios {
			for j, tier := range imageTiers {
				v := imageSizes[i][j]
				if s.Matches(v) {
					s.Presets = append(s.Presets, ImagePreset{ratio, tier, v})
				}
			}
		}
		if s.Matches("1024x1024") {
			size.Default = "1024x1024"
		}
		size.Sizing = &s
	} else if slices.Contains(size.Enum, "1K") {
		size.Default = "1K"
	} else if slices.Contains(size.Enum, "1024x1024") {
		size.Default = "1024x1024"
	}
	g.Parameters["size"] = size
	return true
}
