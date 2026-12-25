import { describe, expect, it } from 'vitest';
import { mount } from '@vue/test-utils';
import { h } from 'vue';
import { NMenu } from 'naive-ui';
import { transformMenusToVerticalOptions } from './vertical-menu-options';

function menu(key: string, label: string, zone: UnionKey.MenuZone, children?: App.Global.Menu[]): App.Global.Menu {
  return {
    key,
    label,
    routeKey: key as App.Global.RouteKey,
    routePath: `/${key}` as App.Global.RoutePath,
    zone,
    children
  };
}

const menus: App.Global.Menu[] = [
  menu('home', '首页', 'overview'),
  menu('ai', 'AI 中心', 'platform', [
    menu('ai_agents', '智能体', 'platform'),
    menu('ai_models', '模型目录', 'platform')
  ]),
  menu('demo', '演示', 'demo', [menu('demo_hello', 'Hello', 'demo')])
];

describe('vertical grouped menu rendering', () => {
  it('renders group headers with inline children and keeps demo collapsed', () => {
    const wrapper = mount(NMenu, {
      props: { options: transformMenusToVerticalOptions(menus, false), value: 'ai_agents', expandedKeys: [] }
    });

    const groupTitles = wrapper.findAll('.n-menu-item-group-title').map(node => node.text());
    expect(groupTitles).toContain('AI 中心');
    expect(groupTitles).not.toContain('演示');
    expect(wrapper.text()).toContain('智能体');
    expect(wrapper.text()).toContain('模型目录');
    expect(wrapper.text()).not.toContain('Hello');
    expect(wrapper.find('.n-menu-item-content--selected').exists()).toBe(true);
    wrapper.unmount();
  });

  it('renders top-level parents as submenus when collapsed', () => {
    const wrapper = mount(NMenu, {
      props: {
        options: transformMenusToVerticalOptions(menus, true),
        collapsed: true,
        collapsedWidth: 64,
        value: 'home'
      }
    });
    expect(wrapper.findAll('.n-menu-item-group-title').length).toBe(0);
    expect(wrapper.findAll('.n-submenu').length).toBeGreaterThan(0);
    wrapper.unmount();
  });

  it('drops submenu icons when showIcons is off while top-level keeps its icon', () => {
    const withIcons = menus.map(item => ({
      ...item,
      icon: () => h('i', { class: 'menu-icon' }),
      children: item.children?.map(child => ({ ...child, icon: () => h('i', { class: 'menu-icon' }) }))
    }));
    const wrapper = mount(NMenu, {
      props: {
        options: transformMenusToVerticalOptions(withIcons, false, { showIcons: false }),
        value: 'ai_agents',
        expandedKeys: []
      }
    });
    expect(wrapper.findAll('.menu-icon').length).toBe(2);
    wrapper.unmount();
  });

  it('renders the group title icon while showGroupIcons is on', () => {
    const withIcons = menus.map(item => ({
      ...item,
      icon: () => h('i', { class: 'menu-icon' }),
      children: item.children?.map(child => ({ ...child, icon: () => h('i', { class: 'menu-icon' }) }))
    }));
    const wrapper = mount(NMenu, {
      props: {
        options: transformMenusToVerticalOptions(withIcons, false, { showGroupIcons: true }),
        value: 'ai_agents',
        expandedKeys: []
      }
    });
    expect(wrapper.find('.n-menu-item-group-title .menu-icon').exists()).toBe(true);
    wrapper.unmount();
  });
});

describe('collapsible groups rendering', () => {
  it('renders groups as submenus without group titles when collapsibleGroups is on', () => {
    const wrapper = mount(NMenu, {
      props: {
        options: transformMenusToVerticalOptions(menus, false, { collapsibleGroups: true }),
        value: 'ai_agents',
        expandedKeys: ['ai']
      }
    });
    expect(wrapper.findAll('.n-menu-item-group-title').length).toBe(0);
    expect(wrapper.findAll('.n-submenu').length).toBeGreaterThan(0);
    expect(wrapper.text()).toContain('智能体');
    wrapper.unmount();
  });
});
