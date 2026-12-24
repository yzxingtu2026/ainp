<script setup lang="ts">
import { useThemeStore } from '@/store/modules/theme';
import { SEMANTIC_COLOR_KEYS } from '@/theme/semantic';
import { $t } from '@/locales';
import SettingItem from '../../../components/setting-item.vue';

defineOptions({
  name: 'ThemeColor'
});

const themeStore = useThemeStore();

function handleUpdatePrimary(color: string) {
  themeStore.updateThemeColors('primary', color);
}

const lockedSemanticKeys = SEMANTIC_COLOR_KEYS.filter(key => key !== 'info');

const swatches: string[] = [
  '#3b82f6',
  '#6366f1',
  '#8b5cf6',
  '#a855f7',
  '#0ea5e9',
  '#06b6d4',
  '#f43f5e',
  '#ef4444',
  '#ec4899',
  '#d946ef',
  '#f97316',
  '#f59e0b',
  '#eab308',
  '#84cc16',
  '#22c55e',
  '#10b981'
];
</script>

<template>
  <NDivider>{{ $t('theme.appearance.themeColor.title') }}</NDivider>
  <div class="flex-col-stretch gap-12px">
    <SettingItem key="recommend-color" :label="$t('theme.appearance.recommendColor')">
      <template #suffix>
        <IconTooltip>
          <p>
            <span class="pr-12px">{{ $t('theme.appearance.recommendColorDesc') }}</span>
            <br />
            <NButton
              text
              tag="a"
              href="https://uicolors.app/create"
              target="_blank"
              rel="noopener noreferrer"
              class="text-gray"
            >
              https://uicolors.app/create
            </NButton>
          </p>
        </IconTooltip>
      </template>
      <NSwitch v-model:value="themeStore.recommendColor" />
    </SettingItem>

    <SettingItem key="primary" :label="$t('theme.appearance.themeColor.primary')">
      <div class="w-90px">
        <NColorPicker
          :value="themeStore.themeColors.primary"
          :show-alpha="false"
          :swatches="swatches"
          @update:value="handleUpdatePrimary"
        />
      </div>
    </SettingItem>

    <SettingItem key="info" :label="$t('theme.appearance.themeColor.info')">
      <template #suffix>
        <NCheckbox v-model:checked="themeStore.isInfoFollowPrimary">
          {{ $t('theme.appearance.themeColor.followPrimary') }}
        </NCheckbox>
      </template>
      <div class="w-90px">
        <NColorPicker :value="themeStore.themeColors.info" disabled :show-alpha="false" />
      </div>
    </SettingItem>

    <SettingItem key="semantic" :label="$t('theme.appearance.themeColor.semanticTitle')">
      <template #suffix>
        <IconTooltip :desc="$t('theme.appearance.themeColor.semanticLockedDesc')" />
      </template>
      <div class="flex-y-center gap-8px text-12px text-gray">
        <SvgIcon icon="mdi:lock-outline" class="text-icon-small" />
        <span>{{ $t('theme.appearance.themeColor.semanticLocked') }}</span>
      </div>
    </SettingItem>

    <SettingItem v-for="key in lockedSemanticKeys" :key="key" :label="$t(`theme.appearance.themeColor.${key}`)">
      <div class="semantic-chip" :data-semantic-key="key">
        <span class="semantic-chip__dot" :style="{ backgroundColor: themeStore.themeColors[key] }" aria-hidden="true" />
        <span class="semantic-chip__value">{{ themeStore.themeColors[key] }}</span>
        <SvgIcon icon="mdi:lock-outline" class="semantic-chip__lock text-icon-small" />
      </div>
    </SettingItem>

    <p class="m-0 text-12px text-gray leading-5">{{ $t('theme.appearance.themeColor.semanticLockedDesc') }}</p>
  </div>
</template>

<style scoped>
.semantic-chip {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 2px 10px;
  border-radius: 9999px;
  background: rgba(var(--base-text-color, 31 31 31), 0.06);
  font-size: 12px;
}

.semantic-chip__dot {
  width: 10px;
  height: 10px;
  border-radius: 9999px;
}

.semantic-chip__value {
  font-family: monospace;
}

.semantic-chip__lock {
  opacity: 0.6;
}
</style>
