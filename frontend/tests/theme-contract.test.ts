import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createPinia, setActivePinia } from 'pinia';
import { mount } from '@vue/test-utils';
import { useThemeStore } from '@/store/modules/theme';
import { initThemeSettings } from '@/store/modules/theme/shared';
import {
  DEFAULT_SEMANTIC_PALETTE,
  LOCKED_SIDER_COLLAPSED_WIDTH,
  LOCKED_SIDER_WIDTH,
  LOCKED_THEME_RADIUS,
  SEMANTIC_COLOR_KEYS,
  isSemanticColorKey,
  matchSemanticPalette,
  normalizeThemeSettings
} from '@/theme/semantic';
import { THEME_PRESET_PACKS, getThemePresetPack, validateThemePresetPack } from '@/theme/preset/packs';
import type { ThemePresetPack } from '@/theme/preset/packs';
import { themeSettings } from '@/theme/settings';
import { blendColor, getContrastRatio } from '@/utils/color-contrast';
import { localStg } from '@/utils/storage';
import ThemeColor from '@/layouts/modules/theme-drawer/modules/appearance/modules/theme-color.vue';
import ThemeRadius from '@/layouts/modules/theme-drawer/modules/appearance/modules/theme-radius.vue';
import SiderSettings from '@/layouts/modules/theme-drawer/modules/layout/modules/sider-settings.vue';
import ThemePreset from '@/layouts/modules/theme-drawer/modules/preset/modules/theme-preset.vue';
import DarkModeContainer from '@/components/common/dark-mode-container.vue';

vi.mock('@/locales', () => ({ $t: (key: string) => key }));
vi.mock('@/store/modules/auth', () => ({ useAuthStore: () => ({ userInfo: { userName: '' } }) }));

const globalStubs = {
  NColorPicker: {
    props: ['value', 'disabled'],
    template:
      '<div class="color-picker-stub" :data-value="value" :data-disabled="disabled || disabled === \'\' ? \'1\' : \'0\'" />'
  },
  NInputNumber: {
    props: ['value'],
    template: '<div class="input-number-stub" :data-value="value" />'
  },
  NCheckbox: {
    props: ['checked'],
    template: '<label class="checkbox-stub"><slot /></label>'
  },
  NSwitch: { template: '<div class="switch-stub" />' },
  NDivider: { template: '<div class="divider-stub"><slot /></div>' },
  NButton: { template: '<button class="button-stub" @click="$emit(\'click\')"><slot /></button>' },
  NBadge: { template: '<span class="badge-stub" />' },
  IconTooltip: { template: '<span class="tooltip-stub" />' },
  SvgIcon: { props: ['icon'], template: '<i class="icon-stub" :data-icon="icon" />' }
};

function mountWithStore(component: unknown) {
  return mount(component as new () => { $props: Record<string, never> }, {
    global: { stubs: globalStubs }
  });
}

beforeEach(() => {
  setActivePinia(createPinia());
  window.localStorage.clear();
});

afterEach(() => {
  vi.unstubAllEnvs();
});

describe('theme store semantic guard', () => {
  it('rejects writes to every semantic key', () => {
    const store = useThemeStore();
    for (const key of SEMANTIC_COLOR_KEYS) {
      store.updateThemeColors(key, '#00ff00');
      expect(store.otherColor[key]).toBe(DEFAULT_SEMANTIC_PALETTE.colors[key]);
    }
  });

  it('keeps primary editable', () => {
    const store = useThemeStore();
    store.updateThemeColors('primary', '#1677ff');
    expect(store.themeColor).toBe('#1677ff');
    expect(store.themeColors.primary).toBe('#1677ff');
  });

  it('info follows primary when checked and stays locked to the token otherwise', () => {
    const store = useThemeStore();
    store.updateThemeColors('primary', '#c41d7f');
    expect(store.isInfoFollowPrimary).toBe(true);
    expect(store.themeColors.info).toBe('#c41d7f');

    store.isInfoFollowPrimary = false;
    expect(store.themeColors.info).toBe(DEFAULT_SEMANTIC_PALETTE.colors.info);

    store.updateThemeColors('info', '#123456');
    expect(store.themeColors.info).toBe(DEFAULT_SEMANTIC_PALETTE.colors.info);
  });

  it('classifies semantic keys', () => {
    for (const key of SEMANTIC_COLOR_KEYS) expect(isSemanticColorKey(key)).toBe(true);
    expect(isSemanticColorKey('primary')).toBe(false);
    expect(isSemanticColorKey('toString')).toBe(false);
  });
});

