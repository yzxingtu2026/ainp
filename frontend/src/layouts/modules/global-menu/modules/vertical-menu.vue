<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { useRoute } from 'vue-router';
import type { GlobalThemeOverrides } from 'naive-ui';
import { SimpleScrollbar } from '@sa/materials';
import { GLOBAL_SIDER_MENU_ID } from '@/constants/app';
import { useAppStore } from '@/store/modules/app';
import { useThemeStore } from '@/store/modules/theme';
import { useRouteStore } from '@/store/modules/route';
import { useRouterPush } from '@/hooks/common/router';
import { useMenu } from '../context';
import CompactMenu from '../components/compact-menu.vue';
import { transformMenusToVerticalOptions } from './vertical-menu-options';

defineOptions({
  name: 'VerticalMenu'
});

const route = useRoute();
const appStore = useAppStore();
const themeStore = useThemeStore();
const routeStore = useRouteStore();
const { routerPushByKeyWithMetaQuery } = useRouterPush();
const { selectedKey } = useMenu();

const inverted = computed(() => !themeStore.darkMode && themeStore.sider.inverted);

const submenuStyle = computed(() => themeStore.submenuStyle);

const useCompact = computed(() => submenuStyle.value.twoColumn && !appStore.siderCollapse);

const menuOptions = computed(() =>
  transformMenusToVerticalOptions(routeStore.menus, appStore.siderCollapse, {
    showIcons: submenuStyle.value.showIcons,
    showGroupIcons: submenuStyle.value.showGroupIcons,
    collapsibleGroups: submenuStyle.value.collapsibleGroups
  })
);

const activePath = computed(() => routeStore.getSelectedMenuKeyPath(selectedKey.value));

const menuThemeOverrides = computed<GlobalThemeOverrides['Menu']>(() => ({
  itemHeight: '44px',
  borderRadius: '8px'
}));

const expandedKeys = ref<string[]>([]);

function updateExpandedKeys() {
  if (appStore.siderCollapse || !selectedKey.value) {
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
  <Teleport :to="`#${GLOBAL_SIDER_MENU_ID}`">
    <SimpleScrollbar>
      <CompactMenu
        v-if="useCompact"
        :menus="routeStore.menus"
        :selected-key="selectedKey"
        :show-icons="submenuStyle.showIcons"
        :show-group-icons="submenuStyle.showGroupIcons"
        :collapsible-groups="submenuStyle.collapsibleGroups"
        :active-path="activePath"
        @select="routerPushByKeyWithMetaQuery"
      />
      <NMenu
        v-else
        v-model:expanded-keys="expandedKeys"
        class="vertical-group-menu"
        mode="vertical"
        :value="selectedKey"
        :collapsed="appStore.siderCollapse"
        :collapsed-width="themeStore.sider.collapsedWidth"
        :collapsed-icon-size="22"
        :options="menuOptions"
        :inverted="inverted"
        :indent="18"
        :theme-overrides="menuThemeOverrides"
        @update:value="routerPushByKeyWithMetaQuery"
      />
    </SimpleScrollbar>
  </Teleport>
</template>

<style scoped>
.vertical-group-menu :deep(.n-menu-item-group-title) {
  height: 28px;
  margin-top: 16px;
  font-size: 12px;
}

.vertical-group-menu :deep(.vertical-group-title) {
  display: flex;
  align-items: center;
  gap: 6px;
}

.vertical-group-menu :deep(.vertical-group-title__icon) {
  flex: none;
  display: flex;
  align-items: center;
  font-size: 15px;
}

.vertical-group-menu :deep(.n-menu-item-group:first-child .n-menu-item-group-title) {
  margin-top: 4px;
}

.vertical-group-menu :deep(.n-menu-item-content--selected::after) {
  content: '';
  position: absolute;
  left: 8px;
  top: 25%;
  height: 50%;
  width: 3px;
  border-radius: 2px;
  background-color: var(--n-item-text-color-active);
  pointer-events: none;
}

.vertical-group-menu :deep(.n-menu-item-content:focus-visible) {
  outline: 2px solid var(--n-item-text-color-active);
  outline-offset: -2px;
  border-radius: 8px;
}
</style>
