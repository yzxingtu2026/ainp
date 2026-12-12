<script setup lang="ts">
import { Icon } from '@iconify/vue';
import { expandedGroups, toggleGroup } from './palette-state';
import type { PaletteEntry, PaletteGroup } from './palette-state';
import { nodeIcon } from './node-icons';

const props = withDefaults(
  defineProps<{
    groups: PaletteGroup[];
    needle?: string;
    draggable?: boolean;
  }>(),
  { needle: '', draggable: true }
);
const emit = defineEmits<{
  pick: [entry: PaletteEntry];
  drag: [event: DragEvent, entry: PaletteEntry];
}>();

function expanded(key: string) {
  return Boolean(props.needle.trim()) || expandedGroups.value.has(key);
}
function entryIcon(group: PaletteGroup, item: PaletteEntry) {
  return item.kind === 'action' ? group.icon : nodeIcon(item.kind);
}
function segments(title: string) {
  const needle = props.needle.trim().toLowerCase();
  if (!needle) return [{ text: title, hit: false }];
  const parts: { text: string; hit: boolean }[] = [];
  let rest = title;
  let index = rest.toLowerCase().indexOf(needle);
  while (index >= 0) {
    if (index > 0) parts.push({ text: rest.slice(0, index), hit: false });
    parts.push({ text: rest.slice(index, index + needle.length), hit: true });
    rest = rest.slice(index + needle.length);
    index = rest.toLowerCase().indexOf(needle);
  }
  if (rest) parts.push({ text: rest, hit: false });
  return parts;
}
</script>

<template>
  <section v-for="group in groups" :key="group.key" class="palette-group" :class="{ open: expanded(group.key) }">
    <button
      type="button"
      class="group-header"
      :aria-expanded="expanded(group.key)"
      @click="!needle.trim() && toggleGroup(group.key)"
    >
      <Icon :icon="group.icon" class="group-icon" />
      <span class="group-title">{{ group.title }}</span>
      <span class="group-count">{{ group.entries.length }}</span>
      <Icon icon="mdi:chevron-down" class="group-arrow" />
    </button>
    <div class="group-body">
      <div class="group-body-inner">
        <NTooltip v-for="item in group.entries" :key="item.kind + item.id" trigger="hover">
          <template #trigger>
            <NButton
              block
              quaternary
              size="small"
              :draggable="draggable"
              :disabled="item.disabled"
              class="palette-entry"
              :class="{ 'no-drag': !draggable }"
              :data-entry-id="item.id"
              @dragstart="draggable && emit('drag', $event, item)"
              @click="emit('pick', item)"
            >
              <span class="entry-label">
                <Icon :icon="entryIcon(group, item)" class="entry-icon" />
                <span class="entry-title">
                  <template v-for="(part, index) in segments(item.title)" :key="index">
                    <mark v-if="part.hit">{{ part.text }}</mark>
                    <template v-else>{{ part.text }}</template>
                  </template>
                </span>
                <Icon v-if="draggable" icon="mdi:drag-vertical" class="entry-grip" />
              </span>
            </NButton>
          </template>
          {{ item.hint ?? item.id }}
        </NTooltip>
      </div>
    </div>
  </section>
</template>

<style scoped>
.palette-group {
  margin-top: 4px;
}
.group-header {
  display: flex;
  align-items: center;
  gap: 6px;
  width: 100%;
  padding: 8px 6px;
  border: none;
  border-radius: 6px;
  background: transparent;
  font-size: 13px;
  font-weight: 600;
  color: inherit;
  text-align: left;
  cursor: pointer;
}
.group-header:hover {
  background-color: rgba(137, 147, 165, 0.14);
}
.group-icon {
  flex-shrink: 0;
  font-size: 16px;
}
.group-title {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.group-count {
  flex-shrink: 0;
  padding: 0 7px;
  border-radius: 999px;
  background-color: rgba(137, 147, 165, 0.2);
  font-size: 11px;
  font-weight: 500;
  line-height: 18px;
}
.group-arrow {
  flex-shrink: 0;
  font-size: 16px;
  transition: transform 0.25s ease;
}
.palette-group.open .group-arrow {
  transform: rotate(180deg);
}
.group-body {
  display: grid;
  grid-template-rows: 0fr;
  transition: grid-template-rows 0.25s ease;
}
.palette-group.open .group-body {
  grid-template-rows: 1fr;
}
.group-body-inner {
  min-height: 0;
  overflow: hidden;
  visibility: hidden;
  transition: visibility 0.25s;
}
.palette-group.open .group-body-inner {
  visibility: visible;
}
.palette-entry {
  cursor: grab;
}
.palette-entry.no-drag {
  cursor: pointer;
}
.entry-label {
  display: flex;
  align-items: center;
  gap: 6px;
  width: 100%;
  min-width: 0;
}
.entry-icon {
  flex-shrink: 0;
  font-size: 14px;
}
.entry-title {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  text-align: left;
}
.entry-title mark {
  padding: 0;
  border-radius: 2px;
  background-color: rgba(255, 193, 7, 0.45);
  color: inherit;
}
.entry-grip {
  flex-shrink: 0;
  opacity: 0;
  transition: opacity 0.15s;
}
.palette-entry:hover .entry-grip {
  opacity: 0.55;
}
@media (prefers-reduced-motion: reduce) {
  .group-arrow,
  .group-body,
  .group-body-inner,
  .entry-grip {
    transition: none;
  }
}
</style>
