<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { useRoute } from 'vue-router';
import { SimpleScrollbar } from '@sa/materials';
import type { RouteKey } from '@elegant-router/types';
import { GLOBAL_HEADER_MENU_ID, GLOBAL_SIDER_MENU_ID } from '@/constants/app';
import { useThemeStore } from '@/store/modules/theme';
import { useRouteStore } from '@/store/modules/route';
import { useRouterPush } from '@/hooks/common/router';
import CompactMenu from '../components/compact-menu.vue';
import { useMenu, useMixMenuContext } from '../context';
import { transformMenusToVerticalOptions } from './vertical-menu-options';

defineOptions({
  name: 'TopHybridHeaderFirst'
});

const route = useRoute();
const themeStore = useThemeStore();
const routeStore = useRouteStore();
const { routerPushByKeyWithMetaQuery } = useRouterPush();
const {
  firstLevelMenus,
  secondLevelMenus,
  activeFirstLevelMenuKey,
  handleSelectFirstLevelMenu,
  activeDeepestLevelMenuKey
} = useMixMenuContext('TopHybridHeaderFirst');
const { selectedKey } = useMenu();

const submenuStyle = computed(() => themeStore.submenuStyle);

const siderOptions = computed(() =>
  transformMenusToVerticalOptions(secondLevelMenus.value, false, {
    showIcons: submenuStyle.value.showIcons,
    showGroupIcons: submenuStyle.value.showGroupIcons,
    collapsibleGroups: submenuStyle.value.collapsibleGroups,
    rootIsSubmenu: true
  })
);

const activePath = computed(() => routeStore.getSelectedMenuKeyPath(selectedKey.value));

const expandedKeys = ref<string[]>([]);

function handleSelectMenu(key: RouteKey) {
  handleSelectFirstLevelMenu(key);

  activeDeepestLevelMenuKey();
}

function updateExpandedKeys() {
  if (!selectedKey.value) {
    expandedKeys.value = [];
    return;
  }
  expandedKeys.value = routeStore.getSelectedMenuKeyPath(selectedKey.value);
}

watch(
  () => route.name,
  () => {
    updateExpandedKeys();
  },
  { immediate: true }
);
</script>

<template>
  <Teleport :to="`#${GLOBAL_HEADER_MENU_ID}`">
    <div class="top-tab-nav" role="tablist">
      <button
        v-for="menu in firstLevelMenus"
        :key="menu.key"
        type="button"
        role="tab"
        class="top-tab"
        :class="{ 'top-tab--active': menu.key === activeFirstLevelMenuKey }"
        :aria-selected="menu.key === activeFirstLevelMenuKey"
        :title="menu.label"
        @click="handleSelectMenu(menu.routeKey)"
      >
        <span v-if="menu.icon" class="top-tab__icon"><component :is="menu.icon" /></span>
        <span class="top-tab__label">{{ menu.label }}</span>
      </button>
    </div>
  </Teleport>
  <Teleport :to="`#${GLOBAL_SIDER_MENU_ID}`">
    <SimpleScrollbar>
      <CompactMenu
        v-if="submenuStyle.twoColumn"
        :menus="secondLevelMenus"
        :selected-key="selectedKey"
        :show-icons="submenuStyle.showIcons"
        :show-group-icons="submenuStyle.showGroupIcons"
        :collapsible-groups="submenuStyle.collapsibleGroups"
        root-is-submenu
        :active-path="activePath"
        @select="routerPushByKeyWithMetaQuery"
      />
      <NMenu
        v-else
        v-model:expanded-keys="expandedKeys"
        class="top-tab-sider-menu"
        mode="vertical"
        :value="selectedKey"
        :options="siderOptions"
        :indent="18"
        @update:value="routerPushByKeyWithMetaQuery"
      />
    </SimpleScrollbar>
  </Teleport>
</template>

<style scoped>
.top-tab-nav {
  height: 100%;
  display: flex;
  align-items: center;
  gap: 4px;
  padding: 0 8px;
  overflow-x: auto;
  overflow-y: hidden;
  scrollbar-width: thin;
  scrollbar-color: rgba(var(--primary-color), 0.35) transparent;
}

.top-tab-nav::-webkit-scrollbar {
  height: 4px;
}

.top-tab-nav::-webkit-scrollbar-track {
  background: transparent;
}

.top-tab-nav::-webkit-scrollbar-thumb {
  border-radius: 2px;
  background: rgba(var(--primary-color), 0.35);
}

.top-tab-nav::-webkit-scrollbar-thumb:hover {
  background: rgba(var(--primary-color), 0.55);
}

.top-tab {
  flex: none;
  display: flex;
  align-items: center;
  gap: 6px;
  height: 30px;
  padding: 0 12px;
  border: 0;
  border-radius: 8px;
  background: transparent;
  color: inherit;
  font-size: 14px;
  cursor: pointer;
  transition:
    background-color 160ms ease,
    color 160ms ease;
}

.top-tab:hover {
  background: rgba(var(--primary-color), 0.09);
}

.top-tab--active {
  background: rgba(var(--primary-color), 0.14);
  color: rgb(var(--primary-color));
  font-weight: 600;
}

.top-tab:focus-visible {
  outline: 2px solid rgb(var(--primary-color));
  outline-offset: -2px;
}

.top-tab__icon {
  flex: none;
  display: flex;
  align-items: center;
  font-size: 17px;
}

.top-tab__label {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

@media (prefers-reduced-motion: reduce) {
  .top-tab {
    transition: none;
  }
}
</style>