import type { MenuOption } from 'naive-ui';
import { h } from 'vue';
import { normalizeMenuZone } from '@/utils/menu-zone';

export interface VerticalMenuStyle {
  /** 子菜单项是否显示图标；顶级条目与收起态始终保留图标 */
  showIcons?: boolean;
  /** 分组标题是否显示图标，独立于子菜单项图标 */
  showGroupIcons?: boolean;
  /** 分组是否渲染为可折叠目录而非常展开分区 */
  collapsibleGroups?: boolean;
  /** 传入的菜单树根本身就是子菜单（顶层标签分割侧栏），根级图标也受 showIcons 控制 */
  rootIsSubmenu?: boolean;
}

/** 顶级非 demo 目录 → 常展开分组；单列树与两列紧凑共用同一分组语义 */
export function isInlineGroup(menu: App.Global.Menu, rootIsSubmenu: boolean, collapsibleGroups = false): boolean {
  return Boolean(menu.children?.length) && !rootIsSubmenu && !collapsibleGroups && normalizeMenuZone(menu.zone) !== 'demo';
}

/**
 * vertical 单列分组树的呈现映射（数据驱动，不硬编码组名/顺序）：
 * - 有子项的顶级节点 → NMenu group（分组标题 + 内联子项，常展开）；
 * - demo zone 顶级节点 → 可折叠 submenu（默认折叠，由 expandedKeys 控制）；
 * - 收起态全部转为 submenu，保证仅图标 + tooltip / 分组浮层可用。
 */
export function transformMenusToVerticalOptions(
  menus: App.Global.Menu[],
  collapsed: boolean,
  style: VerticalMenuStyle = {}
): MenuOption[] {
  const showIcons = style.showIcons !== false;
  const showGroupIcons = style.showGroupIcons === true;
  const collapsibleGroups = style.collapsibleGroups === true;
  const rootIsSubmenu = style.rootIsSubmenu === true;
  return menus.map(menu =>
    toVerticalOption(menu, collapsed, true, showIcons, showGroupIcons, collapsibleGroups, rootIsSubmenu)
  );
}

function toVerticalOption(
  menu: App.Global.Menu,
  collapsed: boolean,
  topLevel: boolean,
  showIcons: boolean,
  showGroupIcons: boolean,
  collapsibleGroups: boolean,
  rootIsSubmenu: boolean
): MenuOption {
  const children = menu.children?.length
    ? menu.children.map(child =>
        toVerticalOption(child, collapsed, false, showIcons, showGroupIcons, collapsibleGroups, rootIsSubmenu)
      )
    : undefined;

  if (children && !collapsed && topLevel && isInlineGroup(menu, rootIsSubmenu, collapsibleGroups)) {
    return {
      type: 'group',
      key: menu.key,
      label:
        showGroupIcons && menu.icon
          ? () =>
              h('span', { class: 'vertical-group-title' }, [
                h('span', { class: 'vertical-group-title__icon' }, menu.icon!()),
                menu.label
              ])
          : menu.label,
      children
    };
  }

  const keepIcon = collapsed || showIcons || (topLevel && !rootIsSubmenu);

  const option: MenuOption = {
    key: menu.key,
    label: menu.label,
    icon: keepIcon ? menu.icon : undefined
  };
  if (children) {
    option.children = children;
  }
  return option;
}