describe('persisted settings migration', () => {
  it('falls back to controlled values for drifted semantic colors, radius and sider widths', () => {
    vi.stubEnv('PROD', true);
    (globalThis as Record<string, unknown>).BUILD_TIME = 'test-build';

    localStg.set('themeSettings', {
      ...themeSettings,
      themeColor: '#0e8074',
      themeRadius: 12,
      otherColor: { info: '#89b989', success: '#99c299', warning: '#d4bb9d', error: '#c49a9a' },
      sider: { ...themeSettings.sider, width: 300, collapsedWidth: 80 }
    });

    const settings = initThemeSettings();
    expect(settings.otherColor).toEqual(DEFAULT_SEMANTIC_PALETTE.colors);
    expect(settings.themeRadius).toBe(LOCKED_THEME_RADIUS);
    expect(settings.sider.width).toBe(LOCKED_SIDER_WIDTH);
    expect(settings.sider.collapsedWidth).toBe(LOCKED_SIDER_COLLAPSED_WIDTH);
    expect(settings.themeColor).toBe('#0e8074');
  });

  it('keeps compliant persisted values and is idempotent', () => {
    vi.stubEnv('PROD', true);
    (globalThis as Record<string, unknown>).BUILD_TIME = 'test-build';

    localStg.set('themeSettings', { ...themeSettings, themeScheme: 'dark', grayscale: true });
    const settings = initThemeSettings();
    expect(settings.themeScheme).toBe('dark');
    expect(settings.grayscale).toBe(true);
    expect(normalizeThemeSettings(settings)).toEqual(settings);
  });

  it('matches only exact controlled palettes', () => {
    expect(matchSemanticPalette(DEFAULT_SEMANTIC_PALETTE.colors).id).toBe('default');
    expect(matchSemanticPalette({ ...DEFAULT_SEMANTIC_PALETTE.colors, success: '#00ff00' }).id).toBe('default');
    expect(matchSemanticPalette({ ...DEFAULT_SEMANTIC_PALETTE.colors, success: '#00ff00' }).colors.success).toBe(
      DEFAULT_SEMANTIC_PALETTE.colors.success
    );
    expect(matchSemanticPalette(null).id).toBe('default');
  });
});

