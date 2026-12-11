<script setup lang="ts">
import { fields, matches, readJson, writeJson } from '@/utils/workflow/graph';
import type { Schema, Values } from '@/utils/workflow/graph';
import { $t } from '@/locales';
import AppSelect from '@/components/common/app-select.vue';

const props = defineProps<{
  schema: Schema;
  value: Values;
  conditionSources?: { label: string; value: string }[];
  sources?: { label: string; value: string }[];
  mapping?: Values;
  disabled?: boolean;
}>();
const emit = defineEmits<{ change: [value: Values]; map: [value: Values] }>();
function update(key: string, value: unknown, map = false) {
  const next = { ...(map ? props.mapping : props.value), [key]: value };
  if (value === null || value === undefined) Reflect.deleteProperty(next, key);
  if (map) emit('map', next);
  else emit('change', next);
}
function invalid(field: ReturnType<typeof fields>[number]) {
  if (props.mapping?.[field.key]) return false;
  const value = props.value[field.key];
  return value === undefined ? field.required : !matches(field.spec, value);
}
function jsonInput(key: string, text: string) {
  if (!text.trim()) return update(key, undefined);
  try {
    update(key, readJson(text));
  } catch {
    update(key, text);
  }
}
</script>

<template>
  <NForm :disabled="disabled" label-placement="top">
    <NFormItem
      v-for="field in fields(schema)"
      :key="field.key"
      :label="field.label"
      :required="field.required"
      :validation-status="invalid(field) ? 'error' : undefined"
    >
      <div class="w-full">
        <template v-if="!mapping?.[field.key]">
          <AppSelect
            v-if="field.spec.enum"
            :value="field.spec.enum.indexOf(value[field.key]) < 0 ? null : field.spec.enum.indexOf(value[field.key])"
            clearable
            :disabled="disabled"
            :options="field.spec.enum.map((v, i) => ({ label: String(v), value: i }))"
            @update:value="i => update(field.key, typeof i === 'number' ? field.spec.enum?.[i] : undefined)"
          />
          <NSwitch
            v-else-if="field.spec.type === 'boolean'"
            :value="value[field.key] === true"
            @update:value="v => update(field.key, v)"
          />
          <AppSelect
            v-else-if="conditionSources && field.key === 'condition'"
            tag
            filterable
            clearable
            :options="conditionSources"
            :disabled="disabled"
            :value="typeof value[field.key] === 'string' ? String(value[field.key]) : null"
            @update:value="v => update(field.key, v)"
          />
          <NInput
            v-else-if="field.spec.type === 'integer'"
            :input-props="{ inputmode: 'numeric' }"
            :value="String(value[field.key] ?? '')"
            @update:value="v => jsonInput(field.key, v)"
          />
          <NInputNumber
            v-else-if="field.spec.type === 'number' && typeof value[field.key] !== 'bigint'"
            :value="typeof value[field.key] === 'number' ? Number(value[field.key]) : null"
            :min="field.spec.minimum"
            :max="field.spec.maximum"
            @update:value="v => update(field.key, v)"
          />
          <NInput
            v-else-if="field.spec.type === 'string'"
            :value="String(value[field.key] ?? '')"
            @update:value="v => update(field.key, v)"
          />
          <NInput
            v-else
            type="textarea"
            :value="typeof value[field.key] === 'string' ? String(value[field.key]) : writeJson(value[field.key], true)"
            :placeholder="field.spec.type === 'array' ? '[]' : '{}'"
            @update:value="v => jsonInput(field.key, v)"
          />
        </template>
        <small v-if="field.help">{{ field.help }}</small>
        <AppSelect
          v-if="sources"
          clearable
          filterable
          tag
          :disabled="disabled"
          :placeholder="$t('workflow.source')"
          :value="typeof mapping?.[field.key] === 'string' ? String(mapping[field.key]) : null"
          :options="sources"
          @update:value="v => update(field.key, v, true)"
        />
      </div>
    </NFormItem>
  </NForm>
</template>
