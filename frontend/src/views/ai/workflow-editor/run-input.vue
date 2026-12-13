<script setup lang="ts">
import { computed, ref, watch, watchEffect } from 'vue';
import type { Catalog } from '@/service/api/workflows';
import type { Values, Schema } from '@/utils/workflow/graph';
import { isObject, matches } from '@/utils/workflow/graph';
import { $t } from '@/locales';
import SchemaForm from './schema-form.vue';
const props = defineProps<{ catalog: Catalog; value: Values; contract?: Schema | null }>();
const emit = defineEmits<{ change: [value: Values]; valid: [valid: boolean] }>();
const inputSchema = computed<Schema>(
  () =>
    props.contract ??
    props.catalog.actions.find(a => a.action_id === 'workflow.run')?.input_schema?.properties?.input ?? {
      type: 'object',
      title: $t('workflow.input')
    }
);
const schema = computed<Schema>(() => ({ type: 'object', properties: { input: inputSchema.value } }));
const editorValid = ref(true);
const missing = computed(() => {
  const value = props.value.input;
  return (props.contract?.required ?? [])
    .filter(key => !isObject(value) || !Object.hasOwn(value, key))
    .map(key => props.contract?.properties?.[key]?.title || key);
});
watch(
  () => props.contract,
  contract => {
    if (!contract) return;
    const defaults = Object.fromEntries(
      Object.entries(contract.properties ?? {})
        .filter(([, field]) => field.default !== undefined)
        .map(([key, field]) => [key, field.default])
    );
    if (Object.keys(defaults).length)
      emit('change', { input: { ...defaults, ...(isObject(props.value.input) ? props.value.input : {}) } });
  },
  { immediate: true }
);
watchEffect(() =>
  emit('valid', editorValid.value && isObject(props.value.input) && matches(inputSchema.value, props.value.input))
);
function change(form: Values) {
  emit('change', form);
}
</script>

<template>
  <SchemaForm
    v-if="!contract && Object.keys(inputSchema.properties ?? {}).length"
    :schema="inputSchema"
    :value="isObject(value.input) ? value.input : {}"
    @change="change({ input: $event })"
  />
  <SchemaForm
    v-else
    :schema="schema"
    :value="value"
    @field-valid="(_, valid) => (editorValid = valid)"
    @change="change"
  />
  <small v-if="missing.length" role="alert">{{ $t('workflow.manualMissing', { fields: missing.join(', ') }) }}</small>
</template>
