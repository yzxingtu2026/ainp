/**
 * 主题面受控契约（Issue #394）：语义色 token 为框架设计系统所有，
 * 租户/下游仅可编辑 primary 或整套切换受控品牌预设包。
 * 语义基色与 #393 `status-tag.css` 明色 token 保持一致，冻结为兼容契约，变更走评审。
 */

export const SEMANTIC_COLOR_KEYS = ['info', 'success', 'warning', 'error'] as const;

export type SemanticColorKey = (typeof SEMANTIC_COLOR_KEYS)[number];

export const LOCKED_THEME_RADIUS = 6;
export const LOCKED_SIDER_WIDTH = 232;
export const LOCKED_SIDER_COLLAPSED_WIDTH = 64;

/** 布局模式收敛契约：仅保留 vertical 与顶层标签分割，旧模式持久化值回落 vertical */
export const THEME_LAYOUT_MODES: readonly UnionKey.ThemeLayoutMode[] = ['vertical', 'top-hybrid-header-first'];

export const DEFAULT_SUBMENU_STYLE: Record<UnionKey.ThemeLayoutMode, App.Theme.ThemeSubmenuStyle> = {
  vertical: { showIcons: false, showGroupIcons: true, collapsibleGroups: false, twoColumn: true },
  'top-hybrid-header-first': { showIcons: false, showGroupIcons: false, collapsibleGroups: false, twoColumn: false }
};

export interface ThemeSemanticPalette {
  id: string;
  colors: App.Theme.OtherColor;
}

export const THEME_SEMANTIC_PALETTES: readonly ThemeSemanticPalette[] = [
  {
    id: 'default',
    colors: {
      info: '#2080f0',
      success: '#52c41a',
      warning: '#faad14',
      error: '#f5222d'
    }
  }
];

export const DEFAULT_SEMANTIC_PALETTE = THEME_SEMANTIC_PALETTES[0];

export function isSemanticColorKey(key: string): key is SemanticColorKey {
  return (SEMANTIC_COLOR_KEYS as readonly string[]).includes(key);
}

export function matchSemanticPalette(colors?: Partial<App.Theme.OtherColor> | null): ThemeSemanticPalette {
  if (colors) {
    const matched = THEME_SEMANTIC_PALETTES.find(palette =>
      SEMANTIC_COLOR_KEYS.every(key => colors[key]?.toLowerCase() === palette.colors[key].toLowerCase())
    );
    if (matched) return matched;
  }
  return DEFAULT_SEMANTIC_PALETTE;
}

/** 归一化主题设置：语义散改回落受控色板，圆角/vertical 侧栏宽度回退锁定值，已删除布局模式回落 vertical（幂等，可用于持久化迁移） */
export function normalizeThemeSettings(settings: App.Theme.ThemeSetting): App.Theme.ThemeSetting {
  const palette = matchSemanticPalette(settings.otherColor);

  const mode = THEME_LAYOUT_MODES.includes(settings.layout.mode) ? settings.layout.mode : 'vertical';

  const submenu = Object.fromEntries(
    THEME_LAYOUT_MODES.map(key => {
      const persisted = settings.layout.submenu?.[key];
      const fallback = DEFAULT_SUBMENU_STYLE[key];
      return [
        key,
        {
          showIcons: typeof persisted?.showIcons === 'boolean' ? persisted.showIcons : fallback.showIcons,
          showGroupIcons:
            typeof persisted?.showGroupIcons === 'boolean' ? persisted.showGroupIcons : fallback.showGroupIcons,
          collapsibleGroups:
            typeof persisted?.collapsibleGroups === 'boolean'
              ? persisted.collapsibleGroups
              : fallback.collapsibleGroups,
          twoColumn: typeof persisted?.twoColumn === 'boolean' ? persisted.twoColumn : fallback.twoColumn
        }
      ];
    })
  ) as Record<UnionKey.ThemeLayoutMode, App.Theme.ThemeSubmenuStyle>;

  return {
    ...settings,
    themeRadius: LOCKED_THEME_RADIUS,
    otherColor: { ...palette.colors },
    layout: { ...settings.layout, mode, submenu },
    sider: {
      ...settings.sider,
      width: LOCKED_SIDER_WIDTH,
      collapsedWidth: LOCKED_SIDER_COLLAPSED_WIDTH
    }
  };
}
