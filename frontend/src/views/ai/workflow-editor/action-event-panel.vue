<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import type { Catalog } from '@/service/api/workflows';
import type { Schema, Values } from '@/utils/workflow/graph';
import { isObject, portable, readJson, writeJson } from '@/utils/workflow/graph';
import {
  byteLength,
  defaultMapping,
  escapeSegment,
  eventCandidates,
  eventPathSpec,
  eventPaths,
  findEventAction,
  maxMapping,
  resourceFields,
  validFilterValue,
  validEventPath,
  validMappingKey
} from '@/utils/workflow/action-event';
import { $t } from '@/locales';
import AppSelect from '@/components/common/app-select.vue';

const props = defineProps<{ schema: Schema; value: Values; catalog?: Catalog; disabled?: boolean }>();
const emit = defineEmits<{ change: [value: Values] }>();

const emptyCatalog: Catalog = { node_types: [], actions: [] };
const catalog = computed(() => props.catalog ?? emptyCatalog);
const actionId = computed(() => (typeof props.value.action_id === 'string' ? props.value.action_id : ''));
const action = computed(() => findEventAction(catalog.value, props.value.action_id));
const sourceInvalid = computed(() => actionId.value !== '' && !action.value);
const sourceOptions = computed(() => [
  ...eventCandidates(catalog.value).map(item => ({ label: item.name + ' · ' + item.action_id, value: item.action_id })),
  ...(sourceInvalid.value ? [{ label: actionId.value, value: actionId.value, disabled: true }] : [])
]);
const paths = computed(() => eventPaths(action.value));
const fieldTree = computed(() => {
  const item = action.value;
  if (!item) return [];
  const group = (root: 'input' | 'output', label: string) => ({
    key: '$input/' + root,
    label,
    children: (item.event_fields?.[root] ?? []).map(field => ({
      key: '$input/' + root + '/' + escapeSegment(field),
      label: field
    }))
  });
  const groups = [group('input', $t('workflow.eventInputFields')), group('output', $t('workflow.eventOutputFields'))];
  if (item.event_fields?.resource) {
    groups.push({
      key: 'resource',
      label: $t('workflow.eventResourceFields'),
      children: resourceFields.map(field => ({ key: '$input/' + field, label: field }))
    });
  }
  return groups;
});

function commit(patch: Values) {
  const next: Values = { ...props.value, ...patch };
  for (const [key, item] of Object.entries(next)) {
    if (
      item === undefined ||
      (['filters', 'mapping'].includes(key) && isObject(item) && Object.keys(item).length === 0)
    )
      Reflect.deleteProperty(next, key);
  }
  if (next.allow_workflow === false) Reflect.deleteProperty(next, 'allow_workflow');
  emit('change', next);
}

interface FilterRow {
  id: number;
  path: string;
  value: unknown;
  text: string;
  textError: boolean;
}
interface MappingRow {
  id: number;
  key: string;
  path: string;
}
let seed = 0;
const filterRows = ref<FilterRow[]>([]);
const mappingRows = ref<MappingRow[]>([]);
const defaultMappingNotice = ref('');
const maxFilters = 32;
const filtersObject = (rows: FilterRow[]) =>
  Object.fromEntries(rows.filter(row => row.path !== '').map(row => [row.path, row.textError ? row.text : row.value]));
const mappingObject = (rows: MappingRow[]) =>
  Object.fromEntries(rows.filter(row => row.key !== '').map(row => [row.key, row.path]));
