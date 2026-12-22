package workflow

import (
	"encoding/json"
	"slices"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
)

// MediaKind separates the deployment kind from the resulting attachment type.
// Descriptors are fixed at build time, like the corresponding trusted executors.
type MediaKind struct {
	ID                                                     aimodel.ModelType
	NodeType, Title, InputField, OutputMedia, DeferredCode string
	MaxCharacters                                          int
	ReferenceRules                                         ReferenceRules
	arguments                                              []string
	output                                                 func(map[string]any)
	requirements                                           func() aimodel.CapabilityRequirements
}

type ReferenceRules struct {
	MediaType string
	Max       int
	roles     []string
}

func (r ReferenceRules) AllowsRole(role string) bool { return slices.Contains(r.roles, role) }
func (k MediaKind) AllowsArgument(field string) bool {
	return field == "model_alias" || field == k.InputField || slices.Contains(k.arguments, field)
}
func (k MediaKind) Requirements() aimodel.CapabilityRequirements { return k.requirements() }

// Both visual nodes published the same schema in v1. Keep the shared fields
// and role enum on the wire. Only video accepts roles during admission.
var visualFields = []string{"size", "aspect_ratio", "n", "output_format", "background", "watermark", "resolution", "duration", "ratio", "generate_audio", "references"}
var videoRoles = []string{"first_frame", "last_frame", "reference_image"}
var mediaKinds = []MediaKind{
	{ID: aimodel.ModelTypeImage, NodeType: "image.generate", Title: "生成图片", InputField: "prompt", OutputMedia: "image", output: imageFields, DeferredCode: "model",
		arguments: visualFields, ReferenceRules: ReferenceRules{MediaType: "image", Max: aimodelruntime.MaxImageReferences}, requirements: func() aimodel.CapabilityRequirements { return aimodel.ImageRequirements(false) }},
	{ID: aimodel.ModelTypeVideo, NodeType: "video.generate", Title: "生成视频", InputField: "prompt", OutputMedia: "video", output: videoFields, DeferredCode: "model",
		arguments: visualFields, ReferenceRules: ReferenceRules{MediaType: "image", Max: aimodelruntime.MaxVideoReferenceImages, roles: videoRoles}, requirements: func() aimodel.CapabilityRequirements { return aimodel.VideoRequirements(false) }},
	{ID: aimodel.ModelTypeSpeech, NodeType: "speech.synthesize", Title: "语音合成", InputField: "text", MaxCharacters: 600, OutputMedia: "audio", output: audioFields, DeferredCode: "model",
		arguments: []string{"voice", "language", "instruction", "output_format"}, requirements: aimodel.SpeechRequirements},
	{ID: aimodel.ModelTypeAudio, NodeType: "audio.generate", Title: "音频生成", InputField: "prompt", MaxCharacters: 10000, OutputMedia: "audio", output: audioFields, DeferredCode: "model",
		arguments: []string{"voice", "sample_rate", "instruction", "output_format"}, requirements: aimodel.AudioRequirements},
}

func MediaKindForNode(nodeType string) (MediaKind, bool) {
	for _, k := range mediaKinds {
		if k.NodeType == nodeType {
			return k, true
		}
	}
	return MediaKind{}, false
}
func MediaKindForModel(id aimodel.ModelType) (MediaKind, bool) {
	for _, k := range mediaKinds {
		if k.ID == id {
			return k, true
		}
	}
	return MediaKind{}, false
}
func IsMediaNode(n Node) bool                     { _, ok := MediaKindForNode(n.Type); return ok }
func (k MediaKind) OutputSchema() json.RawMessage { return mediaOutputSchema(k.OutputMedia, k.output) }
