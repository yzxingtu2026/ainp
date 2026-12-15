<script setup lang="ts">
import { computed, h, nextTick, onBeforeUnmount, ref, render, watch, watchEffect } from 'vue';
import { Icon } from '@iconify/vue';
import { $t } from '@/locales';
import { barePath, templateParts, templateReference } from '@/utils/workflow/template';
import { outputTypeIcon } from './card-fields';
import { pickerLabel, resolveTypedPath } from './labels';
import type { BindingDisplay, PickerOption } from './labels';
import SourceCascade from './source-cascade.vue';

const props = defineProps<{
  value: string;
  options: PickerOption[];
  display?: (path: string) => BindingDisplay;
  disabled?: boolean;
}>();
const emit = defineEmits<{ change: [value: string] }>();
const editor = ref<HTMLElement>();
const text = ref(props.value);
const hint = ref(false);
const open = ref(false);
const anchor = ref<{ x: number; y: number }>();
let insertion = { start: 0, end: 0 };
const composing = ref(false);
watch(
  () => props.value,
  value => {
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
  templateParts(text.value).map(part => ({
    ...part,
    binding: part.path ? resolveBindingDisplay(part.path) : undefined
  }))
);
const warning = computed(() => parts.value.find(p => p.binding?.issue)?.binding?.issue);

// The browser owns editable text nodes (including IME composition). Vue owns
// only the contents of the non-editable islands. Offsets use serialized text,
// so labels, icons and translations never affect the insertion position.
const chips = new Map<Node, string>();
function raw(node: Node) {
  return chips.get(node) ?? node.textContent ?? '';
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
function place(index: number) {
  const root = editor.value!;
  const range = document.createRange();
  range.selectNodeContents(root);
  range.collapse(false);
  let remaining = index;
  for (const child of Array.from(root.childNodes)) {
    const size = raw(child).length;
    if (remaining <= size) {
      if (child.nodeType === Node.TEXT_NODE) range.setStart(child, remaining);
      else if (remaining === 0) range.setStartBefore(child);
      else range.setStartAfter(child);
      range.collapse(true);
      break;
    }
    remaining -= size;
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
    Array.from(chips.keys()).every(chip => chip.parentNode === root)
  )
    return;
  signature = next;
  const caret = document.activeElement === root ? selection().start : null;
  release();
  root.replaceChildren();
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
  if (caret !== null) place(caret);
});

function commit(value: string, shouldSettle = false) {
  hint.value = false;
  text.value = value;
  if (barePath(value)) {
    if (!shouldSettle) return;
    const path = resolveTypedPath(props.options, value);
    if (!path || resolveBindingDisplay(path).issue || /[{}]/.test(path)) {
      hint.value = true;
      return;
    }
    text.value = templateReference(path);
  } else {
    text.value = templateParts(value)
      .map(part => {
        if (!part.path) return part.text;
        const path = resolveTypedPath(props.options, part.path);
        return path ? templateReference(path) : part.text;
      })
      .join('');
  }
  if (warning.value || parts.value.some(part => !part.binding && part.text.includes('${'))) {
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
  if ((event as InputEvent).data === '@') showPicker(true);
}
function replace(start: number, end: number, value: string) {
  if (props.disabled) return;
  commit(text.value.slice(0, start) + value + text.value.slice(end));
  editor.value?.focus();
  void nextTick(() => {
    if (editor.value) place(start + value.length);
  });
}
function insert(path: string) {
  open.value = false;
  replace(insertion.start, insertion.end, templateReference(path));
}
function keydown(event: KeyboardEvent) {
  if (composing.value || event.isComposing || props.disabled) return;
  if (event.key === 'Escape') open.value = false;
  if (event.key === 'Enter') {
    event.preventDefault();
    settle();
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
  replace(start, end, (event.clipboardData?.getData('text/plain') ?? '').replace(/[\r\n]+/g, ' '));
}
</script>

<template>
  <div class="template-input">
    <div
      ref="editor"
      class="template-editor"
      :class="{ issue: warning || hint }"
      role="textbox"
      :aria-label="$t('workflow.literalPlaceholder')"
      :data-placeholder="$t('workflow.literalPlaceholder')"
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
    <NPopover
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
    <small v-if="hint || warning" class="smart-hint">{{ $t(hint ? 'workflow.pathGuidance' : warning!) }}</small>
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
</style>
