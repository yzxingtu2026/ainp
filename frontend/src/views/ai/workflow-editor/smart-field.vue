<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { Icon } from '@iconify/vue';
import type { Schema } from '@/utils/workflow/graph';
import { $t } from '@/locales';
import { outputTypeIcon } from './card-fields';
import { resolveTypedPath } from './labels';
import type { BindingDisplay, PickerOption } from './labels';
import SchemaValue from './schema-value.vue';
import SourceCascade from './source-cascade.vue';

const props = defineProps<{
  spec: Schema;
  referenceOnly?: boolean;
  value: unknown;
  path?: unknown;
  binding?: BindingDisplay;
  options?: PickerOption[];
  disabled?: boolean;
}>();
const emit = defineEmits<{
  valid: [valid: boolean];
  change: [value: unknown];
  bind: [path: string];
  convert: [path: string];
  unbind: [];
}>();

const open = ref(false);
const anchor = ref<{ x: number; y: number } | null>(null);
const bound = computed(() => Boolean(props.path));
const bindable = computed(() => Boolean(props.options));
const draft = ref<string | null>(null);
const hint = ref(false);
let atEdit: { element: HTMLInputElement | HTMLTextAreaElement; index: number } | null = null;

function pathLike(value: unknown): value is string {
  if (typeof value !== 'string') return false;
  const text = value.trim();
  return (
    text === '$item' ||
    text.startsWith('$item/') ||
    text === '$index' ||
    text === '$input' ||
    text.startsWith('$input/') ||
    text.startsWith('$nodes/')
  );
}
function onChange(value: unknown) {
  if (bindable.value && !props.disabled && typeof value === 'string' && (props.referenceOnly || pathLike(value))) {
    if (draft.value !== value) hint.value = false;
    draft.value = value;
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

function caretPoint(element: HTMLInputElement | HTMLTextAreaElement) {
  const rect = element.getBoundingClientRect();
  const context = document.createElement('canvas').getContext('2d');
  if (!context || element instanceof HTMLTextAreaElement) return { x: rect.left, y: rect.bottom };
  const style = window.getComputedStyle(element);
  context.font = `${style.fontSize} ${style.fontFamily}`;
  const index = Math.max((element.selectionStart ?? element.value.length) - 1, 0);
  const width = context.measureText(element.value.slice(0, index)).width;
  return { x: rect.left + Math.min(width, rect.width), y: rect.bottom };
}
function toggle() {
  if (props.disabled) return;
  atEdit = null;
  anchor.value = null;
  open.value = !open.value;
}
function onInput(event: Event) {
  if (!bindable.value || props.disabled || bound.value) return;
  const target = event.target;
  if (!(target instanceof HTMLInputElement || target instanceof HTMLTextAreaElement)) return;
  if ((event as InputEvent).data !== '@') return;
  atEdit = { element: target, index: target.selectionStart ?? target.value.length };
  anchor.value = caretPoint(target);
  open.value = true;
}
function close() {
  open.value = false;
  atEdit = null;
}
function select(path: string) {
  open.value = false;
  draft.value = null;
  hint.value = false;
  if (atEdit) {
    const { element, index } = atEdit;
    atEdit = null;
    element.value = element.value.slice(0, index - 1) + element.value.slice(index);
    element.dispatchEvent(new Event('input', { bubbles: true }));
  }
  emit('bind', path);
}
</script>

<template>
  <div class="smart-field" @input="onInput" @keydown.esc="close" @keydown.enter="settle" @focusout="onFocusOut">
    <div v-if="bound" class="smart-bound" :class="{ issue: binding?.issue }">
      <NTooltip trigger="hover">
        <template #trigger>
          <span class="smart-chip">
            <Icon :icon="outputTypeIcon(binding?.type ?? 'any')" class="chip-type" />
            <span class="chip-text">{{ binding?.label ?? String(path) }}</span>
            <Icon v-if="binding?.issue" icon="mdi:alert-circle-outline" class="chip-warn" />
          </span>
        </template>
        {{ binding?.issue ? $t(binding.issue) : String(path) }}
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
      <SchemaValue
        :spec="spec"
        :value="draft ?? value"
        :disabled="disabled"
        :placeholder="
          referenceOnly ? $t('workflow.pickSource') : bindable ? $t('workflow.literalPlaceholder') : undefined
        "
        @valid="emit('valid', $event)"
        @change="onChange"
      />
      <small v-if="hint" class="smart-hint">{{ $t('workflow.pathGuidance') }}</small>
    </div>
    <NPopover
      v-if="bindable"
      :show="open"
      trigger="manual"
      placement="bottom-start"
      :x="anchor?.x"
      :y="anchor?.y"
      :width="360"
      @clickoutside="close"
    >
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
