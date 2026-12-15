<script setup lang="ts">
import { computed } from 'vue';
import AppSelect from '@/components/common/app-select.vue';
import { $t } from '@/locales';
import type { Catalog } from '@/service/api/workflows';
import type { Values } from '@/utils/workflow/graph';
import { agentMaterials, agentIssue, switchAgentMode } from './agent';
import AgentOutput from './agent-output.vue';
import TemplateInput from './template-input.vue';

const props = defineProps<{ value: Values; catalog?: Catalog; disabled?: boolean }>();
const emit = defineEmits<{ change: [value: Values] }>();
const custom = computed(() => props.value.mode === 'custom');
const releases = computed(() => props.catalog?.agent?.releases ?? []);
const releaseIndex = computed(() =>
  releases.value.findIndex(r => r.code === props.value.agent_code && r.version === props.value.agent_version)
);
const materials = computed(() => agentMaterials(props.value, props.catalog?.agent));
const knowledgeCodes = computed(() =>
  Array.isArray(props.value.knowledge_codes) ? props.value.knowledge_codes.map(String) : []
);
const issue = computed(() => agentIssue(props.value, props.catalog?.agent));
function chooseRelease(index: unknown) {
  if (typeof index !== 'number') return;
  const release = releases.value[index];
  const next = { ...props.value, agent_code: release.code, agent_version: release.version };
  Reflect.deleteProperty(next, 'reference_tools');
  Reflect.deleteProperty(next, 'knowledge_codes');
  emit('change', next);
}
function set(key: string, value: unknown) {
  const next = { ...props.value, [key]: value };
  if (value == null || value === '') Reflect.deleteProperty(next, key);
  emit('change', next);
}
</script>

<template>
  <NForm label-placement="top" :disabled="disabled" class="agent-panel">
    <NRadioGroup
      :value="custom ? 'custom' : 'reference'"
      @update:value="mode => emit('change', switchAgentMode(value, mode === 'custom' ? 'custom' : 'reference'))"
    >
      <NRadioButton value="custom">{{ $t('workflow.agentCustom') }}</NRadioButton>
      <NRadioButton value="reference">{{ $t('workflow.agentReference') }}</NRadioButton>
    </NRadioGroup>
    <p class="my-2 text-xs opacity-75">{{ $t('workflow.agentSwitch') }}</p>
    <NFormItem
      v-if="!custom"
      required
      :label="$t('workflow.agentRelease')"
      :validation-status="releaseIndex < 0 ? 'error' : undefined"
    >
      <div class="w-full">
        <AppSelect
          filterable
          :value="releaseIndex < 0 ? null : releaseIndex"
          :options="releases.map((r, i) => ({ label: r.name + ' · ' + r.code + ' · v' + r.version, value: i }))"
          @update:value="chooseRelease"
        />
        <small>{{ $t('workflow.agentInheritance') }}</small>
      </div>
    </NFormItem>
    <NFormItem data-field-key="system_prompt" :label="$t(custom ? 'workflow.agentSystem' : 'workflow.agentSupplement')">
      <TemplateInput
        :options="[]"
        :value="String(value.system_prompt ?? '')"
        multiline
        literal
        :disabled="disabled"
        @change="v => set('system_prompt', v)"
      />
    </NFormItem>
    <NFormItem v-if="!custom" :label="$t('workflow.agentTemplate')">
      <TemplateInput
        :options="[]"
        :value="String(value.message_template ?? '')"
        multiline
        literal
        :disabled="disabled"
        @change="v => set('message_template', v)"
      />
    </NFormItem>
    <NFormItem
      data-field-key="knowledge_codes"
      :label="$t('workflow.agentKnowledge')"
      :validation-status="issue === 'workflow.agentKnowledgeMissing' ? 'error' : undefined"
    >
      <div class="w-full">
        <AppSelect
          multiple
          filterable
          clearable
          :max-tag-count="3"
          :value="knowledgeCodes"
          :options="materials.knowledge.map(k => ({ value: k.code, label: k.name }))"
          @update:value="v => set('knowledge_codes', Array.isArray(v) && v.length ? v : undefined)"
        />
        <small>{{ $t(custom ? 'workflow.agentKnowledgeHint' : 'workflow.agentKnowledgeBound') }}</small>
      </div>
    </NFormItem>
    <NFormItem :label="$t('workflow.agentTimeout')">
      <div class="w-full">
        <NInputNumber
          :value="typeof value.timeout_seconds === 'number' ? value.timeout_seconds : null"
          clearable
          :precision="0"
          :min="1"
          :max="value.mode ? undefined : 600"
          @update:value="v => set('timeout_seconds', v)"
        />
        <small>{{ $t(value.mode ? 'workflow.agentNoDeadline' : 'workflow.agentLegacyTimeout') }}</small>
      </div>
    </NFormItem>
    <AgentOutput :value="value" :disabled="disabled" @change="v => emit('change', v)" />
    <NAlert v-if="issue" type="warning" class="mb-3">{{ $t(issue) }}</NAlert>
  </NForm>
</template>
