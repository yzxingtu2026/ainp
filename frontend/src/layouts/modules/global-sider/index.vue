<script setup lang="ts">
import { computed } from 'vue';
import { GLOBAL_SIDER_MENU_ID } from '@/constants/app';
import { useAppStore } from '@/store/modules/app';
import { useThemeStore } from '@/store/modules/theme';
import GlobalLogo from '../global-logo/index.vue';
import AiWorkspaceLauncher from '../ai-workspace-launcher/index.vue';

defineOptions({
  name: 'GlobalSider'
});

const appStore = useAppStore();
const themeStore = useThemeStore();

const isTopHybridSidebarFirst = computed(() => themeStore.layout.mode === 'top-hybrid-sidebar-first');
const isTopHybridHeaderFirst = computed(() => themeStore.layout.mode === 'top-hybrid-header-first');
const darkMenu = computed(
  () =>
    !themeStore.darkMode && !isTopHybridSidebarFirst.value && !isTopHybridHeaderFirst.value && themeStore.sider.inverted
);
const showLogo = computed(() => themeStore.layout.mode === 'vertical');
const showSiderToggler = computed(() => showLogo.value && !appStore.isMobile);
const menuWrapperClass = computed(() => (showLogo.value ? 'flex-1-hidden' : 'min-h-0 flex-1 overflow-visible'));
</script>

<template>
  <DarkModeContainer class="size-full flex-col-stretch shadow-sider" :inverted="darkMenu">
    <div
      v-if="showLogo"
      class="flex-y-center justify-between px-8px"
      :style="{ height: themeStore.header.height + 'px' }"
    >
      <GlobalLogo :show-title="!appStore.siderCollapse" />
      <MenuToggler
        v-if="showSiderToggler && !appStore.siderCollapse"
        arrow-icon
        :collapsed="appStore.siderCollapse"
        @click="appStore.toggleSiderCollapse"
      />
    </div>
    <div :id="GLOBAL_SIDER_MENU_ID" :class="menuWrapperClass"></div>
    <AiWorkspaceLauncher location="sider" />
    <div v-if="showSiderToggler" class="sider-collapse-footer flex-center">
      <MenuToggler arrow-icon :collapsed="appStore.siderCollapse" @click="appStore.toggleSiderCollapse" />
    </div>
  </DarkModeContainer>
</template>

<style scoped>
.sider-collapse-footer {
  flex: none;
  border-top: 1px solid rgba(127, 127, 127, 0.16);
  padding: 4px 8px;
}
</style>
