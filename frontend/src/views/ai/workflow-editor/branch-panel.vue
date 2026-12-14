<script setup lang="ts">
import { computed, ref } from 'vue';
import type { Graph, Values } from '@/utils/workflow/graph';
import { isObject } from '@/utils/workflow/graph';
import type { BranchRule, Operator } from '@/utils/workflow/branch';
import { editableRules, hasRight, isOperator, newRule, operatorGroups, ruleLimit } from '@/utils/workflow/branch';
import type { Catalog } from '@/service/api/workflows';
import { $t } from '@/locales';
import AppSelect from '@/components/common/app-select.vue';
import { bindingDisplay, branchSummary } from './labels';
import type { PickerOption } from './labels';
import SmartField from './smart-field.vue';

const props = defineProps<{
  graph: Graph;
  catalog: Catalog;
  nodeId: string;
  canvasId?: string;
  sources: PickerOption[];
  value: Values;
  disabled?: boolean;
  dropTarget?: { key: string; valid: boolean } | null;
}>();
const emit = defineEmits<{ change: [value: Values] }>();
const rules = computed(() => editableRules(props.value));
const match = computed(() => (props.value.match === 'any' ? 'any' : 'all'));
const groupKeys = {
  general: 'branchGeneral',
  number: 'branchNumber',
  text: 'branchString',
  boolean: 'branchBoolean'
} as const;
const groups = computed(() =>
  Object.entries(operatorGroups).map(([group, ops]) => ({
    type: 'group',
    key: group,
    label: $t(`workflow.${groupKeys[group as keyof typeof groupKeys]}`),
    children: ops.map(op => ({ value: op, label: $t(`workflow.branchOps.${op}`) }))
  }))
);
const preview = computed(() =>
  rules.value
    .map(rule => branchSummary(rule, props.graph, props.catalog))
    .join($t(match.value === 'all' ? 'workflow.branchAnd' : 'workflow.branchOr'))
);
const revision = ref(0);
function update(rows: BranchRule[], mode = match.value) {
  if (!props.disabled) emit('change', { match: mode, rules: rows });
}
function replace(index: number, rule: BranchRule) {
  update(rules.value.map((item, i) => (i === index ? rule : item)));
}
function remove(index: number) {
  revision.value++;
  update(rules.value.filter((_, i) => i !== index));
}
const literalKinds = {
  string: 'branchString',
  number: 'branchNumber',
  boolean: 'branchBoolean',
  null: 'branchNull'
} as const;
type Kind = keyof typeof literalKinds;
function kind(value: unknown): Kind {
  if (value === null) return 'null';
  if (typeof value === 'boolean') return 'boolean';
  if (typeof value === 'number' || typeof value === 'bigint') return 'number';
  return 'string';
}
function initial(type: Kind) {
  return { string: '', number: 0, boolean: false, null: null }[type];
}
function fixedKind(op: Operator) {
  if (operatorGroups.number.some(num => num === op)) return 'number';
  if (operatorGroups.text.some(text => text === op)) return 'string';
}
function changeOperator(index: number, op: unknown) {
  if (!isOperator(op)) return;
  const { left, right } = rules.value[index];
  const rule: BranchRule = { left, operator: op };
  if (hasRight(op)) {
    const type = fixedKind(op);
    rule.right =
      isObject(right) || (right !== undefined && (!type || kind(right) === type)) ? right : initial(type ?? 'string');
  }
  replace(index, rule);
}
function setRight(index: number, right: unknown) {
  replace(index, { ...rules.value[index], right });
}
function setLeft(index: number, left: string) {
  replace(index, { ...rules.value[index], left });
}
function display(path: unknown) {
  return bindingDisplay(props.graph, props.catalog, props.nodeId, path);
}
</script>