describe('brand preset packs', () => {
  it('every controlled pack passes AA and semantic distinction validation', () => {
    expect(THEME_PRESET_PACKS.length).toBeGreaterThanOrEqual(2);
    for (const pack of THEME_PRESET_PACKS) {
      expect(validateThemePresetPack(pack), pack.id).toEqual([]);
    }
  });

  it('applies a pack as a whole (primary + semantic set + radius)', () => {
    const store = useThemeStore();
    store.updateThemeColors('primary', '#111111');
    const pack = getThemePresetPack('ocean')!;
    expect(store.applyThemePresetPack('ocean')).toBe(true);
    expect(store.themeColor).toBe(pack.primary);
    expect(store.otherColor).toEqual(pack.semantic);
    expect(store.themeRadius).toBe(LOCKED_THEME_RADIUS);
  });

  it('rejects unknown packs', () => {
    const store = useThemeStore();
    const before = store.themeColor;
    expect(store.applyThemePresetPack('nonexistent')).toBe(false);
    expect(store.themeColor).toBe(before);
  });

  it('validation rejects low-contrast primary, drifted semantics, free radius and indistinguishable colors', () => {
    const base = getThemePresetPack('default')!;
    expect(validateThemePresetPack({ ...base, primary: '#ffffff' }).join()).toContain('contrast');
    expect(validateThemePresetPack({ ...base, primary: 'not-a-color' }).join()).toContain('invalid primary');
    expect(validateThemePresetPack({ ...base, semantic: { ...base.semantic, success: '#00ff00' } }).join()).toContain(
      'controlled palette'
    );
    expect(validateThemePresetPack({ ...base, radius: 12 }).join()).toContain('radius');
    const indistinguishable: ThemePresetPack = {
      ...base,
      semantic: { ...base.semantic, success: base.semantic.info }
    };
    expect(validateThemePresetPack(indistinguishable).join()).toContain('not distinguishable');
  });

  it('full preset application normalizes drifted semantic colors, radius and widths', () => {
    const store = useThemeStore();
    store.applyThemePreset({
      themeScheme: 'dark',
      themeColor: '#78a878',
      themeRadius: 16,
      otherColor: { info: '#89b989', success: '#99c299', warning: '#d4bb9d', error: '#c49a9a' },
      sider: { ...themeSettings.sider, width: 180, collapsedWidth: 48 }
    });
    expect(store.themeScheme).toBe('dark');
    expect(store.themeColor).toBe('#78a878');
    expect(store.otherColor).toEqual(DEFAULT_SEMANTIC_PALETTE.colors);
    expect(store.themeRadius).toBe(LOCKED_THEME_RADIUS);
    expect(store.sider.width).toBe(LOCKED_SIDER_WIDTH);
    expect(store.sider.collapsedWidth).toBe(LOCKED_SIDER_COLLAPSED_WIDTH);
    expect((store.$state as unknown as Record<string, unknown>).name).toBeUndefined();
  });

  it('preset json files stay compliant with the controlled contract', () => {
    const presetDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../src/theme/preset');
    for (const file of ['default.json', 'dark.json', 'compact.json', 'azir.json']) {
      const preset = JSON.parse(readFileSync(path.join(presetDir, file), 'utf8'));
      if (preset.otherColor) expect(preset.otherColor, file).toEqual(DEFAULT_SEMANTIC_PALETTE.colors);
      if (preset.themeRadius !== undefined) expect(preset.themeRadius, file).toBe(LOCKED_THEME_RADIUS);
      if (preset.sider) {
        expect(preset.sider.width, file).toBe(LOCKED_SIDER_WIDTH);
        expect(preset.sider.collapsedWidth, file).toBe(LOCKED_SIDER_COLLAPSED_WIDTH);
      }
      expect(JSON.stringify(preset.naiveui ?? {}), file).not.toMatch(/borderRadius/i);
    }
  });
});

