package aimodel

import (
	"errors"
	"slices"
)

var (
	ErrProtocolUnavailable = errors.New("no matching provider protocol")
	ErrProtocolAmbiguous   = errors.New("choose a provider protocol")
)

// The same projection drives the management UI and deployment validation.
// This describes the adapter ceiling, never the actual model's capabilities.
func deploymentTypes(pt ProviderType) []ModelType {
	c := pt.Capabilities
	types := []ModelType{}
	if slices.Contains(c.OutputModalities, ModalityText) {
		// Preserve the existing catalog-only types on general-purpose protocols.
		types = append(types, ModelTypeChat, ModelTypeRerank, ModelTypeTranscription)
	}
	for _, req := range []CapabilityRequirements{EmbeddingRequirements(), ImageRequirements(false), VideoRequirements(false)} {
		if Satisfies(c, req) {
			types = append(types, req.ModelType)
		}
	}
	if (pt.Protocol == ProtocolBailianTTS || pt.Protocol == ProtocolBailianQwenAudioTTS || pt.Protocol == ProtocolArkAudio) && Satisfies(c, SpeechRequirements()) {
		types = append(types, ModelTypeSpeech)
	}
	if pt.Protocol == ProtocolArkAudio && Satisfies(c, AudioRequirements()) {
		types = append(types, ModelTypeAudio)
	}
	return types
}

func (r *ProviderTypeRegistry) DeploymentProtocol(protocols []string, kind ModelType, explicit string, enabled bool) (ProviderType, error) {
	return r.selectProtocol(protocols, explicit, func(pt ProviderType) bool {
		// Anthropic belongs to the text family but has no executable embedding
		// adapter. It can only be recorded as a disabled catalog entry.
		return slices.Contains(pt.ModelTypes, kind) || (!enabled && kind == ModelTypeEmbedding && pt.Protocol == ProtocolAnthropic)
	})
}

func (r *ProviderTypeRegistry) DiscoveryProtocol(protocols []string, explicit string) (ProviderType, error) {
	return r.selectProtocol(protocols, explicit, func(pt ProviderType) bool { return pt.ModelDiscovery })
}

func (r *ProviderTypeRegistry) selectProtocol(protocols []string, explicit string, matches func(ProviderType) bool) (ProviderType, error) {
	var selected ProviderType
	ambiguous := false
	for _, protocol := range protocols {
		if explicit != "" && explicit != protocol {
			continue
		}
		pt, ok := r.Get(protocol)
		if !ok || !matches(pt) {
			continue
		}
		if explicit != "" || protocol == ProtocolOpenAICompatible {
			return pt, nil
		}
		if selected.Protocol != "" && selected.Protocol != pt.Protocol {
			ambiguous = true
		}
		selected = pt
	}
	if ambiguous {
		return ProviderType{}, ErrProtocolAmbiguous
	}
	if selected.Protocol == "" {
		return ProviderType{}, ErrProtocolUnavailable
	}
	return selected, nil
}
