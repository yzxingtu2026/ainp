<script setup lang="ts">
import { computed, defineAsyncComponent } from 'vue';
import { useRoute } from 'vue-router';
import { useWindowSize } from '@vueuse/core';
import { AdminLayout, LAYOUT_SCROLL_EL_ID } from '@sa/materials';
import type { LayoutMode } from '@sa/materials';
import { useAppStore } from '@/store/modules/app';
import { useAiAssistantStore } from '@/store/modules/ai-assistant';
import { useThemeStore } from '@/store/modules/theme';
import GlobalHeader from '../modules/global-header/index.vue';
import GlobalSider from '../modules/global-sider/index.vue';
import GlobalTab from '../modules/global-tab/index.vue';
import GlobalContent from '../modules/global-content/index.vue';
import GlobalFooter from '../modules/global-footer/index.vue';
import ThemeDrawer from '../modules/theme-drawer/index.vue';
import GlobalAiAssistant from '../modules/global-ai-assistant/index.vue';
import { provideMixMenuContext } from '../modules/global-menu/context';

defineOptions({
  name: 'BaseLayout'
});

const appStore = useAppStore();
const themeStore = useThemeStore();
const aiAssistantStore = useAiAssistantStore();
const route = useRoute();
const { isActiveFirstLevelMenuHasChildren } = provideMixMenuContext();

const GlobalMenu = defineAsyncComponent(() => import('../modules/global-menu/index.vue'));
const immersive = computed(() => Boolean(route.meta.immersive));

const aiPanelVisible = computed(() => aiAssistantStore.visible && !appStore.isMobile && !appStore.fullContent);

const { width: viewportWidth } = useWindowSize();

const aiPanelWidth = computed(() => {
  const vw = viewportWidth.value;
  return Math.max(400, Math.min(vw * 0.36, Math.min(640, vw * 0.48)));
});

const layoutMode = computed(() => {
  const vertical: LayoutMode = 'vertical';
  const horizontal: LayoutMode = 'horizontal';
  return themeStore.layout.mode === 'vertical' ? vertical : horizontal;
});

const headerProps = computed(() => {
  const { mode } = themeStore.layout;

  const headerPropsConfig: Record<UnionKey.ThemeLayoutMode, App.Global.HeaderProps> = {
    vertical: {
      showLogo: false,
      showMenu: false,
      showMenuToggler: appStore.isMobile
    },
    'top-hybrid-header-first': {
      showLogo: true,
      showMenu: true,
      showMenuToggler: false
    }
  };

  return headerPropsConfig[mode];
});

const isTopHybridHeaderFirst = computed(() => themeStore.layout.mode === 'top-hybrid-header-first');

// 顶层标签分割侧栏固定宽度、不可折叠；无子菜单的顶级项隐藏侧栏
const siderWidth = computed(() => {
  if (isTopHybridHeaderFirst.value) {
    return isActiveFirstLevelMenuHasChildren.value ? themeStore.sider.width : 0;
  }
  return themeStore.sider.width;
});

const siderCollapsedWidth = computed(() => {
  if (isTopHybridHeaderFirst.value) {
    return siderWidth.value;
  }
  return themeStore.sider.collapsedWidth;
});
</script>

<template>
  <AdminLayout
    v-model:sider-collapse="appStore.siderCollapse"
    :mode="layoutMode"
    :scroll-el-id="LAYOUT_SCROLL_EL_ID"
    :scroll-mode="themeStore.layout.scrollMode"
    :is-mobile="appStore.isMobile"
    :full-content="appStore.fullContent"
    :fixed-top="themeStore.fixedHeaderAndTab"
    :header-height="themeStore.header.height"
    :tab-visible="themeStore.tab.visible && !immersive"
    :tab-height="themeStore.tab.height"
    :content-class="appStore.contentXScrollable ? 'overflow-x-hidden' : ''"
    :sider-visible="true"
    :sider-width="siderWidth"
    :sider-collapsed-width="siderCollapsedWidth"
    :right-panel-visible="aiPanelVisible"
    :right-panel-width="aiPanelWidth"
    :footer-visible="themeStore.footer.visible && !immersive"
    :footer-height="themeStore.footer.height"
    :fixed-footer="themeStore.footer.fixed"
    :right-footer="themeStore.footer.right"
  >
    <template #header>
      <GlobalHeader v-bind="headerProps" />
    </template>
    <template #tab>
      <GlobalTab />
    </template>
    <template #sider>
      <GlobalSider />
    </template>
    <template #rightPanel>
      <GlobalAiAssistant />
    </template>
    <GlobalMenu />
    <GlobalContent :show-padding="!immersive" />
    <ThemeDrawer />
    <template #footer>
      <GlobalFooter />
    </template>
  </AdminLayout>
</template>

<style lang="scss">
#__SCROLL_EL_ID__ {
  @include scrollbar();
}
</style>
