package tests

import (
	"path/filepath"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
)

func TestAIRegistrationTranslationKeysExist(t *testing.T) {
	if err := i18n.LoadDir(filepath.Join("..", "i18n")); err != nil {
		t.Fatal(err)
	}
	keys := []string{
		"permission_group.ai.audio_generation", "ai.audio.model_unavailable", "ai.audio.check_result", "notification.ai.audio_generated.name", "notification.ai.audio_generated.description",
		"capability.ai.name", "capability.ai.description",
		"permission_group.ai.provider_management", "permission_group.ai.model_catalog", "permission_group.ai.agent_management",
		"permission_group.ai.agent_slot_management", "permission_group.ai.agent_slot_preferences",
		"menu.ai.root.title", "menu.ai.providers.title", "menu.ai.models.title", "menu.ai.agents.title", "menu.ai.knowledge.title", "menu.ai.workspace.title",
		"menu.ai.agent_slots.title",
		"action.ai.agent_slot_list.name", "action.ai.agent_slot_list.description",
		"action.ai.agent_slot_get.name", "action.ai.agent_slot_get.description",
		"action.ai.agent_slot_update.name", "action.ai.agent_slot_update.description",
		"action.ai.agent_slot_reset.name", "action.ai.agent_slot_reset.description",
		"action.ai.agent_slot_reconcile.name", "action.ai.agent_slot_reconcile.description",
		"action.ai.agent_slot_preference_get.name", "action.ai.agent_slot_preference_get.description",
		"action.ai.agent_slot_preference_update.name", "action.ai.agent_slot_preference_update.description",
		"action.ai.agent_slot_preference_reset.name", "action.ai.agent_slot_preference_reset.description",
		"action.ai.conversation_create_for_slot.name", "action.ai.conversation_create_for_slot.description",
		"ai.model.streaming_not_supported", "ai.model.vision_not_supported", "ai.model.capability_not_supported",
		"model.context_budget_invalid",
		"ai.provider.disable_first",
		"ai.provider.clear_deployments",
		"ai.catalog.still_referenced",
		"ai.provider.invalid_protocols",
		"ai.provider.invalid_config",
		"ai.provider.protocol_in_use",
		"ai.provider.choose_protocol",
		"ai.provider_discovery.unsupported",
		"ai.deployment.invalid_protocol",
		"ai.deployment.chat_protocol_required",
		"ai.deployment.embedding_protocol_required",
		"ai.deployment.image_protocol_required",
		"ai.deployment.video_protocol_required",
		"ai.deployment.speech_protocol_required", "ai.deployment.audio_protocol_required", "ai.deployment.audio_capabilities_required",
		"setting.definition.ai.speech.title", "setting.field.ai.speech.alias", "setting.definition.ai.audio.title", "setting.field.ai.audio.alias",
		"setting.definition.ai.audio_timeout.title", "setting.field.ai.audio_timeout.seconds",
		"ai.deployment.image_parameters_required",

		"ai.provider_discovery.credential_rejected", "ai.provider_discovery.endpoint_not_found",
		"ai.provider_discovery.unreachable", "ai.provider_discovery.timeout", "ai.provider_discovery.rate_limited",
		"ai.provider_discovery.invalid_response", "ai.provider_discovery.upstream_error",
		"ai.provider_discovery.rejected", "ai.provider_discovery.failed",
	}
	actions := []string{
		"speech_synthesize", "audio_generate",
		"provider_type_list", "provider_list", "provider_get", "provider_create", "provider_update",
		"provider_delete", "provider_status_update", "provider_discover_models", "deployment_list", "deployment_get",
		"deployment_create", "deployment_import", "deployment_update", "deployment_status_update",
		"deployment_delete",
		"alias_list", "alias_upsert", "alias_delete",
		"agent_list", "agent_get", "agent_create", "agent_update", "agent_duplicate", "agent_status_update",
		"agent_version_list", "agent_version_get", "agent_version_create", "agent_version_publish",
		"agent_tool_search", "agent_tool_list", "agent_tool_bind", "agent_tool_unbind",
		"agent_diagnostics_get", "agent_builtin_reconcile",
	}
	for _, actionID := range actions {
		keys = append(keys, "action.ai."+actionID+".name", "action.ai."+actionID+".description")
	}
	for _, lang := range []string{i18n.LangZhCN, i18n.LangEn} {
		for _, key := range keys {
			if translated := i18n.T(lang, key); translated == key || translated == "" {
				t.Errorf("missing %s translation for %s", lang, key)
			}
		}
	}
}
