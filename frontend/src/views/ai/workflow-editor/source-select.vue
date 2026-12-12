<script setup lang="ts">
import { computed, ref } from 'vue';
import { Icon } from '@iconify/vue';
import { $t } from '@/locales';
import { pickerLabel } from './labels';
import type { PickerOption } from './labels';
import SourceCascade from './source-cascade.vue';

const props = defineProps<{
  value: string | null;
  options: PickerOption[];
  disabled?: boolean;
  placeholder?: string;
}>();
const emit = defineEmits<{ 'update:value': [value: string | null] }>();

const open = ref(false);
const label = computed(() =>
  props.value ? (pickerLabel(props.options, props.value) ?? $t('workflow.bindingPathInvalid')) : null
);
function select(path: string) {
  open.value = false;
  emit('update:value', path);
}
</script>

<template>
  <div class="source-select">
    <NPopover :show="open" trigger="manual" placement="bottom-start" :width="360" @clickoutside="open = false">
      <template #trigger>
        <button
          type="button"
          class="source-trigger"
          :title="value ?? undefined"
          :disabled="disabled"
          @click="open = !open"
        >
          <span class="source-text" :class="{ placeholder: !label }">
            {{ label ?? placeholder ?? $t('workflow.source') }}
          </span>
          <Icon icon="mdi:link-variant" class="source-icon" />
        </button>
      </template>
      <SourceCascade :options="options" @select="select" @close="open = false" />
    </NPopover>
    <NButton
      v-if="value"
      size="tiny"
      quaternary
      class="source-clear"
      :disabled="disabled"
      :title="$t('workflow.clearValue')"
      @click="emit('update:value', null)"
    >
      <Icon icon="mdi:close" />
    </NButton>
  </div>
</template>

<style scoped>
.source-select {
  display: flex;
  align-items: center;
  gap: 4px;
  width: 100%;
}
.source-trigger {
  display: flex;
  flex: 1;
  align-items: center;
  gap: 6px;
  min-width: 0;
  min-height: 34px;
  padding: 0 10px;
  border: 1px solid rgba(137, 147, 165, 0.4);
  border-radius: 6px;
  background: transparent;
  font-size: 13px;
  color: inherit;
  text-align: left;
  cursor: pointer;
}
.source-trigger:hover:not(:disabled) {
  border-color: #4785cf;
}
.source-trigger:disabled {
  cursor: not-allowed;
  opacity: 0.6;
}
.source-text {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.source-text.placeholder {
  opacity: 0.55;
}
.source-icon {
  flex-shrink: 0;
  font-size: 14px;
  opacity: 0.7;
}
</style>