<template>
  <div class="branch-panel">
    <AppSelect
      class="match"
      :value="match"
      :disabled="disabled"
      :options="[
        { value: 'all', label: $t('workflow.branchAll') },
        { value: 'any', label: $t('workflow.branchAny') }
      ]"
      @update:value="v => update(rules, v === 'any' ? 'any' : 'all')"
    />
    <fieldset v-for="(rule, index) in rules" :key="revision + ':' + index" :disabled="disabled">
      <legend>{{ $t('workflow.branchRule', { index: index + 1 }) }}</legend>
      <div
        class="field-drop"
        :class="dropTarget?.key === 'left:' + index ? (dropTarget.valid ? 'drop-ok' : 'drop-bad') : ''"
        :data-bind-node="canvasId ?? nodeId"
        :data-bind-key="'left:' + index"
        :data-field-key="'left:' + index"
      >
        <SmartField
          reference-only
          :spec="{ type: 'string' }"
          value=""
          :options="sources"
          :binding="display(rule.left)"
          :path="rule.left"
          :disabled="disabled"
          :aria-label="$t('workflow.branchLeft')"
          @bind="p => setLeft(index, p)"
          @convert="p => setLeft(index, p)"
          @unbind="setLeft(index, '')"
        />
      </div>
      <AppSelect
        class="operator"
        :aria-label="$t('workflow.branchOperator')"
        :value="rule.operator"
        :options="groups"
        :disabled="disabled"
        @update:value="op => changeOperator(index, op)"
      />
      <div v-if="hasRight(rule.operator)" class="right" role="group" :aria-label="$t('workflow.branchRight')">
        <AppSelect
          :disabled="disabled"
          :value="isObject(rule.right) ? 'ref' : 'literal'"
          :options="[
            { value: 'literal', label: $t('workflow.branchLiteral') },
            { value: 'ref', label: $t('workflow.branchRef') }
          ]"
          @update:value="
            v => setRight(index, v === 'ref' ? { path: '' } : initial(fixedKind(rule.operator) ?? 'string'))
          "
        />
        <SmartField
          v-if="isObject(rule.right)"
          reference-only
          :spec="{ type: 'string' }"
          value=""
          :options="sources"
          :path="rule.right.path"
          :binding="display(rule.right.path)"
          :disabled="disabled"
          @bind="path => setRight(index, { path })"
          @convert="path => setRight(index, { path })"
          @unbind="setRight(index, { path: '' })"
        />
        <template v-else>
          <AppSelect
            v-if="!fixedKind(rule.operator)"
            :value="kind(rule.right)"
            :disabled="disabled"
            :options="Object.entries(literalKinds).map(([value, key]) => ({ value, label: $t(`workflow.${key}`) }))"
            @update:value="v => setRight(index, initial(v as Kind))"
          />
          <SmartField
            v-if="rule.right !== null"
            template-only
            :options="sources"
            :display="display"
            :spec="{ type: fixedKind(rule.operator) ?? kind(rule.right) }"
            :value="rule.right"
            :disabled="disabled"
            @change="v => setRight(index, v)"
          />
        </template>
      </div>
      <NButton class="remove" size="small" :disabled="disabled || rules.length <= 1" @click="remove(index)">
        {{ $t('workflow.branchRemove') }}
      </NButton>
    </fieldset>
    <NButton class="add" :disabled="disabled || rules.length >= ruleLimit" @click="update([...rules, newRule()])">
      {{ $t('workflow.branchAdd') }}
    </NButton>
    <p v-if="rules.every(r => r.left)" class="preview">{{ $t('workflow.branchPreview', { conditions: preview }) }}</p>
  </div>
</template>

<style scoped>
.branch-panel,
fieldset,
.right {
  display: grid;
  gap: 8px;
  min-width: 0;
}
fieldset {
  border: 1px solid rgba(137, 147, 165, 0.4);
  border-radius: 6px;
  padding: 10px;
}
.remove {
  justify-self: end;
}
.preview {
  overflow-wrap: anywhere;
}
</style>
