<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue';
import { Handle, NodeToolbar, Position } from '@xyflow/vue';
import { Icon } from '@iconify/vue';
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
  shortcut?: string;
}
const actions = computed<NodeCommand[]>(() => [
  { key: 'inspect', run: () => emit('inspect'), label: $t('workflow.inspector'), icon: 'mdi:magnify' },
  {
    key: 'debug',
    run: () => emit('debug'),
    label: $t('workflow.nodeDebug'),
    icon: 'mdi:bug-outline',
    disabled: props.debugDisabled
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
const toolbar = computed(() => actions.value.filter(item => item.icon));
const options = computed(() =>
  actions.value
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
</script>

<template>
  <article
    class="workflow-node"
    :class="[
      { selected, wide, trigger: kind.startsWith('trigger.'), branch: kind === 'branch', end: kind === 'end' },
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
    />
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
      </header>
    </template>
    <small v-if="description" class="description">{{ description }}</small>
    <slot name="fields" />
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
      <Handle id="true" type="source" :position="Position.Right" :style="{ top: '32%' }" :is-connectable="editable" />
      <span class="port no">{{ $t('workflow.branchNoMatch') }}</span>
      <Handle id="false" type="source" :position="Position.Right" :style="{ top: '72%' }" :is-connectable="editable" />
    </template>
    <Handle
      v-else-if="kind !== 'end'"
      id="default"
      type="source"
      :position="Position.Right"
      :is-connectable="editable"
    />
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
</style>
