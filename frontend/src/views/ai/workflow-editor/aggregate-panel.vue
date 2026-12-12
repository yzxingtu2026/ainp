<script setup lang="ts">
import { computed } from 'vue';
import { Icon } from '@iconify/vue';
import { $t } from '@/locales';
import type { Catalog } from '@/service/api/workflows';
import { aggregateGroups, validGroupName } from '@/utils/workflow/aggregate';
import type { AggregateGroup } from '@/utils/workflow/aggregate';
import type { Graph, Values } from '@/utils/workflow/graph';
import { candidateIssues } from './catalog';
import { bindingDisplay } from './labels';
import type { PickerOption } from './labels';
import SmartField from './smart-field.vue';
import SourceSelect from './source-select.vue';

defineOptions({ inheritAttrs: false });
const props = defineProps<{
  graph: Graph;
  catalog: Catalog;
  nodeId: string;
  value: Values;
  sources: PickerOption[];
  disabled?: boolean;
}>();
const emit = defineEmits<{ change: [value: Values] }>();
const groups = computed(() => aggregateGroups(props.value));
const options = computed(() => props.sources.filter(source => source.key.startsWith('$nodes/')));
const bindings = computed(() =>
  groups.value.map(group => {
    const issues = candidateIssues(props.graph, props.catalog, props.nodeId, group);
    return group.sources.map((path, index) => ({
      ...bindingDisplay(props.graph, props.catalog, props.nodeId, path),
      issue: issues[index]
    }));
  })
);

function save(next: AggregateGroup[]) {
  if (!props.disabled) emit('change', { groups: next });
}
function update(i: number, changes: Partial<AggregateGroup>) {
  save(groups.value.map((group, j) => (j === i ? { ...group, ...changes } : group)));
}
function setSource(i: number, j: number, path: string | null) {
  const sources = [...groups.value[i].sources];
  if (path === null) sources.splice(j, 1);
  else sources[j] = path;
  update(i, { sources });
}
function move(i: number, j: number, offset: number) {
  const sources = [...groups.value[i].sources];
  const target = j + offset;
  if (target < 0 || target >= sources.length) return;
  [sources[j], sources[target]] = [sources[target], sources[j]];
  update(i, { sources });
}
</script>

<template>
  <section v-for="(group, i) in groups" :key="i" :data-field-key="'group-' + i" class="aggregate-group">
    <div class="aggregate-row">
      <NInput
        :value="group.name"
        :aria-label="$t('workflow.endFieldName')"
        :placeholder="$t('workflow.endFieldName')"
        :disabled="disabled"
        @update:value="name => update(i, { name })"
      />
      <NButton
        size="small"
        quaternary
        :disabled="disabled"
        :aria-label="$t('workflow.aggregateRemoveGroup')"
        :title="$t('workflow.aggregateRemoveGroup')"
        @click="save(groups.filter((_, j) => i !== j))"
      >
        <Icon icon="mdi:delete-outline" />
      </NButton>
    </div>
    <small v-if="!validGroupName(groups, group.name)" role="alert">{{ $t('workflow.aggregateNameInvalid') }}</small>
    <div v-for="(path, j) in group.sources" :key="j" class="aggregate-row">
      <SmartField
        reference-only
        :value="''"
        :spec="{ type: 'string' }"
        :path="path"
        :binding="bindings[i][j]"
        :options="options"
        :disabled="disabled"
        @bind="p => setSource(i, j, p)"
        @convert="p => setSource(i, j, p)"
        @unbind="setSource(i, j, null)"
      />
      <NButton
        size="tiny"
        quaternary
        :disabled="disabled || j === 0"
        :aria-label="$t('workflow.aggregateUp')"
        :title="$t('workflow.aggregateUp')"
        @click="move(i, j, -1)"
      >
        <Icon icon="mdi:arrow-up" />
      </NButton>
      <NButton
        size="tiny"
        quaternary
        :disabled="disabled || j === group.sources.length - 1"
        :aria-label="$t('workflow.aggregateDown')"
        :title="$t('workflow.aggregateDown')"
        @click="move(i, j, 1)"
      >
        <Icon icon="mdi:arrow-down" />
      </NButton>
    </div>
    <SourceSelect
      v-if="group.sources.length < 8"
      :value="null"
      :options="options"
      :disabled="disabled"
      :placeholder="$t('workflow.aggregateAddSource')"
      @update:value="p => p && setSource(i, group.sources.length, p)"
    />
    <small v-if="!group.sources.length" role="alert">{{ $t('workflow.aggregateSourcesRequired') }}</small>
  </section>
  <NButton
    dashed
    size="small"
    :disabled="disabled || groups.length >= 16"
    @click="save([...groups, { name: '', sources: [] }])"
  >
    {{ $t('workflow.aggregateAddGroup') }}
  </NButton>
</template>

<style scoped>
.aggregate-group {
  display: grid;
  gap: 6px;
  margin: 8px 0 16px;
}
.aggregate-row {
  display: flex;
  align-items: center;
  gap: 4px;
}
.smart-field {
  flex: 1;
  min-width: 0;
}
</style>
