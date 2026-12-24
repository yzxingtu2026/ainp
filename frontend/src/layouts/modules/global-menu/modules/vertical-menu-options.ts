import type { MenuOption } from 'naive-ui';
import { normalizeMenuZone } from '@/utils/menu-zone';

/**
 * vertical 单列分组树的呈现映射（数据驱动，不硬编码组名/顺序）：
 * - 有子项的顶级节点 → NMenu group（分组标题 + 内联子项，常展开）；
 * - demo zone 顶级节点 → 可折叠 submenu（默认折叠，由 expandedKeys 控制）；
 * - 收起态全部转为 submenu，保证仅图标 + tooltip / 分组浮层可用。
 */
export function transformMenusToVerticalOptions(menus: App.Global.Menu[], collapsed: boolean): MenuOption[] {
  return menus.map(menu => toVerticalOption(menu, collapsed, true));
}

function toVerticalOption(menu: App.Global.Menu, collapsed: boolean, topLevel: boolean): MenuOption {
  const children = menu.children?.length
    ? menu.children.map(child => toVerticalOption(child, collapsed, false))
    : undefined;

  if (children && !collapsed && topLevel && normalizeMenuZone(menu.zone) !== 'demo') {
    return {
      type: 'group',
      key: menu.key,
      label: menu.label,
      children
    };
  }

  const option: MenuOption = {
    key: menu.key,
    label: menu.label,
    icon: menu.icon
  };
  if (children) {
    option.children = children;
  }
  return option;
}