watch(
  () => writeJson(isObject(props.value.filters) ? props.value.filters : {}),
  text => {
    if (text === writeJson(filtersObject(filterRows.value))) return;
    filterRows.value = Object.entries(isObject(props.value.filters) ? props.value.filters : {}).map(
      ([path, value]) => ({
        id: seed++,
        path,
        value,
        text: writeJson(value),
        textError: false
      })
    );
  },
  { immediate: true }
);
watch(
  () => writeJson(isObject(props.value.mapping) ? props.value.mapping : {}),
  text => {
    if (text === writeJson(mappingObject(mappingRows.value))) return;
    mappingRows.value = Object.entries(isObject(props.value.mapping) ? props.value.mapping : {}).map(([key, path]) => ({
      id: seed++,
      key,
      path: typeof path === 'string' ? path : writeJson(path)
    }));
  },
  { immediate: true }
);
const mappingEmpty = computed(() => Object.keys(mappingObject(mappingRows.value)).length === 0);

function filterSpec(row: FilterRow) {
  return eventPathSpec(action.value, row.path);
}
function filterError(row: FilterRow) {
  if (row.path === '') return '';
  if (!validEventPath(row.path)) return $t('workflow.eventPathInvalid');
  if (filterRows.value.some(other => other !== row && other.path === row.path)) return $t('workflow.eventDuplicate');
  if (row.textError || !validFilterValue(action.value, row.path, row.value)) return $t('workflow.eventValueInvalid');
  if (byteLength(writeJson(row.value)) > 1024) return $t('workflow.eventValueTooLarge');
  return '';
}
function mappingError(row: MappingRow) {
  if (row.key === '') return '';
  if (!validMappingKey(row.key)) return $t('workflow.eventKeyInvalid');
  if (row.path && !portable({ mapping: { [row.key]: row.path } })) return $t('workflow.eventKeyForbidden');
  if (mappingRows.value.some(other => other !== row && other.key === row.key)) return $t('workflow.eventKeyDuplicate');
  return '';
}
function mappingPathError(row: MappingRow) {
  if (row.path === '') return row.key === '' ? '' : $t('workflow.eventMappingPathRequired');
  return validEventPath(row.path) ? '' : $t('workflow.eventPathInvalid');
}
function filterPathOptions(row: FilterRow) {
  return paths.value.map(option => ({
    ...option,
    disabled: filterRows.value.some(other => other !== row && other.path === option.value)
  }));
}
function emitFilters() {
  commit({ filters: filtersObject(filterRows.value) });
}
function emitMapping() {
  commit({ mapping: mappingObject(mappingRows.value) });
}
function addFilter() {
  if (filterRows.value.length >= maxFilters) return;
  filterRows.value = [...filterRows.value, { id: seed++, path: '', value: '', text: '""', textError: false }];
}
function removeFilter(row: FilterRow) {
  filterRows.value = filterRows.value.filter(item => item !== row);
  emitFilters();
}
function setFilterPath(row: FilterRow, path: string | null) {
  const previousType = filterSpec(row)?.type;
  row.path = path ?? '';
  const nextType = filterSpec(row)?.type;
  if (previousType !== nextType) {
    row.value = nextType === 'boolean' ? false : nextType === 'number' || nextType === 'integer' ? 0 : '';
  }
  row.textError = false;
  row.text = writeJson(row.value);
  emitFilters();
}
function setFilterValue(row: FilterRow, value: unknown) {
  row.value = value;
  row.textError = false;
  row.text = writeJson(value);
  emitFilters();
}
function setFilterText(row: FilterRow, text: string) {
  row.text = text;
  try {
    const parsed = readJson(text);
    row.textError = !validFilterValue(action.value, row.path, parsed);
    if (!row.textError) row.value = parsed;
  } catch {
    row.textError = true;
  }
  emitFilters();
}
function addMapping() {
  if (mappingRows.value.length >= maxMapping) return;
  mappingRows.value = [...mappingRows.value, { id: seed++, key: '', path: '' }];
}
function removeMapping(row: MappingRow) {
  mappingRows.value = mappingRows.value.filter(item => item !== row);
  emitMapping();
}
function setMappingKey(row: MappingRow, key: string) {
  row.key = key;
  emitMapping();
}
function setMappingPath(row: MappingRow, path: string | null) {
  row.path = path ?? '';
  emitMapping();
}
function applyDefaultMapping() {
  if (!action.value) return;
  const result = defaultMapping(action.value);
  defaultMappingNotice.value =
    result.renamed + result.skipped > 0
      ? $t('workflow.eventDefaultMappingNotice', { renamed: result.renamed, skipped: result.skipped })
      : '';
  if (!Object.keys(result.mapping).length) {
    window.$message?.info($t('workflow.eventNoDefaultMapping'));
    return;
  }
  commit({ mapping: result.mapping });
}
function setSource(value: string | null) {
  const next = value || undefined;
  if (next === (actionId.value || undefined)) return;
  defaultMappingNotice.value = '';
  commit({ action_id: next, filters: undefined, mapping: undefined });
}
</script>

