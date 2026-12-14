<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue';
import { Handle, NodeToolbar, Position } from '@xyflow/vue';
import { Icon } from '@iconify/vue';
import { bodyHeaderHeight, entryHandle, terminal } from '@/utils/workflow/iteration';
import { nodeNameLimit } from '@/utils/workflow/graph';
import { $t } from '@/locales';
import { motionDuration } from '@/utils/workflow/run-motion';
import type { NodeMotion } from '@/utils/workflow/run-motion';
import { nodeIcon } from './node-icons';
const props = defineProps<{
  kind: string;
  title: string;
  description?: string;
  debugDisabled?: boolean;
  selected: boolean;
  motion?: NodeMotion;
  duration?: number | null;
  editable: boolean;
  connecting?: boolean;
  wide?: boolean;
}>();
const emit = defineEmits<{
  inspect: [];
  debug: [];
  duplicate: [];
  remove: [];
  editDescription: [];
  copyId: [];
  select: [];
  rename: [value: string];
  quickAdd: [payload: { handle: string; type: 'source' | 'target'; x: number; y: number }];
  focusBody: [];
}>();
const statusKeys = {
  running: 'workflow.statusRunning',
  queued: 'workflow.statusQueued',
  succeeded: 'workflow.statusSucceeded',
  failed: 'workflow.statusFailed',
  skipped: 'workflow.statusSkipped',
  cancelled: 'workflow.statusCancelled'
} as const;
const badgeTitle = computed(() => {
  if (!props.motion) return '';
  const label = $t(statusKeys[props.motion]);
  const duration = motionDuration(props.duration ?? null);
  return duration ? `${label} · ${duration}` : label;
});
const editing = ref(false);
const draft = ref('');
const titleInput = ref<HTMLInputElement>();
const menu = ref<{ x: number; y: number; full: boolean }>();
interface NodeCommand {
  key: string;
  label: string;
  run: () => void;
  icon?: string;
  disabled?: boolean;
  hidden?: boolean;
  shortcut?: string;
}
const actions = computed<NodeCommand[]>(() => [
  { key: 'inspect', run: () => emit('inspect'), label: $t('workflow.inspector'), icon: 'mdi:magnify' },
  {
    key: 'focusBody',
    run: () => emit('focusBody'),
    label: $t('workflow.iterationFocus'),
    icon: 'mdi:arrow-expand-all',
    hidden: props.kind !== 'iteration'
  },
  {
    key: 'debug',
    run: () => emit('debug'),
    label: $t('workflow.nodeDebug'),
    icon: 'mdi:bug-outline',
    disabled: props.debugDisabled,
    hidden: !props.editable
  },
  {
    key: 'duplicate',
    run: () => emit('duplicate'),
    label: $t('workflow.duplicateNode'),
    icon: 'mdi:content-duplicate',
    disabled: !props.editable,
    shortcut: '⌘D / Ctrl+D'
  },
  { key: 'rename', run: rename, label: $t('workflow.renameNode'), disabled: !props.editable },
  {
    key: 'editDescription',
    run: () => emit('editDescription'),
    label: $t('workflow.editDescription'),
    disabled: !props.editable
  },
  { key: 'copyId', run: () => emit('copyId'), label: $t('workflow.copyNodeId') },
  {
    key: 'remove',
    run: () => emit('remove'),
    label: $t('workflow.deleteNode'),
    icon: 'mdi:trash-can-outline',
    disabled: !props.editable,
    shortcut: 'Delete'
  }
]);
const visibleActions = computed(() => actions.value.filter(item => !item.hidden));
const toolbar = computed(() => visibleActions.value.filter(item => item.icon));
const options = computed(() =>
  visibleActions.value
    .filter(item => menu.value?.full || !item.icon)
    .map(item => ({
      key: item.key,
      disabled: item.disabled,
      label: item.shortcut ? item.label + '　' + item.shortcut : item.label,
      props: item.key === 'remove' ? { style: { color: 'rgb(var(--error-color))' } } : undefined
    }))
);
function openMenu(event: MouseEvent, full: boolean) {
  emit('select');
  const rect = (event.currentTarget as HTMLElement).getBoundingClientRect();
  menu.value = { x: full ? event.clientX : rect.left, y: full ? event.clientY : rect.bottom, full };
}
function rename() {
  if (!props.editable) return;
  draft.value = props.title;
  editing.value = true;
  nextTick(() => {
    titleInput.value?.focus();
    titleInput.value?.select();
  });
}
function finishRename(commit: boolean) {
  if (!editing.value) return;
  editing.value = false;
  if (commit && props.editable && draft.value.trim() !== props.title) emit('rename', draft.value.trim());
}
function choose(key: string) {
  menu.value = undefined;
  const action = actions.value.find(item => item.key === key);
  if (action && !action.disabled) action.run();
}
watch(
  () => props.selected,
  selected => {
    if (!selected) menu.value = undefined;
  }
);
let handlePointer: { x: number; y: number } | undefined;
function handlePointerDown(event: PointerEvent) {
  handlePointer = { x: event.clientX, y: event.clientY };
}
function handleQuickAdd(event: MouseEvent, handle: string, type: 'source' | 'target') {
  if (!props.editable || props.connecting) return;
  const origin = handlePointer;
  handlePointer = undefined;
  if (origin && Math.hypot(event.clientX - origin.x, event.clientY - origin.y) > 4) return;
  const rect = (event.currentTarget as HTMLElement).getBoundingClientRect();
  emit('quickAdd', {
    handle,
    type,
    x: type === 'source' ? rect.right : rect.left,
    y: rect.top + rect.height / 2
  });
}
const entryTop = `${bodyHeaderHeight + 4}px`;
</script>

