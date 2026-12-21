package aimodelruntime

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/attachment"
)

const (
	SpeechGenerationTaskType = "ai.speech_generation"
	AudioGenerationTaskType  = "ai.audio_generation"
)

func AudioAttachmentID(taskType, taskID string) string {
	return uuid.NewSHA1(uuid.NameSpaceURL, []byte(taskType+":"+taskID)).String()
}

// AudioAttachmentLookup returns authorized attachment metadata only, or nil for a missing ID.
type AudioAttachmentLookup func(context.Context, string) (*ContentPart, error)

// GeneratedAudioName limits canonical names to server-selected, playable containers.
func GeneratedAudioName(taskType, mediaType string) string {
	ext := map[string]string{"audio/wav": "wav", "audio/mpeg": "mp3", "audio/ogg": "ogg"}[mediaType]
	if ext == "" {
		return ""
	}
	switch taskType {
	case SpeechGenerationTaskType:
		return "generated-speech." + ext
	case AudioGenerationTaskType:
		return "generated-audio." + ext
	}
	return ""
}

type AudioMetadata struct {
	FileName   string `json:"file_name,omitempty"`
	MediaType  string `json:"media_type"`
	SizeBytes  int64  `json:"size_bytes"`
	DurationMS int64  `json:"duration_ms,omitempty"`
}

func (p ContentPart) validateOutputAudio(role Role) error {
	if role != RoleAssistant || p.Type != PartOutputAudio || !mediaReferenceID.MatchString(p.AudioAttachmentID) || !mediaReferenceID.MatchString(p.AttachmentRevision) {
		return fmt.Errorf("output_audio requires a bounded assistant attachment reference")
	}
	if p.Text != "" || p.Video != nil || p.VideoAttachmentID != "" || p.ImageAttachmentID != "" || p.ImageDetail != "" || p.FileAttachmentID != "" || p.ToolCallID != "" || p.RetryOfToolCallID != "" || p.ToolName != "" || p.Presentation != nil || len(p.Arguments) != 0 || len(p.Result) != 0 || p.ResolvedImage != nil || p.DerivedSource != nil {
		return fmt.Errorf("output_audio only accepts an audio reference and metadata")
	}
	a := p.Audio
	if a == nil || (a.MediaType != "audio/wav" && a.MediaType != "audio/mpeg" && a.MediaType != "audio/ogg") || a.SizeBytes <= 0 || a.SizeBytes > attachment.DefaultAudioSizeBytes || a.DurationMS < 0 {
		return fmt.Errorf("invalid audio metadata")
	}
	if a.FileName != "" && a.FileName != GeneratedAudioName(AudioGenerationTaskType, a.MediaType) && a.FileName != GeneratedAudioName(SpeechGenerationTaskType, a.MediaType) {
		return fmt.Errorf("invalid generated audio name")
	}
	return nil
}

func (p ContentPart) ProjectOutputAudio() (ContentPart, error) {
	if err := p.validateOutputAudio(RoleAssistant); err != nil {
		return ContentPart{}, err
	}
	summary := fmt.Sprintf("音频附件 %s，%s，%d 字节", p.AudioAttachmentID, p.Audio.MediaType, p.Audio.SizeBytes)
	if p.Audio.DurationMS > 0 {
		summary += fmt.Sprintf("，%d 毫秒", p.Audio.DurationMS)
	}
	return ContentPart{Type: PartOutputText, Text: summary + "。用户可以播放附件。模型未收到音频，请勿声称听过内容。"}, nil
}
