package aimodelruntime

import (
	"context"
	"errors"
	"reflect"
	"slices"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
)

const AliasPermission = "ai.alias_list"

type ChatOptions struct {
	ReasoningEffort string   `json:"reasoning_effort,omitempty" title:"推理强度"`
	TopP            *float64 `json:"top_p,omitempty" title:"核采样概率"`
	Temperature     *float64 `json:"temperature,omitempty" title:"采样温度"`
	MaxOutputTokens *int64   `json:"max_output_tokens,omitempty" title:"单次最大输出词元数"`
}

// ChatModelOption exposes the effective adapter/deployment intersection only.
type ChatModelOption struct {
	MaxImages      int     `json:"max_images" title:"可用图片数"`
	Alias          string  `json:"alias" title:"模型别名"`
	DisplayName    string  `json:"display_name" title:"显示名"`
	Tools          bool    `json:"tools" title:"工具调用"`
	MaxOutput      int64   `json:"max_output_tokens" title:"单次输出上限"`
	MaxTemperature float64 `json:"max_temperature" title:"温度上限"`
	// Each reasoning level has a minimum output reservation.
	Efforts         map[string]int64 `json:"efforts" title:"推理强度与最小输出"`
	DefaultThinking int64            `json:"default_thinking,omitempty" title:"默认推理预留"`
}

// ThinkingBudget is shared by the catalog, validation and Eino options.
func ThinkingBudget(effort string) int64 {
	switch effort {
	case "low":
		return 1024
	case "medium":
		return 2048
	case "high":
		return 4096
	}
	return 0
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
	if slices.Contains(m.Capabilities.InputModalities, aimodel.ModalityImage) && slices.Contains(m.Capabilities.Features, aimodel.FeatureVision) {
		out.MaxImages = MaxNativeImagesPerRequest
		if m.Limits.MaxInputImages > 0 {
			out.MaxImages = int(min(int64(out.MaxImages), m.Limits.MaxInputImages))
		}
	}
	out.Tools = slices.Contains(m.Capabilities.Features, aimodel.FeatureToolCalling)
	out.MaxOutput = min(m.Limits.MaxOutputTokens, 1000000)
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
		for _, effort := range []string{"low", "medium", "high"} {
			minimum := int64(1)
			if m.Protocol == aimodel.ProtocolAnthropic {
				minimum = ThinkingBudget(effort) + 1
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
	if p := opts.TopP; p != nil && (*p <= 0 || *p > 1 || minOutput > 1 && *p < 0.95) {
		return errors.New("top_p：核采样概率超出模型范围或与推理强度冲突")
	}
	if t := opts.Temperature; t != nil && (*t < 0 || *t > m.MaxTemperature || minOutput > 1 && *t != 1) {
		return errors.New("temperature：温度超出模型范围或与推理强度冲突")
	}
	return nil
}

// ChatTarget pins a worker's validation to the deployment used by the Eino
// factory. It does not retain credentials or persist provider configuration.
type ChatTarget struct {
	provider, deployment, protocol, remote, endpoint string
	limits                                           aimodel.Limits
	features                                         []aimodel.Feature
	inputs                                           []aimodel.Modality
	thinking                                         any
}
type chatTargetKey struct{}

func NewChatTarget(m *aimodel.ResolvedModel) *ChatTarget {
	return &ChatTarget{m.ProviderID, m.DeploymentID, m.Protocol, m.RemoteModelID, m.BaseURL, m.Limits, slices.Clone(m.Capabilities.Features), slices.Clone(m.Capabilities.InputModalities), m.Config["thinking_budget_tokens"]}
}
func WithChatTarget(ctx context.Context, t *ChatTarget) context.Context {
	return context.WithValue(ctx, chatTargetKey{}, t)
}
func CheckChatTarget(ctx context.Context, m *aimodel.ResolvedModel) error {
	t, _ := ctx.Value(chatTargetKey{}).(*ChatTarget)
	if t != nil && (m == nil || !aimodel.Satisfies(m.Capabilities, ChatRequirements()) || !reflect.DeepEqual(t, NewChatTarget(m))) {
		return errors.New("model_alias：模型配置已变更，请重新运行")
	}
	return nil
}