<template>
  <NForm :disabled="disabled" label-placement="top">
    <NFormItem
      data-field-key="action_id"
      :label="$t('workflow.eventSource')"
      required
      :validation-status="sourceInvalid || !actionId ? 'error' : undefined"
      :feedback="sourceInvalid ? $t('workflow.eventSourceInvalid') : undefined"
    >
      <AppSelect
        filterable
        clearable
        :disabled="disabled"
        :value="actionId || null"
        :options="sourceOptions"
        @update:value="v => setSource(typeof v === 'string' ? v : null)"
      />
    </NFormItem>
    <section v-if="action" class="field-tree">
      <h5>{{ $t('workflow.eventFields') }}</h5>
      <NTree :data="fieldTree" block-line default-expand-all :selectable="false" />
    </section>
    <section data-field-key="filters">
      <h5>{{ $t('workflow.eventFilters') }}</h5>
      <small class="help">{{ $t('workflow.eventFiltersHelp') }}</small>
      <small v-if="schema.properties?.filters?.description" class="help">
        {{ schema.properties.filters.description }}
      </small>
      <div v-for="row in filterRows" :key="row.id" class="row" :class="{ invalid: filterError(row) }">
        <div class="line">
          <AppSelect
            class="grow"
            tag
            filterable
            clearable
            size="small"
            :disabled="disabled"
            :value="row.path || null"
            :options="filterPathOptions(row)"
            :placeholder="$t('workflow.eventMappingPath')"
            @update:value="v => setFilterPath(row, typeof v === 'string' ? v : null)"
          />
          <NButton size="small" quaternary :disabled="disabled" @click="removeFilter(row)">
            {{ $t('common.delete') }}
          </NButton>
        </div>
        <div class="line">
          <NSwitch
            v-if="filterSpec(row)?.type === 'boolean'"
            size="small"
            :disabled="disabled"
            :value="row.value === true"
            @update:value="v => setFilterValue(row, v)"
          />
          <NInputNumber
            v-else-if="filterSpec(row)?.type === 'number'"
            class="grow"
            size="small"
            :disabled="disabled"
            :value="typeof row.value === 'number' ? row.value : null"
            :placeholder="$t('workflow.eventFilterValue')"
            @update:value="v => setFilterValue(row, v ?? null)"
          />
          <NInput
            v-else-if="filterSpec(row)?.type === 'string'"
            class="grow"
            size="small"
            :disabled="disabled"
            :value="typeof row.value === 'string' ? row.value : row.text"
            :placeholder="$t('workflow.eventFilterValue')"
            @update:value="v => setFilterValue(row, v)"
          />
          <NInput
            v-else-if="filterSpec(row)?.type === 'integer'"
            class="grow"
            size="small"
            :disabled="disabled"
            :input-props="{ inputmode: 'numeric' }"
            :value="row.text"
            :placeholder="$t('workflow.eventFilterValue')"
            @update:value="v => setFilterText(row, v)"
          />
          <NInput
            v-else
            class="grow"
            size="small"
            type="textarea"
            :disabled="disabled"
            :autosize="{ minRows: 1, maxRows: 3 }"
            :value="row.text"
            :placeholder="$t('workflow.eventFilterValue')"
            @update:value="v => setFilterText(row, v)"
          />
        </div>
        <small v-if="filterError(row)" class="error">{{ filterError(row) }}</small>
      </div>
      <NButton
        size="small"
        dashed
        :disabled="disabled || !action || filterRows.length >= maxFilters"
        @click="addFilter"
      >
        {{ $t('workflow.eventAddFilter') }}
      </NButton>
    </section>
    <section data-field-key="mapping">
      <h5>{{ $t('workflow.eventMapping') }}</h5>
      <small v-if="schema.properties?.mapping?.description" class="help">
        {{ schema.properties.mapping.description }}
      </small>
      <NAlert v-if="mappingEmpty" type="warning" class="mapping-warning">
        {{ $t('workflow.eventMappingEmpty') }}
        <NButton size="small" :disabled="disabled || !action" @click="applyDefaultMapping">
          {{ $t('workflow.eventDefaultMapping') }}
        </NButton>
      </NAlert>
      <div v-for="row in mappingRows" :key="row.id" class="row">
        <div class="line">
          <NInput
            class="grow"
            size="small"
            :disabled="disabled"
            :value="row.key"
            :status="mappingError(row) ? 'error' : undefined"
            :placeholder="$t('workflow.eventMappingKey')"
            @update:value="v => setMappingKey(row, v)"
          />
          <NButton size="small" quaternary :disabled="disabled" @click="removeMapping(row)">
            {{ $t('common.delete') }}
          </NButton>
        </div>
        <div class="line">
          <AppSelect
            class="grow"
            tag
            filterable
            clearable
            size="small"
            :disabled="disabled"
            :value="row.path || null"
            :options="paths"
            :status="mappingPathError(row) ? 'error' : undefined"
            :placeholder="$t('workflow.eventMappingPath')"
            @update:value="v => setMappingPath(row, typeof v === 'string' ? v : null)"
          />
        </div>
        <small v-if="mappingError(row) || mappingPathError(row)" class="error">
          {{ mappingError(row) || mappingPathError(row) }}
        </small>
      </div>
      <NSpace size="small">
        <NButton
          size="small"
          dashed
          :disabled="disabled || !action || mappingRows.length >= maxMapping"
          @click="addMapping"
        >
          {{ $t('workflow.eventAddMapping') }}
        </NButton>
        <NButton size="small" :disabled="disabled || !action" @click="applyDefaultMapping">
          {{ $t('workflow.eventDefaultMapping') }}
        </NButton>
      </NSpace>
      <small v-if="defaultMappingNotice" class="help">{{ defaultMappingNotice }}</small>
    </section>
    <NFormItem data-field-key="allow_workflow" :label="$t('workflow.eventAllowWorkflow')">
      <NSwitch
        :disabled="disabled"
        :value="value.allow_workflow === true"
        @update:value="v => commit({ allow_workflow: v })"
      />
    </NFormItem>
  </NForm>
</template>

<style scoped lang="scss">
section {
  margin: 14px 0;
}
h5 {
  margin: 0 0 4px;
  font-size: 13px;
  font-weight: 600;
}
.help {
  display: block;
  margin-bottom: 6px;
  opacity: 0.7;
}
.field-tree {
  padding: 8px;
  border: 1px solid #8993a540;
  border-radius: 6px;
}
.row {
  margin: 8px 0;
  padding: 8px;
  border: 1px solid #8993a540;
  border-radius: 6px;
}
.row.invalid {
  border-color: #d0305080;
}
.line {
  display: flex;
  gap: 6px;
  align-items: center;
}
.line + .line {
  margin-top: 6px;
}
.grow {
  flex: 1;
  min-width: 0;
}
.error {
  display: block;
  margin-top: 4px;
  color: #d03050;
}
.mapping-warning {
  margin-bottom: 8px;
}
</style>
