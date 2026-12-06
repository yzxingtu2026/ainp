<script setup lang="ts">
import { computed, watch } from 'vue';
import { $t } from '@/locales';
import type { ReasoningEffort } from '@/composables/use-run-model-options';

const props = defineProps<{
  models: Api.AI.AvailableChatModel[];
  defaultAlias: string;
  disabled?: boolean;
}>();
const modelAlias = defineModel<string>('modelAlias', { default: '' });
const reasoningEffort = defineModel<ReasoningEffort>('reasoningEffort', { default: '' });
const selectedAlias = computed({
  get: () => modelAlias.value || props.defaultAlias,
  set: value => {
    modelAlias.value = value === props.defaultAlias ? '' : value;
  }
});
const selectedModel = computed(() => props.models.find(item => item.code === selectedAlias.value));
watch(selectedModel, model => {
  if (model && reasoningEffort.value && !model.available_efforts.includes(reasoningEffort.value))
    reasoningEffort.value = '';
});
</script>

<template>
  <div class="run-model-options" :aria-label="$t('page.aiWorkspace.runOptions')">
    <label>
      <span>{{ $t('page.aiWorkspace.modelChoice') }}</span>
      <select v-model="selectedAlias" :disabled="disabled" :aria-label="$t('page.aiWorkspace.modelChoice')">
        <option v-if="defaultAlias && !models.some(item => item.code === defaultAlias)" :value="defaultAlias">
          {{ defaultAlias }}
        </option>
        <option v-for="item in models" :key="item.code" :value="item.code">
          {{ item.display_name || item.code }} ({{ item.code }})
        </option>
      </select>
    </label>
    <label>
      <span>{{ $t('page.aiWorkspace.reasoningEffort') }}</span>
      <select
        v-model="reasoningEffort"
        :disabled="disabled || !selectedModel?.available_efforts.length"
        :aria-label="$t('page.aiWorkspace.reasoningEffort')"
      >
        <option value="">{{ $t('page.aiWorkspace.effortDefault') }}</option>
        <option v-if="selectedModel?.available_efforts.includes('off')" value="off">
          {{ $t('page.aiWorkspace.effortOff') }}
        </option>
        <option v-if="selectedModel?.available_efforts.includes('low')" value="low">
          {{ $t('page.aiWorkspace.effortLow') }}
        </option>
        <option v-if="selectedModel?.available_efforts.includes('medium')" value="medium">
          {{ $t('page.aiWorkspace.effortMedium') }}
        </option>
        <option v-if="selectedModel?.available_efforts.includes('high')" value="high">
          {{ $t('page.aiWorkspace.effortHigh') }}
        </option>
      </select>
    </label>
    <span v-if="selectedModel && !selectedModel.available_efforts.length" class="run-model-options__hint">
      {{ $t('page.aiWorkspace.reasoningUnavailable') }}
    </span>
  </div>
</template>

<style scoped>
.run-model-options {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  padding: 0 4px 8px;
  font-size: 12px;
}
.run-model-options label {
  display: inline-flex;
  align-items: center;
  gap: 5px;
}
.run-model-options select {
  max-width: 190px;
  border: 1px solid rgba(127, 127, 127, 0.3);
  border-radius: 6px;
  background: rgb(var(--container-bg-color));
  padding: 3px 6px;
}
.run-model-options__hint {
  color: rgba(127, 127, 127, 0.9);
}
</style>
