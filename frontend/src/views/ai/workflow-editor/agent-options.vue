<script setup lang="ts">
import { computed } from 'vue';
import AppSelect from '@/components/common/app-select.vue';
import { $t } from '@/locales';
import type { AgentCatalog } from '@/service/api/workflows';
import type { Values } from '@/utils/workflow/graph';
import { agentMinimum, agentModels } from './agent';

const props = defineProps<{ value: Values; catalog?: AgentCatalog; disabled?: boolean }>();
const emit = defineEmits<{ change: [value: Values] }>();
const candidates = computed(() => agentModels(props.value, props.catalog).candidates);
const tools = computed(() => (Array.isArray(props.value.tools) ? props.value.tools.map(String) : []));
const supportsTools = computed(() => candidates.value.some(m => m.tools));
const maxOutput = computed(() => Math.max(0, ...candidates.value.map(m => m.max_output_tokens)));
const minOutput = computed(() => Math.min(...candidates.value.map(m => agentMinimum(m, props.value.reasoning_effort))));
const maxTemp = computed(() => Math.max(0, ...candidates.value.map(m => m.max_temperature)));
const levels = {
  off: 'workflow.agentOff',
  low: 'workflow.agentLow',
  medium: 'workflow.agentMedium',
  high: 'workflow.agentHigh'
} as const;
const efforts = computed(() =>
  Object.entries(levels)
    .filter(([key]) => candidates.value.some(m => Object.hasOwn(m.efforts, key)))
    .map(([value, label]) => ({ value, label: $t(label) }))
);
function set(key: string, value: unknown) {
  const next = { ...props.value, [key]: value };
  if (value == null || (Array.isArray(value) && !value.length)) Reflect.deleteProperty(next, key);
  emit('change', next);
}
</script>

<template>
  <NForm label-placement="top" :disabled="disabled">
    <NFormItem v-if="efforts.length || value.reasoning_effort" :label="$t('workflow.agentEffort')">
      <AppSelect
        clearable
        :options="efforts"
        :value="typeof value.reasoning_effort === 'string' ? value.reasoning_effort : null"
        @update:value="v => set('reasoning_effort', v)"
      />
    </NFormItem>
    <NFormItem :label="$t('workflow.agentTemp')">
      <NInputNumber
        clearable
        :min="0"
        :max="maxTemp || undefined"
        :step="0.1"
        :value="typeof value.temperature === 'number' ? value.temperature : null"
        @update:value="v => set('temperature', v)"
      />
    </NFormItem>
    <NFormItem :label="$t('workflow.agentTopP')">
      <NInputNumber
        clearable
        :min="0"
        :max="1"
        :step="0.05"
        :value="typeof value.top_p === 'number' ? value.top_p : null"
        @update:value="v => set('top_p', v)"
      />
    </NFormItem>
    <NFormItem :label="$t('workflow.agentOutput')">
      <div class="w-full">
        <NInputNumber
          clearable
          :min="1"
          :precision="0"
          :max="maxOutput || undefined"
          :value="typeof value.max_output_tokens === 'number' ? value.max_output_tokens : null"
          @update:value="v => set('max_output_tokens', v)"
        />
        <small v-if="maxOutput && Number.isFinite(minOutput)">
          {{ $t('workflow.agentOutputHint', { max: maxOutput, min: minOutput }) }}
        </small>
      </div>
    </NFormItem>
    <NFormItem :label="$t('workflow.agentTools')">
      <div class="w-full">
        <AppSelect
          multiple
          filterable
          clearable
          :disabled="disabled || (!supportsTools && !tools.length)"
          :value="tools"
          :options="
            (catalog?.tools ?? []).map(tool => ({
              value: tool.key,
              label: tool.title + ' · ' + tool.key,
              disabled: !supportsTools && !tools.includes(tool.key)
            }))
          "
          @update:value="v => set('tools', v)"
        />
        <small>{{ $t('workflow.agentToolsHint') }}</small>
      </div>
    </NFormItem>
  </NForm>
</template>
