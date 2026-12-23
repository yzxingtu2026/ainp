<script setup lang="ts">
import { computed, h, inject, nextTick, onBeforeUnmount, ref, render, watch, watchEffect } from 'vue';
import { Icon } from '@iconify/vue';
import { $t } from '@/locales';
import {
  barePath,
  scriptTemplateKey,
  normalizeNewlines,
  renderTemplatePreview,
  templateParts,
  templateReference,
  templateTextLength
} from '@/utils/workflow/template';
import type { TemplateSample } from '@/utils/workflow/template';
import { outputTypeIcon } from './card-fields';
import { pickerLabel, resolveTypedPath } from './labels';
import type { BindingDisplay, PickerOption } from './labels';
import SourceCascade from './source-cascade.vue';

const script = inject(scriptTemplateKey, false);
const props = withDefaults(
  defineProps<{
    value: string;
    options: PickerOption[];
    display?: (path: string) => BindingDisplay;
    disabled?: boolean;
    multiline?: boolean;
    literal?: boolean;
    expandable?: boolean;
    sample?: TemplateSample;
  }>(),
  { expandable: true }
);
const emit = defineEmits<{ change: [value: string] }>();
const editor = ref<HTMLElement>();
const text = ref(props.value);
const hint = ref(false);
const open = ref(false);
const anchor = ref<{ x: number; y: number }>();
let insertion = { start: 0, end: 0 };
const composing = ref(false);
interface HistoryEntry {
  value: string;
  start: number;
  end: number;
}
let history: HistoryEntry[] = [{ value: props.value, start: props.value.length, end: props.value.length }];
let historyIndex = 0;
let restoring = false;
watch(
  () => props.value,
  value => {
    if (value !== text.value) {
      history = [{ value, start: value.length, end: value.length }];
      historyIndex = 0;
    }
    text.value = value;
    hint.value = false;
  }
);

function resolveBindingDisplay(path: string): BindingDisplay {
  if (props.display) return props.display(path);
  const label = pickerLabel(props.options, path);
  return {
    path,
    label: label ?? $t('workflow.bindingPathInvalid'),
    type: 'any',
    issue: label ? undefined : 'workflow.bindingPathInvalid'
  };
}
const parts = computed(() =>
  (props.literal ? [{text:text.value,path:undefined}] : templateParts(text.value, script)).map(part => ({
    ...part,
    binding: part.path ? resolveBindingDisplay(part.path) : undefined
  }))
);
const warning = computed(() => parts.value.find(p => p.binding?.issue)?.binding?.issue);

