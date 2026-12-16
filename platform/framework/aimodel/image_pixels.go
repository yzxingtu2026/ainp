package aimodel

import "fmt"

// ImagePixelLimits only constrains explicit pixel sizes. Zero denotes an
// unspecified bound. MaxAspect is the longest side divided by the shortest.
type ImagePixelLimits struct {
	MinWidth  int64 `json:"min_width,omitempty"`
	MaxWidth  int64 `json:"max_width,omitempty"`
	MinHeight int64 `json:"min_height,omitempty"`
	MaxHeight int64 `json:"max_height,omitempty"`
	MinPixels int64 `json:"min_pixels,omitempty"`
	MaxPixels int64 `json:"max_pixels,omitempty"`
	MaxAspect int64 `json:"max_aspect,omitempty"`
	Step      int64 `json:"step,omitempty"`
}

func (p ImagePixelLimits) Validate() error {
	for _, pair := range [][2]int64{{p.MinWidth, p.MaxWidth}, {p.MinHeight, p.MaxHeight}, {p.MinPixels, p.MaxPixels}, {0, p.Step}, {0, p.MaxAspect}} {
		if pair[0] < 0 || pair[1] < 0 || pair[1] > 0 && pair[0] > pair[1] || max(pair[0], pair[1]) > 1<<53-1 {
			return fmt.Errorf("invalid image pixel limits")
		}
	}
	return nil
}
