<script setup lang="ts">
import { computed } from 'vue';
import { useThemeStore } from '@/store/modules/theme';
import { THEME_PRESET_PACKS } from '@/theme/preset/packs';
import type { ThemePresetPack } from '@/theme/preset/packs';
import { SEMANTIC_COLOR_KEYS } from '@/theme/semantic';
import { $t } from '@/locales';

defineOptions({
  name: 'ThemePreset'
});

type ThemePreset = Pick<
  App.Theme.ThemeSetting,
  | 'themeScheme'
  | 'grayscale'
  | 'colourWeakness'
  | 'recommendColor'
  | 'themeColor'
  | 'themeRadius'
  | 'otherColor'
  | 'isInfoFollowPrimary'
  | 'layout'
  | 'page'
  | 'header'
  | 'tab'
  | 'fixedHeaderAndTab'
  | 'sider'
  | 'footer'
  | 'watermark'
  | 'tokens'
> & {
  name: string;
  desc: string;
  i18nkey?: string;
  version: string;
  /** Optional NaiveUI theme overrides */
  naiveui?: App.Theme.NaiveUIThemeOverride;
};

const presetModules = import.meta.glob('@/theme/preset/*.json', { eager: true, import: 'default' });

const themeStore = useThemeStore();

// Extract preset data
const presets = computed(() =>
  Object.entries(presetModules)
    .map(([path, presetData]) => {
      const fileName = path.split('/').pop()?.replace('.json', '') || '';
      return {
        id: fileName,
        ...(presetData as ThemePreset)
      };
    })
    .sort((a, b) => {
      if (a.name === 'default') return -1;
      if (b.name === 'default') return 1;
      return a.name.localeCompare(b.name);
    })
);

const getPresetName = (preset: ThemePreset): string => {
  if (!preset.i18nkey) return preset.name;
  try {
    const key = `${preset.i18nkey}.name` as App.I18n.I18nKey;
    const translated = $t(key);
    return translated !== key ? translated : preset.name;
  } catch {
    return preset.name;
  }
};

const getPresetDesc = (preset: ThemePreset): string => {
  if (!preset.i18nkey) return preset.desc;
  try {
    const key = `${preset.i18nkey}.desc` as App.I18n.I18nKey;
    const translated = $t(key);
    return translated !== key ? translated : preset.desc;
  } catch {
    return preset.desc;
  }
};

const applyPreset = (preset: ThemePreset): void => {
  themeStore.applyThemePreset(preset);
  themeStore.setNaiveThemeOverrides(preset.naiveui);

  window.$message?.success($t('theme.appearance.preset.applySuccess'));
};

const getPackText = (pack: ThemePresetPack, field: 'name' | 'desc'): string => {
  const key = `${pack.i18nkey}.${field}` as App.I18n.I18nKey;
  const translated = $t(key);
  return translated !== key ? translated : pack.name;
};

const applyPack = (pack: ThemePresetPack): void => {
  if (themeStore.applyThemePresetPack(pack.id)) {
    window.$message?.success($t('theme.appearance.preset.applySuccess'));
  } else {
    window.$message?.error($t('theme.appearance.preset.applyFailed'));
  }
};
</script>

<template>
  <NDivider>{{ $t('theme.appearance.preset.brandTitle') }}</NDivider>

  <div class="flex flex-col gap-3">
    <div
      v-for="pack in THEME_PRESET_PACKS"
      :key="pack.id"
      class="brand-pack border border-primary/10 rounded-lg border-solid bg-white/5 p-3 backdrop-blur-10 transition-all duration-300 hover:(shadow-md -translate-y-0.5)"
      :data-pack-id="pack.id"
    >
      <div class="mb-2 flex items-center justify-between">
        <h5 class="m-0 truncate text-sm text-primary font-600">{{ getPackText(pack, 'name') }}</h5>
        <NButton type="primary" size="tiny" ghost round class="ml-2 flex-shrink-0" @click="applyPack(pack)">
          {{ $t('theme.appearance.preset.apply') }}
        </NButton>
      </div>
      <p class="line-clamp-2 mb-3 text-xs text-gray-500 leading-4">{{ getPackText(pack, 'desc') }}</p>
      <div class="flex items-center gap-1">
        <div
          class="h-4 w-4 border border-white/30 rounded-full ring-1 ring-primary/50"
          :style="{ backgroundColor: pack.primary }"
          :title="`primary ${pack.primary}`"
        />
        <div
          v-for="key in SEMANTIC_COLOR_KEYS"
          :key="key"
          class="h-3 w-3 border border-white/30 rounded-full"
          :style="{ backgroundColor: pack.semantic[key] }"
          :title="`${key} ${pack.semantic[key]}`"
        />
        <SvgIcon icon="mdi:lock-outline" class="ml-1 text-icon-small opacity-60" />
      </div>
    </div>
  </div>

  <NDivider>{{ $t('theme.appearance.preset.title') }}</NDivider>

  <div class="flex flex-col gap-3">
    <div
      v-for="preset in presets"
      :key="preset.id"
      class="border border-primary/10 rounded-lg border-solid bg-white/5 p-3 backdrop-blur-10 transition-all duration-300 hover:(shadow-md -translate-y-0.5)"
    >
      <div class="mb-2 flex items-center justify-between">
        <div class="min-w-0 w-full flex flex-1 items-center justify-between gap-2">
          <h5 class="m-0 truncate text-sm text-primary font-600">
            {{ getPresetName(preset) }}
          </h5>
          <NBadge :value="`v${preset.version}`" type="info" size="small" class="flex-shrink-0 opacity-80" />
        </div>
        <NButton type="primary" size="tiny" ghost round class="ml-2 flex-shrink-0" @click="applyPreset(preset)">
          {{ $t('theme.appearance.preset.apply') }}
        </NButton>
      </div>

      <p class="line-clamp-2 mb-3 text-xs text-gray-500 leading-4">{{ getPresetDesc(preset) }}</p>

      <div class="flex items-center justify-between">
        <div class="flex gap-1">
          <div
            v-for="(color, key) in { primary: preset.themeColor, ...preset.otherColor }"
            :key="key"
            class="h-3 w-3 cursor-pointer border border-white/30 rounded-full transition-transform hover:scale-110"
            :style="{ backgroundColor: color }"
            :class="{ 'ring-1 ring-primary/50': key === 'primary' }"
            :title="key"
          />
        </div>
        <div class="flex items-center gap-1">
          <div class="text-lg">
            {{ preset.themeScheme === 'dark' ? '🌙' : '☀️' }}
          </div>
          <div class="text-lg">
            {{ preset.grayscale ? '🎨' : '' }}
          </div>
        </div>
      </div>
    </div>
  </div>
</template>
