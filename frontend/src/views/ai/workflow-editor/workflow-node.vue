<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue';
import { Handle, NodeToolbar, Position } from '@xyflow/vue';
import { Icon } from '@iconify/vue';
import { nodeNameLimit } from '@/utils/workflow/graph';
import CodeTag from '@/components/common/code-tag.vue';
import { $t } from '@/locales';
import { nodeIcon } from './node-icons';
const props = defineProps<{
  kind: string;
  title: string;
  description?: string;
  debugDisabled?: boolean;
  selected: boolean;
  status?: string;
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
    @contextmenu.stop.prevent="openMenu($event, true)"
    :class="{ selected, wide, trigger: kind.startsWith('trigger.'), branch: kind === 'branch', end: kind === 'end' }"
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
        <span class="icon-chip"><Icon :icon="nodeIcon(kind)" /></span>
        <span class="node-title" :title="title" @dblclick.stop="rename">{{ title }}</span>
        <span class="status-dot" :data-status="status" aria-hidden="true" />
      </header>
    </template>
    <small v-if="description" class="description">{{ description }}</small>
    <slot name="fields" />
    <CodeTag v-if="status" code-set="workflow.run_status" :value="status" />
    <template v-if="kind === 'branch'">
      <span class="port yes">true</span>
      <Handle id="true" type="source" :position="Position.Right" :style="{ top: '32%' }" :is-connectable="editable" />
      <span class="port no">false</span>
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
  position: relative;
  min-width: 160px;
  max-width: 240px;
  padding: 12px 18px 26px;
  border-radius: 8px;
  border: 1px solid #8893a3;
  border-left: 4px solid #477cbd;
  background: var(--xy-node-background-color, var(--workflow-menu-bg));
  color: var(--xy-node-color, var(--workflow-menu-text));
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
.icon-chip {
  display: inline-flex;
  flex: none;
  border-radius: 5px;
  padding: 3px;
  background: var(--workflow-menu-hover);
}
.node-title {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.rename-input {
  width: 100%;
  color: inherit;
  background: transparent;
  border: 1px solid currentColor;
}
.status-dot {
  width: 7px;
  height: 7px;
  margin-left: auto;
  border-radius: 50%;
  background: currentColor;
  opacity: 0.35;
  flex: none;
}
.status-dot[data-status] {
  opacity: 1;
}
.status-dot[data-status='succeeded'] {
  background: #248866;
}
.status-dot[data-status='failed'] {
  background: var(--workflow-danger);
}
.status-dot[data-status='running'] {
  background: #4785cf;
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
.description {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow-wrap: anywhere;
  overflow: hidden;
  text-overflow: ellipsis;
}
.trigger {
  border-left-color: #248866;
}
.end {
  border-left-width: 1px;
  border-right: 4px solid #248866;
}
.branch {
  border-left-color: #bd791c;
  padding-right: 40px;
}
.selected {
  outline: 2px solid #4785cf;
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