describe('appearance UI convergence', () => {
  it('renders only an editable primary picker; info picker is locked with follow checkbox', () => {
    const store = useThemeStore();
    const wrapper = mountWithStore(ThemeColor);
    const pickers = wrapper.findAll('.color-picker-stub');
    expect(pickers).toHaveLength(2);
    expect(pickers[0].attributes('data-disabled')).toBe('0');
    expect(pickers[0].attributes('data-value')).toBe(store.themeColors.primary);
    expect(pickers[1].attributes('data-disabled')).toBe('1');
    expect(wrapper.find('.checkbox-stub').exists()).toBe(true);
    wrapper.unmount();
  });

  it('renders success/warning/error as read-only locked chips', () => {
    const wrapper = mountWithStore(ThemeColor);
    const chips = wrapper.findAll('.semantic-chip');
    expect(chips.map(chip => chip.attributes('data-semantic-key'))).toEqual(['success', 'warning', 'error']);
    for (const chip of chips) {
      expect(chip.find('.semantic-chip__dot').exists()).toBe(true);
      expect(chip.find('[data-icon="mdi:lock-outline"]').exists()).toBe(true);
    }
    expect(wrapper.text()).toContain('theme.appearance.themeColor.semanticLockedDesc');
    wrapper.unmount();
  });

  it('info chip value follows the primary toggle', async () => {
    const store = useThemeStore();
    const wrapper = mountWithStore(ThemeColor);
    store.updateThemeColors('primary', '#0e8074');
    await vi.waitFor(() => {
      expect(wrapper.findAll('.color-picker-stub')[1].attributes('data-value')).toBe('#0e8074');
    });
    store.isInfoFollowPrimary = false;
    await vi.waitFor(() => {
      expect(wrapper.findAll('.color-picker-stub')[1].attributes('data-value')).toBe(
        DEFAULT_SEMANTIC_PALETTE.colors.info
      );
    });
    wrapper.unmount();
  });

  it('radius is displayed locked without a stepper', () => {
    const wrapper = mountWithStore(ThemeRadius);
    expect(wrapper.find('.input-number-stub').exists()).toBe(false);
    expect(wrapper.text()).toContain(`${LOCKED_THEME_RADIUS}px`);
    expect(wrapper.find('[data-icon="mdi:lock-outline"]').exists()).toBe(true);
    wrapper.unmount();
  });

  it('vertical sider widths are locked at 232/64 without steppers', () => {
    const wrapper = mountWithStore(SiderSettings);
    expect(wrapper.find('.input-number-stub').exists()).toBe(false);
    expect(wrapper.text()).toContain(`${LOCKED_SIDER_WIDTH}px`);
    expect(wrapper.text()).toContain(`${LOCKED_SIDER_COLLAPSED_WIDTH}px`);
    wrapper.unmount();
  });

  it('removed layout modes fall back to vertical with per-mode submenu defaults', () => {
    vi.stubEnv('PROD', true);
    (globalThis as Record<string, unknown>).BUILD_TIME = 'test-build';

    localStg.set('themeSettings', {
      ...themeSettings,
      layout: { ...themeSettings.layout, mode: 'vertical-mix' }
    } as unknown as App.Theme.ThemeSetting);

    const settings = initThemeSettings();
    expect(settings.layout.mode).toBe('vertical');
    expect(settings.layout.submenu.vertical).toEqual({ showIcons: false, showGroupIcons: true, collapsibleGroups: false, twoColumn: true });
    expect(settings.layout.submenu['top-hybrid-header-first']).toEqual({ showIcons: false, showGroupIcons: false, collapsibleGroups: false, twoColumn: false });
  });

  it('submenu knobs are stored per layout mode', () => {
    const store = useThemeStore();
    expect(store.submenuStyle.showIcons).toBe(false);
    expect(store.submenuStyle.showGroupIcons).toBe(true);
    expect(store.submenuStyle.twoColumn).toBe(true);

    store.submenuStyle.twoColumn = false;
    store.setThemeLayout('top-hybrid-header-first');
    expect(store.submenuStyle.showIcons).toBe(false);
    expect(store.submenuStyle.twoColumn).toBe(false);

    store.submenuStyle.showIcons = true;
    store.setThemeLayout('vertical');
    expect(store.submenuStyle.showIcons).toBe(false);
    expect(store.submenuStyle.twoColumn).toBe(false);
  });

  it('sider widths stay locked and only tab split exposes auto-select', async () => {
    const store = useThemeStore();
    const wrapper = mountWithStore(SiderSettings);
    expect(wrapper.findAll('.input-number-stub')).toHaveLength(0);
    expect(wrapper.findAll('.switch-stub')).toHaveLength(0);
    expect(wrapper.text()).toContain(`${LOCKED_SIDER_WIDTH}px`);
    expect(wrapper.text()).toContain(`${LOCKED_SIDER_COLLAPSED_WIDTH}px`);

    store.setThemeLayout('top-hybrid-header-first');
    await vi.waitFor(() => {
      expect(wrapper.findAll('.switch-stub')).toHaveLength(1);
    });
    expect(wrapper.findAll('.input-number-stub')).toHaveLength(0);
    expect(wrapper.text()).toContain(`${LOCKED_SIDER_WIDTH}px`);
    wrapper.unmount();
  });

  it('preset tab renders controlled brand packs and applies them as a whole', async () => {
    const store = useThemeStore();
    const wrapper = mountWithStore(ThemePreset);
    const packs = wrapper.findAll('.brand-pack');
    expect(packs.map(pack => pack.attributes('data-pack-id'))).toEqual(THEME_PRESET_PACKS.map(pack => pack.id));

    const oceanIndex = THEME_PRESET_PACKS.findIndex(pack => pack.id === 'ocean');
    await packs[oceanIndex].find('.button-stub').trigger('click');
    expect(store.themeColor).toBe(getThemePresetPack('ocean')!.primary);
    expect(store.otherColor).toEqual(DEFAULT_SEMANTIC_PALETTE.colors);
    wrapper.unmount();
  });

  it('keeps light/dark/auto, grayscale and colour weakness personalization', () => {
    const store = useThemeStore();
    store.setThemeScheme('dark');
    expect(store.darkMode).toBe(true);
    store.toggleThemeScheme();
    expect(store.themeScheme).toBe('auto');
    store.setGrayscale(true);
    store.setColourWeakness(true);
    expect(store.grayscale).toBe(true);
    expect(store.colourWeakness).toBe(true);
  });
});

