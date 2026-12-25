<script setup lang="ts">
import { computed } from 'vue';
import { useThemeStore } from '@/store/modules/theme';
import { $t } from '@/locales';
import SettingItem from '../../../components/setting-item.vue';

defineOptions({
  name: 'SiderSettings'
});

const themeStore = useThemeStore();

const layoutMode = computed(() => themeStore.layout.mode);
const isVertical = computed(() => layoutMode.value === 'vertical');
const isTopTabSplit = computed(() => layoutMode.value === 'top-hybrid-header-first');
</script>

<template>
  <NDivider>{{ $t('theme.layout.sider.title') }}</NDivider>
  <TransitionGroup tag="div" name="setting-list" class="flex-col-stretch gap-12px">
    <SettingItem key="1" :label="$t('theme.layout.sider.width')">
      <template #suffix>
        <IconTooltip :desc="$t('theme.layout.sider.widthLockedDesc')" />
      </template>
      <div class="flex-y-center gap-8px text-12px text-gray">
        <span class="font-mono">{{ themeStore.sider.width }}px</span>
        <SvgIcon icon="mdi:lock-outline" class="text-icon-small" />
      </div>
    </SettingItem>
    <SettingItem v-if="isVertical" key="2" :label="$t('theme.layout.sider.collapsedWidth')">
      <template #suffix>
        <IconTooltip :desc="$t('theme.layout.sider.widthLockedDesc')" />
      </template>
      <div class="flex-y-center gap-8px text-12px text-gray">
        <span class="font-mono">{{ themeStore.sider.collapsedWidth }}px</span>
        <SvgIcon icon="mdi:lock-outline" class="text-icon-small" />
      </div>
    </SettingItem>
    <SettingItem v-if="isTopTabSplit" key="3" :label="$t('theme.layout.sider.autoSelectFirstMenu')">
      <template #suffix>
        <IconTooltip :desc="$t('theme.layout.sider.autoSelectFirstMenuTip')" />
      </template>
      <NSwitch v-model:value="themeStore.sider.autoSelectFirstMenu" />
    </SettingItem>
  </TransitionGroup>
</template>

<style scoped>
.setting-list-move,
.setting-list-enter-active,
.setting-list-leave-active {
  --uno: transition-all-300;
}

.setting-list-enter-from,
.setting-list-leave-to {
  --uno: opacity-0 -translate-x-30px;
}

.setting-list-leave-active {
  --uno: absolute;
}
</style>