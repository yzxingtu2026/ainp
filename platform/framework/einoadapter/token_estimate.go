package einoadapter

import (
	"encoding/json"
	"fmt"

	"github.com/cloudwego/eino/adk/middlewares/summarization"
	"github.com/cloudwego/eino/schema"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
)

// estimateStateTokens follows Eino's default counter: the latest assistant
// usage is the base, then text and fixed-cost media after that message are
// added. A turn reconstructed from canonical history has no ResponseMeta; its
// caller supplies the persisted usage as a floor instead.
func estimateStateTokens(input *summarization.TokenCounterInput) (int, error) {
	if input == nil {
		return 0, nil
	}
	base, start := 0, 0
	for i := len(input.Messages) - 1; i >= 0; i-- {
		m := input.Messages[i]
		if m != nil && m.Role == schema.Assistant && m.ResponseMeta != nil && m.ResponseMeta.Usage != nil && m.ResponseMeta.Usage.TotalTokens > 0 {
			base, start = m.ResponseMeta.Usage.TotalTokens, i+1
			break
		}
	}
	for _, m := range input.Messages[start:] {
		base += estimateMessageTokens(m)
	}
	for _, tool := range input.Tools {
		if tool == nil {
			continue
		}
		copy := *tool
		copy.Extra = nil
		encoded, err := json.Marshal(&copy)
		if err != nil {
			return 0, fmt.Errorf("estimate tool tokens: %w", err)
		}
		base += len(encoded) / 4
	}
	return base, nil
}

func estimateMessageTokens(m *schema.Message) int {
	if m == nil {
		return 0
	}
	chars, media := 0, 0
	if m.Role == schema.Assistant {
		if len(m.AssistantGenMultiContent) > 0 {
			hasReasoning := false
			for _, part := range m.AssistantGenMultiContent {
				switch part.Type {
				case schema.ChatMessagePartTypeText:
					chars += len(part.Text)
				case schema.ChatMessagePartTypeReasoning:
					hasReasoning = true
					if part.Reasoning != nil {
						chars += len(part.Reasoning.Text)
					}
				case schema.ChatMessagePartTypeImageURL, schema.ChatMessagePartTypeAudioURL, schema.ChatMessagePartTypeVideoURL, schema.ChatMessagePartTypeFileURL:
					media++
				}
			}
			if !hasReasoning {
				chars += len(m.ReasoningContent)
			}
		} else {
			chars += len(m.Content) + len(m.ReasoningContent)
		}
		for _, call := range m.ToolCalls {
			chars += len(call.Function.Name) + len(call.Function.Arguments)
		}
	} else if len(m.UserInputMultiContent) > 0 {
		for _, part := range m.UserInputMultiContent {
			switch part.Type {
			case schema.ChatMessagePartTypeText:
				chars += len(part.Text)
			case schema.ChatMessagePartTypeImageURL, schema.ChatMessagePartTypeAudioURL, schema.ChatMessagePartTypeVideoURL, schema.ChatMessagePartTypeFileURL:
				media++
			case schema.ChatMessagePartTypeToolSearchResult:
				if part.ToolSearchResult != nil {
					for _, tool := range part.ToolSearchResult.Tools {
						chars += len(tool.Name) + len(tool.Desc)
						if encoded, err := json.Marshal(tool.ParamsOneOf); err == nil {
							chars += len(encoded)
						}
					}
				}
			}
		}
	} else {
		chars += len(m.Content)
	}
	return chars/4 + media*aimodelruntime.MultimodalTokenEstimate
}
