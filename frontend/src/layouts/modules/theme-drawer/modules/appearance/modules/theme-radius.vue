<script setup lang="ts">
import { useThemeStore } from '@/store/modules/theme';
import { $t } from '@/locales';
import SettingItem from '../../../components/setting-item.vue';

defineOptions({
  name: 'ThemeRadius'
});

const themeStore = useThemeStore();
</script>

<template>
  <NDivider>{{ $t('theme.appearance.themeRadius.title') }}</NDivider>
  <TransitionGroup tag="div" name="setting-list" class="flex-col-stretch gap-12px">
    <SettingItem key="1" :label="$t('theme.appearance.themeRadius.title')">
      <template #suffix>
        <IconTooltip :desc="$t('theme.appearance.themeRadius.lockedDesc')" />
      </template>
      <div class="flex-y-center gap-8px text-12px text-gray">
        <span class="font-mono">{{ themeStore.themeRadius }}px</span>
        <SvgIcon icon="mdi:lock-outline" class="text-icon-small" />
      </div>
    </SettingItem>
  </TransitionGroup>
</template>

<style scoped></style>