// The browser owns editable text nodes (including IME composition). Vue owns
// only the contents of the non-editable islands. Offsets use serialized text,
// so labels, icons and translations never affect the insertion position.
const chips = new Map<Node, string>();
// Chromium drops one trailing newline from a text node as soon as the caret
// types/composes at its end. An empty non-editable anchor keeps the newline.
let multilineAnchor: HTMLElement | null = null;
function raw(node: Node): string {
  if (node === multilineAnchor) return '';
  const chip = chips.get(node);
  if (chip !== undefined) return chip;
  if (props.multiline && node instanceof HTMLElement) {
    if (node.tagName === 'BR') return '\n';
    if (node.tagName === 'DIV' || node.tagName === 'P') return '\n' + Array.from(node.childNodes, raw).join('');
  }
  return node.textContent ?? '';
}
function read() {
  return Array.from(editor.value!.childNodes, raw).join('');
}
function offset(node: Node, position: number) {
  const root = editor.value!;
  let count = 0;
  for (const [index, child] of Array.from(root.childNodes).entries()) {
    if (node === root && index === position) break;
    if (child === node && child.nodeType === Node.TEXT_NODE) return count + position;
    count += raw(child).length;
    if (child.contains(node)) break;
  }
  return count;
}
function selection() {
  const current = window.getSelection();
  const range = current?.rangeCount ? current.getRangeAt(0) : null;
  if (!range || !editor.value?.contains(range.commonAncestorContainer)) {
    return { start: text.value.length, end: text.value.length };
  }
  return {
    start: offset(range.startContainer, range.startOffset),
    end: offset(range.endContainer, range.endOffset)
  };
}
function place(start: number, end = start) {
  const root = editor.value!;
  const range = document.createRange();
  range.selectNodeContents(root);
  range.collapse(false);
  let count = 0;
  let started = false;
  for (const child of Array.from(root.childNodes)) {
    const size = raw(child).length;
    if (!started && start <= count + size) {
      if (child.nodeType === Node.TEXT_NODE) range.setStart(child, start - count);
      else if (start === count) range.setStartBefore(child);
      else range.setStartAfter(child);
      started = true;
    }
    if (started && end <= count + size) {
      if (child.nodeType === Node.TEXT_NODE) range.setEnd(child, end - count);
      else if (end === count) range.setEndBefore(child);
      else range.setEndAfter(child);
      break;
    }
    count += size;
  }
  window.getSelection()?.removeAllRanges();
  window.getSelection()?.addRange(range);
}
function release() {
  for (const chip of chips.keys()) render(null, chip as HTMLElement);
  chips.clear();
}
onBeforeUnmount(release);
let signature = '';
watchEffect(() => {
  const root = editor.value;
  if (!root || composing.value) return;
  const bindings = parts.value.flatMap(part => (part.binding ? [part.binding] : []));
  const next = JSON.stringify(bindings);
  if (
    next === signature &&
    read() === text.value &&
    chips.size === bindings.length &&
    (!props.multiline ||
      (Array.from(root.childNodes).every(
        child => child.nodeType === Node.TEXT_NODE || chips.has(child) || child === multilineAnchor
      ) &&
        (!text.value.endsWith('\n') ||
          (multilineAnchor !== null && multilineAnchor.parentNode === root)))) &&
    Array.from(chips.keys()).every(chip => chip.parentNode === root)
  )
    return;
  signature = next;
  const caret = document.activeElement === root ? selection().start : null;
  release();
  root.replaceChildren();
  multilineAnchor = null;
  for (const { text: value, binding } of parts.value) {
    if (!binding) {
      root.append(document.createTextNode(value));
      continue;
    }
    const chip = document.createElement('span');
    chip.className = 'template-chip' + (binding.issue ? ' issue' : '');
    chip.setAttribute('contenteditable', 'false');
    chip.title = binding.issue ? $t(binding.issue) : binding.label;
    chips.set(chip, value);
    render(h('span', [h(Icon, { icon: outputTypeIcon(binding.type) }), binding.label]), chip);
    root.append(chip);
  }
  if (props.multiline && text.value.endsWith('\n')) {
    multilineAnchor = document.createElement('span');
    multilineAnchor.className = 'template-anchor';
    multilineAnchor.setAttribute('contenteditable', 'false');
    root.append(multilineAnchor);
  }
  if (caret !== null) place(caret);
});

