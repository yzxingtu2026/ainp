<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { Icon } from '@iconify/vue';
import type { Schema } from '@/utils/workflow/graph';
import { $t } from '@/locales';
import { barePath, templateReference } from '@/utils/workflow/template';
import type { TemplateSample } from '@/utils/workflow/template';
import { outputTypeIcon } from './card-fields';
import { resolveTypedPath } from './labels';
import type { BindingDisplay, PickerOption } from './labels';
import SchemaValue from './schema-value.vue';
import SourceCascade from './source-cascade.vue';

const props = defineProps<{
  spec: Schema;
  referenceOnly?: boolean;
  templateOnly?: boolean;
  display?: (path: string) => BindingDisplay;
  value: unknown;
  path?: unknown;
  binding?: BindingDisplay;
  options?: PickerOption[];
  disabled?: boolean;
  sample?: TemplateSample;
}>();
const emit = defineEmits<{
  valid: [valid: boolean];
  change: [value: unknown];
  bind: [path: string];
  convert: [path: string];
  unbind: [];
  toTemplate: [value: string];
}>();

const open = ref(false);
const append = ref(false);
const bound = computed(() => Boolean(props.path));
const bindable = computed(() => Boolean(props.options) && !props.templateOnly);
const canAppend = computed(
  () => !props.referenceOnly && props.options?.length && props.spec.type === 'string' && !props.spec.enum
);
const draft = ref<string | null>(null);
const hint = ref(false);
function onChange(value: unknown) {
  if (bindable.value && !props.disabled && typeof value === 'string' && (props.referenceOnly || barePath(value))) {
    if (draft.value !== value) hint.value = false;
    draft.value = value;
    if (props.referenceOnly && value.endsWith('@')) open.value = true;
    return;
  }
  draft.value = null;
  hint.value = false;
  emit('change', value);
}
function settle() {
  if (draft.value === null) return;
  const path = resolveTypedPath(props.options ?? [], draft.value);
  if (!path) {
    hint.value = Boolean(draft.value);
    return;
  }
  draft.value = null;
  hint.value = false;
  emit('convert', path);
}
function onFocusOut(event: FocusEvent) {
  const root = event.currentTarget as HTMLElement | null;
  if (root && event.relatedTarget instanceof Node && root.contains(event.relatedTarget)) return;
  settle();
}
watch(bound, () => {
  draft.value = null;
  hint.value = false;
});

function toggle() {
  if (props.disabled) return;
  append.value = false;
  open.value = !open.value;
}
function insertAfterBinding() {
  if (props.disabled || !canAppend.value) return;
  append.value = true;
  open.value = true;
}
function close() {
  open.value = false;
  append.value = false;
}
function select(path: string) {
  if (props.disabled) return;
  draft.value = null;
  hint.value = false;
  if (append.value) emit('toTemplate', templateReference(String(props.path)) + templateReference(path));
  else emit('bind', path);
  close();
}
</script>

<template>
  <div class="smart-field" @keydown.esc="close" @keydown.enter="settle" @focusout="onFocusOut">
    <div v-if="bound" class="smart-bound" :class="{ issue: binding?.issue }">
      <NTooltip trigger="hover">
        <template #trigger>
          <span
            class="smart-chip"
            :class="{ appendable: canAppend && !disabled }"
            :role="canAppend ? 'button' : undefined"
            :tabindex="canAppend && !disabled ? 0 : undefined"
            :aria-label="canAppend ? $t('workflow.appendVariable') : undefined"
            @click="insertAfterBinding"
            @keydown.enter.prevent="insertAfterBinding"
            @keydown="event => event.key === '@' && insertAfterBinding()"
          >
            <Icon :icon="outputTypeIcon(binding?.type ?? 'any')" class="chip-type" />
            <span class="chip-text">{{ binding?.label ?? String(path) }}</span>
            <Icon v-if="binding?.issue" icon="mdi:alert-circle-outline" class="chip-warn" />
          </span>
        </template>
        {{ binding?.issue ? $t(binding.issue) : String(path) }}
        <div v-if="canAppend">{{ $t('workflow.appendVariable') }}</div>
      </NTooltip>
      <span class="smart-spacer" />
      <NButton v-if="binding?.issue" size="tiny" quaternary :disabled="disabled" @click="toggle">
        {{ $t('workflow.bindFix') }}
      </NButton>
      <NButton
        size="tiny"
        quaternary
        class="smart-unbind"
        :disabled="disabled"
        :title="$t('workflow.unbind')"
        @click="emit('unbind')"
      >
        <Icon icon="mdi:close" />
      </NButton>
    </div>
    <div v-else class="smart-editor">
      <small v-if="spec.generation?.bindList">{{ $t('workflow.generationReferences') }}</small>
      <SchemaValue
        v-else
        :spec="spec"
        :value="draft ?? value"
        :template-options="referenceOnly ? undefined : options"
        :display="display"
        :template-sample="sample"
        :disabled="disabled"
        :placeholder="
          referenceOnly ? $t('workflow.pickSource') : bindable ? $t('workflow.literalPlaceholder') : undefined
        "
        @valid="emit('valid', $event)"
        @change="onChange"
      />
      <small v-if="hint" class="smart-hint">{{ $t('workflow.pathGuidance') }}</small>
    </div>
    <NPopover v-if="bindable" :show="open" trigger="manual" placement="bottom-start" :width="360" @clickoutside="close">
      <template #trigger>
        <NButton
          size="small"
          quaternary
          class="smart-pick"
          :disabled="disabled"
          :title="$t('workflow.pickSource')"
          @click="toggle"
        >
          <Icon icon="mdi:link-variant" />
        </NButton>
      </template>
      <SourceCascade :options="options ?? []" @select="select" @close="close" />
    </NPopover>
  </div>
</template>

<style scoped>
.smart-field {
  display: flex;
  align-items: flex-start;
  gap: 4px;
  width: 100%;
}
.smart-editor {
  flex: 1;
  min-width: 0;
}
.smart-hint {
  display: block;
  margin-top: 2px;
  font-size: 12px;
  color: #d03050;
}
.smart-bound {
  display: flex;
  flex: 1;
  align-items: center;
  gap: 4px;
  min-width: 0;
  min-height: 34px;
  padding: 0 8px;
  border: 1px solid rgba(137, 147, 165, 0.4);
  border-radius: 6px;
}
.smart-bound.issue {
  border-color: #d03050;
  background-color: rgba(208, 48, 80, 0.08);
}
.smart-chip.appendable {
  cursor: pointer;
}
.smart-chip {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  min-width: 0;
  padding: 2px 8px;
  border-radius: 999px;
  background-color: rgba(71, 133, 207, 0.14);
  font-size: 12px;
}
.smart-bound.issue .smart-chip.appendable {
  cursor: pointer;
}
.smart-bound.issue .smart-chip {
  background-color: rgba(208, 48, 80, 0.14);
  color: #d03050;
}
.chip-type {
  flex-shrink: 0;
  font-size: 13px;
  opacity: 0.8;
}
.chip-text {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.chip-warn {
  flex-shrink: 0;
  font-size: 13px;
}
.smart-spacer {
  flex: 1;
}
.smart-pick {
  flex-shrink: 0;
  margin-top: 3px;
}
</style>
