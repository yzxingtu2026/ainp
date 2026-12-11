<script setup lang="ts">
import { computed } from 'vue';

const props = defineProps<{ value: Record<string, unknown>; disabled?: boolean }>();
const emit = defineEmits<{ change: [value: Record<string, unknown>] }>();
const mapping = computed(() => (props.value.mapping ?? {}) as Record<string, unknown>);

function update(key: 'prefix' | 'text', event: Event) {
  if (props.disabled) return;
  const value = (event.target as HTMLInputElement).value;
  emit(
    'change',
    key === 'prefix'
      ? { ...props.value, prefix: value }
      : { ...props.value, mapping: { ...mapping.value, text: value } }
  );
}
</script>

<template>
  <fieldset :disabled="disabled">
    <label>
      文本前缀
      <input :value="value.prefix" @input="update('prefix', $event)" />
    </label>
    <label>
      输入文本路径
      <input :value="mapping.text" placeholder="$input/text" @input="update('text', $event)" />
    </label>
  </fieldset>
</template>