function record(caret?: { start: number; end: number }) {
  if (!props.multiline || restoring) return;
  const position =
    caret ??
    (document.activeElement === editor.value
      ? selection()
      : { start: text.value.length, end: text.value.length });
  if (history[historyIndex]?.value === text.value) {
    history[historyIndex] = { value: text.value, ...position };
    return;
  }
  history = history.slice(0, historyIndex + 1);
  history.push({ value: text.value, ...position });
  historyIndex = history.length - 1;
}
function restore(entry: HistoryEntry) {
  restoring = true;
  commit(entry.value);
  restoring = false;
  editor.value?.focus();
  void nextTick(() => {
    if (editor.value) place(entry.start, entry.end);
  });
}
function undo() {
  if (historyIndex <= 0) return;
  historyIndex -= 1;
  restore(history[historyIndex]);
}
function redo() {
  if (historyIndex >= history.length - 1) return;
  historyIndex += 1;
  restore(history[historyIndex]);
}
function commit(value: string, shouldSettle = false, caret?: { start: number; end: number }) {
  hint.value = false;
  text.value = value;
  if (props.literal) {
    record(caret);
    emit('change', value);
    return;
  }
  if (barePath(value)) {
    if (!shouldSettle) {
      record(caret);
      return;
    }
    const path = resolveTypedPath(props.options, value);
    if (!path || resolveBindingDisplay(path).issue || /[{}]/.test(path)) {
      hint.value = true;
      record(caret);
      return;
    }
    text.value = templateReference(path);
  } else {
    text.value = templateParts(value, script)
      .map(part => {
        if (!part.path) return part.text;
        const path = resolveTypedPath(props.options, part.path);
        return path ? templateReference(path) : part.text;
      })
      .join('');
  }
  record(caret);
  const marker = script ? '${$' : '${';
  if (warning.value || parts.value.some(part => !part.binding && part.text.includes(marker))) {
    hint.value = shouldSettle || Boolean(warning.value);
    return;
  }
  emit('change', text.value);
}
function settle() {
  if (!props.disabled && !composing.value && !open.value && (text.value !== props.value || barePath(text.value))) {
    commit(text.value, true);
  }
}
function showPicker(at = false) {
  if (props.disabled) return;
  insertion = selection();
  anchor.value = undefined;
  if (at) {
    insertion.start = Math.max(0, insertion.start - 1);
    const current = window.getSelection();
    const rect = current?.rangeCount ? current.getRangeAt(0).getBoundingClientRect?.() : null;
    if (rect) anchor.value = { x: rect.left, y: rect.bottom };
  }
  open.value = true;
}
function input(event: Event) {
  if (composing.value || props.disabled) return;
  commit(read());
  if (!props.literal && (event as InputEvent).data === '@') showPicker(true);
}
function replace(start: number, end: number, value: string) {
  if (props.disabled) return;
  const position = { start: start + value.length, end: start + value.length };
  commit(text.value.slice(0, start) + value + text.value.slice(end), false, position);
  editor.value?.focus();
  void nextTick(() => {
    if (editor.value) place(position.start, position.end);
  });
}
function insert(path: string) {
  open.value = false;
  replace(insertion.start, insertion.end, templateReference(path));
}
function keydown(event: KeyboardEvent) {
  if (composing.value || event.isComposing || props.disabled) return;
  if (event.key === 'Escape') open.value = false;
  if (props.multiline && (event.ctrlKey || event.metaKey) && !event.altKey) {
    const key = event.key.toLowerCase();
    if (key === 'z') {
      event.preventDefault();
      if (event.shiftKey) redo();
      else undo();
      return;
    }
    if (key === 'y') {
      event.preventDefault();
      redo();
      return;
    }
  }
  if (event.key === 'Enter') {
    event.preventDefault();
    if (props.multiline) {
      const { start, end } = selection();
      replace(start, end, '\n');
    } else settle();
  }
  if (event.key !== 'Backspace' && event.key !== 'Delete') return;
  const { start, end } = selection();
  if (start !== end) return;
  let pos = 0;
  for (const part of parts.value) {
    const after = pos + part.text.length;
    if (part.binding && (event.key === 'Backspace' ? after : pos) === start) {
      event.preventDefault();
      replace(pos, after, '');
      return;
    }
    pos = after;
  }
}
function beforeInput(event: InputEvent) {
  if (['insertParagraph', 'insertLineBreak'].includes(event.inputType) || event.inputType.startsWith('format')) {
    event.preventDefault();
  }
}
function paste(event: ClipboardEvent) {
  const { start, end } = selection();
  const clipboard = normalizeNewlines(event.clipboardData?.getData('text/plain') ?? '');
  replace(start, end, props.multiline ? clipboard : clipboard.replace(/\n+/g, ' '));
}
const expanded = ref(false);
const expandedText = ref('');
const expandInput = ref<{ flush: () => string }>();
function openExpand() {
  settle();
  expandedText.value = text.value;
  expanded.value = true;
}
function confirmExpand() {
  const value = expandInput.value?.flush() ?? expandedText.value;
  expanded.value = false;
  commit(value, true);
}
const length = computed(() => templateTextLength(text.value));
const rendered = computed(() => (props.multiline ? renderTemplatePreview(text.value, props.sample) : undefined));
defineExpose({
  flush: () => {
    settle();
    return text.value;
  }
});
</script>

