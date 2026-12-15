<script setup lang="ts">
import { computed, ref } from 'vue';
import { Icon } from '@iconify/vue';
import AppSelect from '@/components/common/app-select.vue';
import { $t } from '@/locales';
import type { Schema } from '@/utils/workflow/graph';
import { inputTypes, validFieldKey } from '@/utils/workflow/manual-input';
import { mediaKinds } from '@/utils/workflow/media-ref';

const props = defineProps<{ properties: Record<string, Schema>; required: string[]; disabled?: boolean }>();
const emit = defineEmits<{ change: [value: { properties: Record<string, Schema>; required: string[] }] }>();
const rows = computed(() =>
  Object.entries(props.properties).map(([key, spec]) => ({ key, spec, required: props.required.includes(key) }))
);
const duplicate = ref(-1);
const options = computed(() => [
  ...inputTypes
    .filter(type => ['string', 'number', 'integer', 'boolean'].includes(type))
    .map(type => ({ label: $t(`workflow.manualTypes.${type}`), value: type })),
  ...mediaKinds.map(kind => ({ label: $t(`workflow.mediaType.${kind}`), value: `media:${kind}` }))
]);

function save(next: typeof rows.value) {
  if (props.disabled) return;
  duplicate.value = -1;
  emit('change', {
    properties: Object.fromEntries(next.map(row => [row.key, row.spec])),
    required: next.filter(row => row.required).map(row => row.key)
  });
}
function rename(index: number, key: string) {
  if (rows.value.some((row, i) => row.key === key && index !== i)) {
    duplicate.value = index;
    return;
  }
  save(rows.value.map((row, i) => (i === index ? { ...row, key } : row)));
}
function patch(index: number, spec: Schema) {
  save(rows.value.map((row, i) => (i === index ? { ...row, spec } : row)));
}
function typeValue(spec: Schema) {
  return spec['x-ainp-media'] ? `media:${spec['x-ainp-media']}` : (spec.type ?? 'string');
}
function changeType(index: number, type: string) {
  const title = rows.value[index].spec.title ?? '';
  const spec: Schema = type.startsWith('media:')
    ? { type: 'object', title, 'x-ainp-media': type.slice(6) as Schema['x-ainp-media'] }
    : { type, title };
  patch(index, spec);
}
function add() {
  let i = rows.value.length + 1;
  while (rows.value.some(row => row.key === 'field' + i)) i++;
  save([...rows.value, { key: 'field' + i, spec: { type: 'string', title: '' }, required: false }]);
}
</script>

<template>
  <div class="manual-subfields">
    <section v-for="(row, i) in rows" :key="i" class="subfield">
      <div class="subfield-head">
        <NInput
          :value="row.key"
          :disabled="disabled"
          :aria-label="$t('workflow.endFieldName')"
          @update:value="name => rename(i, name)"
        />
        <AppSelect
          :value="typeValue(row.spec)"
          :options="options"
          :disabled="disabled"
          :aria-label="$t('workflow.manualType')"
          @update:value="type => changeType(i, String(type))"
        />
        <NButton
          quaternary
          :disabled="disabled"
          :aria-label="$t('common.delete')"
          @click="save(rows.filter((_, j) => j !== i))"
        >
          <Icon icon="mdi:trash-can-outline" />
        </NButton>
      </div>
      <small v-if="duplicate === i || !validFieldKey(row.key)" role="alert">
        {{ $t('workflow.manualKeyInvalid') }}
      </small>
      <NFormItem
        :label="$t('workflow.manualTitle')"
        required
        :validation-status="/\p{Script=Han}/u.test(row.spec.title ?? '') ? undefined : 'error'"
      >
        <NInput
          :value="row.spec.title"
          :disabled="disabled"
          @update:value="title => patch(i, { ...row.spec, title })"
        />
      </NFormItem>
      <NFormItem :label="$t('workflow.manualRequired')">
        <NSwitch
          :value="row.required"
          :disabled="disabled"
          @update:value="required => save(rows.map((item, j) => (i === j ? { ...item, required } : item)))"
        />
      </NFormItem>
    </section>
    <NButton block dashed size="small" :disabled="disabled || rows.length >= 32" @click="add">
      {{ $t('workflow.manualSubfieldAdd') }}
    </NButton>
  </div>
</template>

<style scoped>
.manual-subfields {
  display: grid;
  gap: 6px;
}
.subfield {
  padding: 6px;
  border: 1px dashed var(--wf-border, rgba(137, 147, 165, 0.24));
  border-radius: 6px;
}
.subfield-head {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(90px, 1fr) auto;
  gap: 6px;
}
[role='alert'] {
  color: rgb(var(--error-color));
}
</style>
