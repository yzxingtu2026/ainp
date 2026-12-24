import { getDeltaE, isValidColor } from '@sa/color';
import { getContrastRatio } from '@/utils/color-contrast';
import { LOCKED_THEME_RADIUS, SEMANTIC_COLOR_KEYS, THEME_SEMANTIC_PALETTES } from '../semantic';

/** 品牌预设包：primary + 语义整套 + 可选圆角，整套应用，不开放单色散改（Issue #394） */
export interface ThemePresetPack {
  id: string;
  name: string;
  i18nkey: App.I18n.I18nKey;
  primary: string;
  semantic: App.Theme.OtherColor;
  radius?: number;
}

const DEFAULT_SEMANTIC = THEME_SEMANTIC_PALETTES[0].colors;

/** 受控预设清单：仅框架可注册；每包须通过 AA 与语义区分校验 */
export const THEME_PRESET_PACKS: readonly ThemePresetPack[] = [
  {
    id: 'default',
    name: 'Default Brand',
    i18nkey: 'theme.appearance.preset.packDefault',
    primary: '#646cff',
    semantic: { ...DEFAULT_SEMANTIC },
    radius: LOCKED_THEME_RADIUS
  },
  {
    id: 'ocean',
    name: 'Ocean Blue',
    i18nkey: 'theme.appearance.preset.packOcean',
    primary: '#1677ff',
    semantic: { ...DEFAULT_SEMANTIC },
    radius: LOCKED_THEME_RADIUS
  },
  {
    id: 'forest',
    name: 'Forest Green',
    i18nkey: 'theme.appearance.preset.packForest',
    primary: '#0e8074',
    semantic: { ...DEFAULT_SEMANTIC },
    radius: LOCKED_THEME_RADIUS
  },
  {
    id: 'magenta',
    name: 'Magenta',
    i18nkey: 'theme.appearance.preset.packMagenta',
    primary: '#c41d7f',
    semantic: { ...DEFAULT_SEMANTIC },
    radius: LOCKED_THEME_RADIUS
  }
];

export const PRESET_PACK_LIGHT_CONTAINER = '#ffffff';
export const PRESET_PACK_DARK_CONTAINER = '#1c1c1c';
export const PRESET_PACK_MIN_CONTRAST = 3;
/** colord delta 为归一化 CIEDE2000（0~1），0.25 ≈ ΔE2000 25 */
export const PRESET_PACK_MIN_SEMANTIC_DELTA_E = 0.25;

export function getThemePresetPack(id: string): ThemePresetPack | undefined {
  return THEME_PRESET_PACKS.find(pack => pack.id === id);
}

/** 校验预设包：primary 明暗容器 AA（UI 组件 ≥ 3:1）、语义整套来自受控色板、语义两两可区分、圆角受控 */
export function validateThemePresetPack(pack: ThemePresetPack): string[] {
  const issues: string[] = [];

  if (!isValidColor(pack.primary)) {
    issues.push(`pack ${pack.id}: invalid primary color "${pack.primary}"`);
  } else {
    for (const container of [PRESET_PACK_LIGHT_CONTAINER, PRESET_PACK_DARK_CONTAINER]) {
      const ratio = getContrastRatio(pack.primary, container);
      if (ratio < PRESET_PACK_MIN_CONTRAST) {
        issues.push(
          `pack ${pack.id}: primary contrast ${ratio.toFixed(2)} against ${container} < ${PRESET_PACK_MIN_CONTRAST}`
        );
      }
    }
  }

  const paletteMatched = THEME_SEMANTIC_PALETTES.some(palette =>
    SEMANTIC_COLOR_KEYS.every(key => pack.semantic[key]?.toLowerCase() === palette.colors[key].toLowerCase())
  );
  if (!paletteMatched) {
    issues.push(`pack ${pack.id}: semantic set must match a controlled palette`);
  }

  for (let i = 0; i < SEMANTIC_COLOR_KEYS.length; i += 1) {
    for (let j = i + 1; j < SEMANTIC_COLOR_KEYS.length; j += 1) {
      const first = SEMANTIC_COLOR_KEYS[i];
      const second = SEMANTIC_COLOR_KEYS[j];
      if (!isValidColor(pack.semantic[first]) || !isValidColor(pack.semantic[second])) {
        issues.push(`pack ${pack.id}: invalid semantic color for ${first}/${second}`);
        continue;
      }
      const delta = getDeltaE(pack.semantic[first], pack.semantic[second]);
      if (delta < PRESET_PACK_MIN_SEMANTIC_DELTA_E) {
        issues.push(
          `pack ${pack.id}: semantic colors ${first}/${second} not distinguishable (deltaE ${delta.toFixed(1)})`
        );
      }
    }
  }

  if (pack.radius !== undefined && pack.radius !== LOCKED_THEME_RADIUS) {
    issues.push(`pack ${pack.id}: radius ${pack.radius} is not the locked value ${LOCKED_THEME_RADIUS}`);
  }

  return issues;
}
