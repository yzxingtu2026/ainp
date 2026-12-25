<script setup lang="ts">
import { ref, watch } from 'vue';
import type { RouteKey } from '@elegant-router/types';
import { isInlineGroup } from '../modules/vertical-menu-options';

defineOptions({
  name: 'CompactMenu'
});

interface Props {
  menus: App.Global.Menu[];
  selectedKey: string;
  /** 子菜单项是否显示图标 */
  showIcons: boolean;
  /** 分组标题是否显示图标，独立于子菜单项图标 */
  showGroupIcons?: boolean;
  /** 分组是否渲染为可折叠目录而非常展开分区 */
  collapsibleGroups?: boolean;
  /** 本层菜单树根本身就是子菜单（标签分割侧栏 / 嵌套层），根级图标也受 showIcons 控制 */
  rootIsSubmenu?: boolean;
  /** 选中路径，用于初始展开与祖先高亮 */
  activePath?: string[];
  /** 嵌套 grid（分组/展开的子树），撑满父 grid 两列 */
  nested?: boolean;
}

const props = withDefaults(defineProps<Props>(), {
  rootIsSubmenu: false,
  showGroupIcons: false,
  collapsibleGroups: false,
  activePath: () => [],
  nested: false
});

const emit = defineEmits<{
  (e: 'select', key: RouteKey): void;
}>();

const expandedKeys = ref<Set<string>>(new Set());

watch(
  () => props.activePath,
  path => {
    for (const key of path) expandedKeys.value.add(key);
  },
  { immediate: true }
);

function hasChildren(menu: App.Global.Menu) {
  return Boolean(menu.children?.length);
}

function isGroup(menu: App.Global.Menu) {
  return isInlineGroup(menu, props.rootIsSubmenu, props.collapsibleGroups);
}

function keepIcon() {
  return props.rootIsSubmenu ? props.showIcons : true;
}

function toggle(key: string) {
  const next = new Set(expandedKeys.value);
  if (next.has(key)) next.delete(key);
  else next.add(key);
  expandedKeys.value = next;
}
</script>

<template>
  <div class="compact-menu" :class="{ 'compact-menu--nested': nested }">
    <template v-for="menu in menus" :key="menu.key">
      <template v-if="isGroup(menu)">
        <div class="compact-menu__title">
          <span v-if="showGroupIcons && menu.icon" class="compact-menu__title-icon"><component :is="menu.icon" /></span>
          {{ menu.label }}
        </div>
        <CompactMenu
          :menus="menu.children!"
          :selected-key="selectedKey"
          :show-icons="showIcons"
          root-is-submenu
          :active-path="activePath"
          nested
          @select="emit('select', $event)"
        />
      </template>
      <template v-else-if="hasChildren(menu)">
        <button
          type="button"
          class="compact-menu__row"
          :class="{ 'compact-menu__row--active': activePath.includes(menu.key) }"
          :aria-expanded="expandedKeys.has(menu.key)"
          @click="toggle(menu.key)"
        >
          <span v-if="keepIcon() && menu.icon" class="compact-menu__icon"><component :is="menu.icon" /></span>
          <span class="compact-menu__label">{{ menu.label }}</span>
          <SvgIcon icon="mdi:chevron-right" class="compact-menu__caret" :class="{ 'compact-menu__caret--open': expandedKeys.has(menu.key) }" />
        </button>
        <CompactMenu
          v-if="expandedKeys.has(menu.key)"
          :menus="menu.children!"
          :selected-key="selectedKey"
          :show-icons="showIcons"
          root-is-submenu
          :active-path="activePath"
          nested
          @select="emit('select', $event)"
        />
      </template>
      <button
        v-else
        type="button"
        class="compact-menu__item"
        :class="{
          'compact-menu__item--selected': menu.key === selectedKey,
          'compact-menu__item--full': !rootIsSubmenu
        }"
        :title="menu.label"
        :aria-current="menu.key === selectedKey ? 'page' : undefined"
        @click="emit('select', menu.routeKey)"
      >
        <span v-if="keepIcon() && menu.icon" class="compact-menu__icon"><component :is="menu.icon" /></span>
        <span class="compact-menu__label">{{ menu.label }}</span>
      </button>
    </template>
  </div>
</template>

<style scoped>
.compact-menu {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 4px 6px;
  padding: 4px 8px 8px;
}

.compact-menu--nested {
  grid-column: 1 / -1;
  padding: 0 0 4px;
}

.compact-menu__title {
  grid-column: 1 / -1;
  height: 28px;
  margin-top: 12px;
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  opacity: 0.65;
}

.compact-menu__title-icon {
  flex: none;
  display: flex;
  align-items: center;
  font-size: 15px;
}

.compact-menu > .compact-menu__title:first-child {
  margin-top: 4px;
}

.compact-menu__row,
.compact-menu__item {
  grid-column: 1 / -1;
  min-width: 0;
  width: 100%;
  display: flex;
  align-items: center;
  gap: 8px;
  height: 40px;
  padding: 0 10px;
  border: 0;
  border-radius: 8px;
  background: transparent;
  color: inherit;
  font-size: 14px;
  text-align: left;
  cursor: pointer;
  transition:
    background-color 160ms ease,
    color 160ms ease;
}

.compact-menu__item {
  grid-column: auto;
  height: 36px;
}

.compact-menu__item--full {
  grid-column: 1 / -1;
  height: 40px;
}

.compact-menu__row:hover,
.compact-menu__item:hover {
  background: rgba(var(--primary-color), 0.09);
}

.compact-menu__item--selected {
  background: rgba(var(--primary-color), 0.14);
  color: rgb(var(--primary-color));
  font-weight: 600;
}

.compact-menu__row--active {
  color: rgb(var(--primary-color));
}

.compact-menu__row:focus-visible,
.compact-menu__item:focus-visible {
  outline: 2px solid rgb(var(--primary-color));
  outline-offset: -2px;
}

.compact-menu__icon {
  flex: none;
  display: flex;
  align-items: center;
  font-size: 18px;
}

.compact-menu__label {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.compact-menu__caret {
  flex: none;
  margin-left: auto;
  font-size: 16px;
  opacity: 0.6;
  transition: transform 160ms ease;
}

.compact-menu__caret--open {
  transform: rotate(90deg);
}

@media (prefers-reduced-motion: reduce) {
  .compact-menu__row,
  .compact-menu__item,
  .compact-menu__caret {
    transition: none;
  }
}
</style>