<template>
  <article
    class="workflow-node"
    :class="[
      {
        selected,
        iteration: kind === 'iteration',
        'loop-break': kind === 'iteration.break',
        'loop-continue': kind === 'iteration.continue',
        wide,
        trigger: kind.startsWith('trigger.'),
        branch: kind === 'branch',
        end: kind === 'end',
        connectable: editable && !connecting
      },
      motion ? `wf-${motion}` : ''
    ]"
    @contextmenu.stop.prevent="openMenu($event, true)"
  >
    <Handle
      v-if="!kind.startsWith('trigger.')"
      id="input"
      type="target"
      :position="Position.Left"
      :is-connectable="editable"
      class="wf-handle"
      :aria-label="$t('workflow.handleQuickAdd')"
      @pointerdown="handlePointerDown"
      @click.stop="handleQuickAdd($event, 'input', 'target')"
    >
      <Icon v-if="editable" icon="mdi:plus" class="handle-plus" />
    </Handle>
    <NodeToolbar v-if="selected" :is-visible="true">
      <div
        class="node-tools nodrag nopan"
        role="toolbar"
        :aria-label="$t('workflow.moreNodeActions')"
        @click.stop
        @dblclick.stop
      >
        <button
          v-for="item in toolbar"
          :key="item.key"
          type="button"
          :class="item.key"
          :disabled="item.disabled"
          :aria-label="item.label"
          :title="item.label"
          @click="choose(item.key)"
        >
          <Icon v-if="item.icon" :icon="item.icon" />
        </button>
        <button
          type="button"
          aria-haspopup="menu"
          :title="$t('workflow.moreNodeActions')"
          :aria-label="$t('workflow.moreNodeActions')"
          @click="openMenu($event, false)"
        >
          <Icon icon="mdi:dots-horizontal" />
        </button>
      </div>
    </NodeToolbar>
    <NDropdown
      v-if="menu"
      trigger="manual"
      :show="true"
      :x="menu.x"
      :y="menu.y"
      :options="options"
      @clickoutside="menu = undefined"
      @update:show="
        show => {
          if (!show) menu = undefined;
        }
      "
      @select="choose"
    />
    <input
      v-if="editing"
      ref="titleInput"
      v-model="draft"
      class="rename-input nodrag nopan nokey"
      :maxlength="nodeNameLimit"
      :aria-label="$t('workflow.renameNode')"
      @pointerdown.stop
      @click.stop
      @dblclick.stop
      @keydown.stop
      @keydown.enter.prevent="!$event.isComposing && finishRename(true)"
      @keydown.esc.prevent="finishRename(false)"
      @blur="finishRename(true)"
    />
    <div v-else-if="$slots.default" @dblclick.stop="rename"><slot /></div>
    <template v-else>
      <header>
        <span class="node-chip">
          <Icon :icon="nodeIcon(kind)" />
        </span>
        <span class="node-title" :title="title" @dblclick.stop="rename">{{ title }}</span>
        <slot name="header-extra" />
      </header>
    </template>
    <small v-if="description" class="description">{{ description }}</small>
    <slot name="fields" />
    <div
      v-if="$slots.panel"
      class="node-panel-slot nodrag nopan"
      @pointerdown.stop
      @click.stop
      @dblclick.stop
      @contextmenu.stop.prevent
    >
      <slot name="panel" />
    </div>
    <button
      v-if="motion"
      type="button"
      class="wf-badge nodrag nopan"
      :class="motion"
      :title="badgeTitle"
      :aria-label="badgeTitle"
      @pointerdown.stop
      @click.stop="emit('inspect')"
    >
      <span v-if="motion === 'running'" class="wf-spinner" />
      <span v-else-if="motion === 'queued'" class="wf-dot" />
      <Icon v-else-if="motion === 'succeeded'" icon="mdi:check" />
      <Icon v-else-if="motion === 'failed'" icon="mdi:close" />
      <Icon v-else-if="motion === 'skipped'" icon="mdi:slash-forward" />
      <Icon v-else icon="mdi:minus" />
    </button>
    <template v-if="kind === 'branch'">
      <span class="port yes">{{ $t('workflow.branchMatch') }}</span>
      <Handle
        id="true"
        type="source"
        :position="Position.Right"
        :style="{ top: '32%' }"
        :is-connectable="editable"
        class="wf-handle"
        :aria-label="$t('workflow.handleQuickAdd')"
        @pointerdown="handlePointerDown"
        @click.stop="handleQuickAdd($event, 'true', 'source')"
      >
        <Icon v-if="editable" icon="mdi:plus" class="handle-plus" />
      </Handle>
      <span class="port no">{{ $t('workflow.branchNoMatch') }}</span>
      <Handle
        id="false"
        type="source"
        :position="Position.Right"
        :style="{ top: '72%' }"
        :is-connectable="editable"
        class="wf-handle"
        :aria-label="$t('workflow.handleQuickAdd')"
        @pointerdown="handlePointerDown"
        @click.stop="handleQuickAdd($event, 'false', 'source')"
      >
        <Icon v-if="editable" icon="mdi:plus" class="handle-plus" />
      </Handle>
    </template>
    <Handle
      v-else-if="kind !== 'end' && !terminal(kind)"
      id="default"
      type="source"
      :position="Position.Right"
      :is-connectable="editable"
      class="wf-handle"
      :aria-label="$t('workflow.handleQuickAdd')"
      @pointerdown="handlePointerDown"
      @click.stop="handleQuickAdd($event, 'default', 'source')"
    >
      <Icon v-if="editable" icon="mdi:plus" class="handle-plus" />
    </Handle>
    <Handle
      v-if="kind === 'iteration'"
      :id="entryHandle"
      type="source"
      :position="Position.Right"
      class="wf-handle body-entry"
      :is-connectable="editable"
      :title="$t('workflow.iterationEntry')"
      :aria-label="$t('workflow.handleQuickAdd')"
      @pointerdown="handlePointerDown"
      @click.stop="handleQuickAdd($event, entryHandle, 'source')"
    >
      <Icon v-if="editable" icon="mdi:plus" class="handle-plus" />
    </Handle>
  </article>
