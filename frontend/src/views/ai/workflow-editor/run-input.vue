<script setup lang="ts">
import { computed, watchEffect } from 'vue';
import type { Catalog } from '@/service/api/workflows';
import type { Values, Schema } from '@/utils/workflow/graph';
import { isObject, matches } from '@/utils/workflow/graph';
import { $t } from '@/locales';
import SchemaForm from './schema-form.vue';
const props = defineProps<{ catalog: Catalog; value: Values }>();
const emit = defineEmits<{ change: [value: Values]; valid: [valid: boolean] }>();
const inputSchema = computed<Schema>(
  () =>
    props.catalog.actions.find(a => a.action_id === 'workflow.run')?.input_schema?.properties?.input ?? {
      type: 'object',
      title: $t('workflow.input')
    }
);
const schema = computed<Schema>(() => ({ type: 'object', properties: { input: inputSchema.value } }));
watchEffect(() => emit('valid', isObject(props.value.input) && matches(inputSchema.value, props.value.input)));
function change(form: Values) {
  emit('change', form);
  emit('valid', isObject(form.input) && matches(inputSchema.value, form.input));
}
</script>

<template>
  <SchemaForm
    v-if="Object.keys(inputSchema.properties ?? {}).length"
    :schema="inputSchema"
    :value="isObject(value.input) ? value.input : {}"
    @change="change({ input: $event })"
  />
  <SchemaForm v-else :schema="schema" :value="value" @change="change" />
</template>
