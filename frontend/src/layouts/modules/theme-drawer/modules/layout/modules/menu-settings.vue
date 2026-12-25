<script setup lang="ts">
import { useThemeStore } from '@/store/modules/theme';
import { $t } from '@/locales';
import SettingItem from '../../../components/setting-item.vue';

defineOptions({
  name: 'MenuSettings'
});

const themeStore = useThemeStore();
</script>

<template>
  <NDivider>{{ $t('theme.layout.submenu.title') }}</NDivider>
  <div class="flex-col-stretch gap-12px">
    <SettingItem :label="$t('theme.layout.submenu.showIcons')">
      <template #suffix>
        <IconTooltip :desc="$t('theme.layout.submenu.showIconsTip')" />
      </template>
      <NSwitch v-model:value="themeStore.submenuStyle.showIcons" />
    </SettingItem>
    <SettingItem :label="$t('theme.layout.submenu.showGroupIcons')">
      <template #suffix>
        <IconTooltip :desc="$t('theme.layout.submenu.showGroupIconsTip')" />
      </template>
      <NSwitch v-model:value="themeStore.submenuStyle.showGroupIcons" />
    </SettingItem>
    <SettingItem :label="$t('theme.layout.submenu.collapsibleGroups')">
      <template #suffix>
        <IconTooltip :desc="$t('theme.layout.submenu.collapsibleGroupsTip')" />
      </template>
      <NSwitch v-model:value="themeStore.submenuStyle.collapsibleGroups" />
    </SettingItem>
    <SettingItem :label="$t('theme.layout.submenu.twoColumn')">
      <template #suffix>
        <IconTooltip :desc="$t('theme.layout.submenu.twoColumnTip')" />
      </template>
      <NSwitch v-model:value="themeStore.submenuStyle.twoColumn" />
    </SettingItem>
  </div>
</template>

<style scoped></style>