package aimodelruntime

import (
	"errors"
	"slices"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
)

const AliasPermission = "ai.alias_list"

type ChatOptions struct {
	ReasoningEffort string   `json:"reasoning_effort,omitempty" title:"推理强度"`
	Temperature     *float64 `json:"temperature,omitempty" title:"采样温度"`
	MaxOutputTokens *int64   `json:"max_output_tokens,omitempty" title:"单次最大输出词元数"`
}

// ChatModelOption exposes the effective adapter/deployment intersection only.
type ChatModelOption struct {
	Alias          string  `json:"alias" title:"模型别名"`
	DisplayName    string  `json:"display_name" title:"显示名"`
	Tools          bool    `json:"tools" title:"工具调用"`
	MaxOutput      int64   `json:"max_output_tokens" title:"单次输出上限"`
	MaxTemperature float64 `json:"max_temperature" title:"温度上限"`
	// Each reasoning level has a minimum output reservation.
	Efforts         map[string]int64 `json:"efforts" title:"推理强度与最小输出"`
	DefaultThinking int64            `json:"default_thinking,omitempty" title:"默认推理预留"`
}

func ProjectChat(m *aimodel.ResolvedModel) (ChatModelOption, error) {
	var out ChatModelOption
	unavailable := errors.New("model_alias：语言模型不可用或不支持流式文本")
	if m == nil || m.ModelType != aimodel.ModelTypeChat || !aimodel.Satisfies(m.Capabilities, ChatRequirements()) {
		return out, unavailable
	}
	if _, err := aimodel.ResolveContextBudget(m.Limits); err != nil {
		return out, unavailable
	}
	out.Tools = slices.Contains(m.Capabilities.Features, aimodel.FeatureToolCalling)
	out.MaxOutput = m.Limits.MaxOutputTokens
	out.MaxTemperature = 2
	out.Efforts = map[string]int64{}
	switch m.Protocol {
	case aimodel.ProtocolOpenAI, aimodel.ProtocolOpenAICompatible:
	case aimodel.ProtocolAnthropic:
		out.MaxTemperature = 1
		if raw, ok := m.Config["thinking_budget_tokens"]; ok {
			v, ok := raw.(float64)
			if !ok || v < 1024 || v != float64(int64(v)) {
				return out, unavailable
			}
			out.DefaultThinking = int64(v)
		}
	default:
		return out, unavailable
	}
	if slices.Contains(m.Capabilities.Features, aimodel.FeatureReasoning) {
		if m.Protocol != aimodel.ProtocolOpenAI {
			out.Efforts["off"] = 1
		}
		for effort, budget := range map[string]int64{"low": 1024, "medium": 2048, "high": 4096} {
			minimum := int64(1)
			if m.Protocol == aimodel.ProtocolAnthropic {
				minimum = budget + 1
			}
			if minimum <= out.MaxOutput {
				out.Efforts[effort] = minimum
			}
		}
	}
	return out, nil
}

func ChatRequirements() aimodel.CapabilityRequirements {
	return aimodel.CapabilityRequirements{ModelType: aimodel.ModelTypeChat, InputModalities: []aimodel.Modality{aimodel.ModalityText}, OutputModalities: []aimodel.Modality{aimodel.ModalityText}, Features: []aimodel.Feature{aimodel.FeatureStreaming}}
}

func (m ChatModelOption) Check(opts ChatOptions, tools bool) error {
	if tools && !m.Tools {
		return errors.New("tools：当前模型不支持工具调用")
	}
	limit := m.MaxOutput
	if opts.MaxOutputTokens != nil {
		limit = *opts.MaxOutputTokens
	}
	if limit < 1 || limit > m.MaxOutput {
		return errors.New("max_output_tokens：单次输出超出模型允许范围")
	}
	minOutput := m.DefaultThinking + 1
	if opts.ReasoningEffort != "" {
		var ok bool
		minOutput, ok = m.Efforts[opts.ReasoningEffort]
		if !ok {
			return errors.New("reasoning_effort：当前模型不支持该推理强度")
		}
	}
	if limit < minOutput {
		return errors.New("max_output_tokens：单次输出不足以容纳推理预留")
	}
	if t := opts.Temperature; t != nil && (*t < 0 || *t > m.MaxTemperature || minOutput > 1 && *t != 1) {
		return errors.New("temperature：温度超出模型范围或与推理强度冲突")
	}
	return nil
}