<template>
  <div class="template-input" :class="{ multiline }">
    <div
      ref="editor"
      class="template-editor"
      :class="{ issue: warning || hint, multiline }"
      role="textbox"
      :aria-multiline="multiline || undefined"
      :aria-label="literal ? $t('workflow.agentFixed') : $t('workflow.literalPlaceholder')"
      :data-placeholder="literal ? $t('workflow.agentFixed') : $t('workflow.literalPlaceholder')"
      :contenteditable="!disabled"
      @beforeinput="beforeInput"
      @input="input"
      @keydown="keydown"
      @paste.prevent="paste"
      @drop.prevent
      @compositionstart="composing = true"
      @compositionend="
        composing = false;
        input($event);
      "
      @focusout="settle"
    />
    <div class="smart-actions">
      <NButton
        v-if="multiline && expandable"
        class="smart-expand"
        size="small"
        quaternary
        :title="$t('workflow.expandEdit')"
        :aria-label="$t('workflow.expandEdit')"
        @mousedown.prevent
        @click="openExpand"
      >
        <Icon icon="mdi:arrow-expand" />
      </NButton>
      <NPopover
        v-if="!literal"
        :show="open"
        trigger="manual"
        placement="bottom-start"
        :x="anchor?.x"
        :y="anchor?.y"
        :width="360"
        @clickoutside="open = false"
      >
        <template #trigger>
          <NButton
            class="smart-insert"
            size="small"
            quaternary
            :disabled="disabled"
            :title="$t('workflow.insertVariable')"
            :aria-label="$t('workflow.insertVariable')"
            @mousedown.prevent
            @click="open ? (open = false) : showPicker()"
          >
            <Icon icon="mdi:variable" />
          </NButton>
        </template>
        <SourceCascade :options="options" @select="insert" @close="open = false" />
      </NPopover>
    </div>
    <small v-if="hint || warning" class="smart-hint">{{ $t(hint ? 'workflow.pathGuidance' : warning!) }}</small>
    <small v-if="multiline" class="smart-length">
      {{ $t('workflow.templateLength', { chars: length.chars, bytes: length.bytes }) }}
      <template v-if="rendered !== undefined">
        · {{ $t('workflow.templateRenderedLength', { chars: [...rendered].length }) }}
      </template>
    </small>
    <NModal
      v-if="multiline && expandable"
      v-model:show="expanded"
      preset="card"
      display-directive="if"
      :title="$t('workflow.expandEdit')"
      style="width: min(720px, 92vw)"
    >
      <TemplateInput
        ref="expandInput"
        class="template-expanded"
        :value="expandedText"
        :literal="literal"
        :options="options"
        :display="display"
        :disabled="disabled"
        :sample="sample"
        multiline
        :expandable="false"
        @change="value => (expandedText = value)"
      />
      <template #footer>
        <NSpace justify="end">
          <NButton class="expand-cancel" @click="expanded = false">{{ $t('common.cancel') }}</NButton>
          <NButton class="expand-confirm" type="primary" :disabled="disabled" @click="confirmExpand">
            {{ $t('common.confirm') }}
          </NButton>
        </NSpace>
      </template>
    </NModal>
  </div>
</template>

<style scoped>
.template-input {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  align-items: center;
  gap: 4px;
  width: 100%;
}
.template-input.multiline {
  align-items: start;
}
.smart-actions {
  display: flex;
  gap: 2px;
  align-items: center;
}
.template-editor {
  min-height: 34px;
  padding: 4px 9px;
  overflow-x: auto;
  border: 1px solid #8993a566;
  border-radius: 5px;
  outline: none;
  white-space: pre;
  line-height: 24px;
  scrollbar-width: thin;
}
.template-editor.multiline {
  min-height: 82px;
  max-height: 200px;
  overflow-y: auto;
  white-space: pre-wrap;
  overflow-wrap: break-word;
}
.template-expanded :deep(.template-editor.multiline) {
  min-height: 320px;
  max-height: 60vh;
}
.template-editor:focus {
  border-color: rgb(var(--primary-color));
}
.template-editor[contenteditable='false'] {
  opacity: 0.6;
}
.template-editor:empty::before {
  color: #8993a5;
  content: attr(data-placeholder);
  pointer-events: none;
}
.template-editor :deep(.template-chip) {
  display: inline-block;
  padding: 0 7px;
  border-radius: 12px;
  background-color: #4785cf24;
  font-size: 12px;
  user-select: all;
  vertical-align: middle;
}
.template-editor :deep(.template-chip > span) {
  display: flex;
  align-items: center;
  gap: 4px;
}
.template-editor.issue {
  border-color: #d03050;
}
.smart-hint,
.template-editor :deep(.template-chip.issue) {
  color: #d03050;
}
.template-editor :deep(.template-chip.issue) {
  background-color: #d0305024;
}
.smart-hint {
  grid-column: 1 / -1;
}
.smart-length {
  grid-column: 1 / -1;
  opacity: 0.65;
}
</style>