describe('inverted sider contrast', () => {
  const cssPath = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../src/styles/css/status-tag.css');
  const css = readFileSync(cssPath, 'utf8');
  const invertedBackground = 'rgb(0, 20, 40)';

  function block(selector: string): string {
    const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
    const match = css.match(new RegExp(`${escaped}\\s*\\{`));
    if (!match) throw new Error(`missing rule ${selector}`);
    const open = css.indexOf('{', match.index);
    const close = css.indexOf('}', open);
    return css.slice(open + 1, close);
  }

  function triplet(source: string, name: string): string {
    const match = source.match(new RegExp(`${name}:\\s*([\\d.]+)\\s+([\\d.]+)\\s+([\\d.]+)`));
    if (!match) throw new Error(`missing token ${name}`);
    return `rgb(${match[1]}, ${match[2]}, ${match[3]})`;
  }

  it('inverted block mirrors the frozen dark palette exactly', () => {
    const dark = block('html.dark');
    const inverted = block('.dark-mode-container--inverted');
    const normalize = (source: string) =>
      source
        .split(';')
        .map(entry => entry.trim())
        .filter(Boolean)
        .sort();
    expect(normalize(inverted)).toEqual(normalize(dark));
  });

  it('every status kind meets AA over the inverted background', () => {
    const inverted = block('.dark-mode-container--inverted');
    const alphaMatch = inverted.match(/--status-tag-tint-alpha:\s*([\d.]+)/);
    const alpha = Number(alphaMatch![1]);
    for (const kind of ['success', 'warning', 'info', 'danger', 'neutral', 'processing']) {
      const base = triplet(inverted, `--status-tag-${kind}-color`);
      const text = triplet(inverted, `--status-tag-${kind}-text-color`);
      const background = blendColor(base, invertedBackground, alpha);
      const ratio = getContrastRatio(text, background);
      expect(ratio, `inverted/${kind} contrast ${ratio.toFixed(2)}`).toBeGreaterThanOrEqual(4.5);
    }
  });

  it('inverted container uses light inheritable text with AA contrast', () => {
    const wrapper = mount(DarkModeContainer, { props: { inverted: true } });
    expect(wrapper.classes()).toContain('dark-mode-container--inverted');
    expect(wrapper.classes()).toContain('text-#e0e0e0');
    expect(wrapper.classes()).not.toContain('text-base-text');
    expect(getContrastRatio('#e0e0e0', invertedBackground)).toBeGreaterThanOrEqual(4.5);
    wrapper.unmount();

    const normal = mount(DarkModeContainer, { props: { inverted: false } });
    expect(normal.classes()).toContain('text-base-text');
    expect(normal.classes()).not.toContain('text-#e0e0e0');
    normal.unmount();
  });

  it('brand primaries keep UI-component contrast on the inverted background', () => {
    for (const pack of THEME_PRESET_PACKS) {
      expect(getContrastRatio(pack.primary, invertedBackground), pack.id).toBeGreaterThanOrEqual(3);
    }
  });

  it('controlled semantic palette stays aligned with the frozen status-tag light tokens', () => {
    const light = block(':root');
    const kindToKey = { success: 'success', warning: 'warning', info: 'info', danger: 'error' } as const;
    for (const [kind, key] of Object.entries(kindToKey)) {
      const token = triplet(light, `--status-tag-${kind}-color`);
      expect(getContrastRatio(token, DEFAULT_SEMANTIC_PALETTE.colors[key])).toBeCloseTo(1, 5);
    }
  });
});