</template>

<style scoped>
.workflow-node {
  --node-accent: var(--wf-cat-action, #477cbd);

  position: relative;
  min-width: 160px;
  max-width: 240px;
  padding: 12px 18px 26px;
  border-radius: var(--wf-radius, 12px);
  border: 1px solid var(--wf-border, rgba(137, 147, 165, 0.24));
  background: var(--xy-node-background-color, white);
  color: var(--xy-node-color, #253449);
  box-shadow: var(--wf-shadow, 0 4px 16px rgba(15, 23, 42, 0.08), 0 1px 4px rgba(15, 23, 42, 0.06));
  transition:
    box-shadow var(--wf-duration, 0.18s) ease,
    transform var(--wf-duration, 0.18s) ease,
    border-color var(--wf-duration, 0.18s) ease;
}
.workflow-node:hover {
  transform: translateY(-1px);
  box-shadow: var(--wf-shadow-lift, 0 8px 24px rgba(15, 23, 42, 0.14), 0 2px 6px rgba(15, 23, 42, 0.08));
}
.node-tools {
  display: flex;
  gap: 2px;
  padding: 3px;
  border: 1px solid var(--workflow-menu-border);
  border-radius: var(--wf-radius-small, 6px);
  background: var(--workflow-menu-bg);
  color: var(--workflow-menu-text);
  box-shadow: var(--wf-shadow, 0 3px 10px #0002);
}
.node-tools button {
  display: grid;
  place-items: center;
  width: 30px;
  height: 28px;
  background: transparent;
  border: 0;
  border-radius: 4px;
  color: inherit;
  cursor: pointer;
}
.node-tools button:enabled:hover {
  background: var(--workflow-menu-hover);
}
.node-tools button:disabled {
  opacity: 0.45;
  cursor: default;
}
.node-tools .remove {
  color: rgb(var(--error-color));
}
.wide {
  min-width: 220px;
  max-width: 320px;
}
.node-panel-slot {
  position: absolute;
  top: calc(100% + 8px);
  left: 0;
  z-index: 30;
  width: 100%;
  cursor: default;
}
header {
  display: flex;
  align-items: center;
  gap: 6px;
  font-weight: 600;
}
.node-chip {
  display: flex;
  flex-shrink: 0;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 22px;
  border-radius: 7px;
  background: color-mix(in srgb, var(--node-accent) 14%, transparent);
  color: var(--node-accent);
  font-size: 14px;
}
.node-title {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.description {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow-wrap: anywhere;
  overflow: hidden;
  text-overflow: ellipsis;
}
.rename-input {
  width: 100%;
  color: inherit;
  background: transparent;
  border: 1px solid currentColor;
}
.trigger {
  --node-accent: var(--wf-cat-trigger, #248866);
}
.end {
  --node-accent: var(--wf-cat-end, #248866);
}
.branch {
  --node-accent: var(--wf-cat-control, #bd791c);

  padding-right: 40px;
}
.selected {
  border-color: rgb(var(--primary-color, 64 128 255) / 65%);
  box-shadow:
    0 0 0 2px rgb(var(--primary-color, 64 128 255) / 35%),
    var(--wf-shadow, 0 4px 16px rgba(15, 23, 42, 0.08));
}
.port {
  position: absolute;
  right: 6px;
  font-size: 9px;
}
.yes {
  top: 15%;
}
.no {
  top: 55%;
}
.workflow-node :deep(.vue-flow__handle) {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 14px;
  height: 14px;
  border: 2px solid var(--wf-handle, #8993a5);
  border-radius: 50%;
  background: var(--xy-node-background-color, #fff);
  transition:
    width 0.15s ease,
    height 0.15s ease,
    border-color 0.15s ease;
}
.workflow-node.connectable :deep(.vue-flow__handle) {
  cursor: pointer;
}
.workflow-node.connectable :deep(.vue-flow__handle:hover) {
  width: 18px;
  height: 18px;
  border-color: rgb(var(--primary-color));
}
.workflow-node :deep(.handle-plus) {
  font-size: 12px;
  color: rgb(var(--primary-color));
  opacity: 0;
  transform: scale(0.5);
  transition:
    opacity 0.15s ease,
    transform 0.15s ease;
  pointer-events: none;
}
.workflow-node.connectable :deep(.vue-flow__handle:hover .handle-plus) {
  opacity: 1;
  transform: scale(1);
}
@media (prefers-reduced-motion: reduce) {
  .workflow-node :deep(.vue-flow__handle),
  .workflow-node :deep(.handle-plus) {
    transition: none;
  }
}
.workflow-node.iteration {
  max-width: none;
  background: color-mix(in srgb, var(--xy-node-background-color, white) 78%, transparent);
  border: 2px solid var(--wf-cat-control, #8866bb);
}
.body-entry {
  right: auto;
  left: 18px;
  top: v-bind(entryTop);
}
.workflow-node.loop-break {
  --node-accent: #c54552;
  border-color: var(--node-accent);
}
.workflow-node.loop-continue {
  --node-accent: #bc831c;
  border-color: var(--node-accent);
}
</style>
