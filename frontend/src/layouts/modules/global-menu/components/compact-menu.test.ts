import { describe, expect, it } from 'vitest';
import { mount } from '@vue/test-utils';
import { h } from 'vue';
import CompactMenu from './compact-menu.vue';

function menu(key: string, label: string, zone: UnionKey.MenuZone, children?: App.Global.Menu[]): App.Global.Menu {
  return {
    key,
    label,
    routeKey: key as App.Global.RouteKey,
    routePath: `/${key}` as App.Global.RoutePath,
    zone,
    icon: () => h('i', { class: 'menu-icon' }),
    children
  };
}

const menus: App.Global.Menu[] = [
  menu('home', '首页', 'overview'),
  menu('ai', 'AI 中心', 'platform', [menu('ai_agents', '智能体', 'platform'), menu('ai_models', '模型目录', 'platform')]),
  menu('demo', '演示', 'demo', [menu('demo_hello', 'Hello', 'demo')])
];

const globalStubs = {
  SvgIcon: { template: '<i class="svg-icon-stub" />' }
};

function mountCompact(props: Record<string, unknown> = {}) {
  return mount(CompactMenu, {
    props: { menus, selectedKey: 'ai_agents', showIcons: true, activePath: ['ai', 'ai_agents'], ...props },
    global: { stubs: globalStubs }
  });
}

describe('compact two-column menu', () => {
  it('renders group titles with leaf cells in a two-column grid and emits select', async () => {
    const wrapper = mountCompact();
    expect(wrapper.find('.compact-menu').exists()).toBe(true);
    expect(wrapper.findAll('.compact-menu__title').map(node => node.text())).toEqual(['AI 中心']);
    const cells = wrapper.findAll('.compact-menu__item');
    expect(cells.map(cell => cell.text())).toEqual(['首页', '智能体', '模型目录']);
    expect(wrapper.find('.compact-menu__item--selected').text()).toBe('智能体');

    await cells[2].trigger('click');
    expect(wrapper.emitted('select')?.[0]).toEqual(['ai_models']);
    wrapper.unmount();
  });

  it('keeps demo collapsed until its row is toggled', async () => {
    const wrapper = mountCompact();
    expect(wrapper.text()).not.toContain('Hello');
    const demoRow = wrapper.findAll('.compact-menu__row').find(row => row.text().includes('演示'))!;
    await demoRow.trigger('click');
    expect(wrapper.text()).toContain('Hello');
    await demoRow.trigger('click');
    expect(wrapper.text()).not.toContain('Hello');
    wrapper.unmount();
  });

  it('hides submenu icons when showIcons is off but keeps root icons', () => {
    const wrapper = mountCompact({ showIcons: false });
    const home = wrapper.findAll('.compact-menu__item').find(cell => cell.text() === '首页')!;
    expect(home.find('.menu-icon').exists()).toBe(true);
    const agent = wrapper.findAll('.compact-menu__item').find(cell => cell.text() === '智能体')!;
    expect(agent.find('.menu-icon').exists()).toBe(false);
    wrapper.unmount();
  });

  it('treats every root item as submenu when rootIsSubmenu is set', () => {
    const wrapper = mountCompact({ rootIsSubmenu: true, showIcons: false });
    expect(wrapper.findAll('.compact-menu__title')).toHaveLength(0);
    expect(wrapper.findAll('.menu-icon')).toHaveLength(0);
    expect(wrapper.findAll('.compact-menu__item--full')).toHaveLength(0);
    wrapper.unmount();
  });

  it('expands nested directories on the active path and bubbles their selects', async () => {
    const nested = [
      menu('ai', 'AI 中心', 'platform', [
        menu('ai_runners', '执行器', 'platform', [menu('ai_runners_detail', '执行器详情', 'platform')])
      ])
    ];
    const wrapper = mount(CompactMenu, {
      props: {
        menus: nested,
        selectedKey: 'ai_runners_detail',
        showIcons: true,
        activePath: ['ai', 'ai_runners', 'ai_runners_detail']
      },
      global: { stubs: globalStubs }
    });
    expect(wrapper.text()).toContain('执行器详情');
    const detail = wrapper.findAll('.compact-menu__item').find(cell => cell.text() === '执行器详情')!;
    await detail.trigger('click');
    expect(wrapper.emitted('select')?.[0]).toEqual(['ai_runners_detail']);
    wrapper.unmount();
  });
});
describe('compact group title icons', () => {
  it('follows the showIcons knob', () => {
    const shown = mountCompact({ showGroupIcons: true });
    expect(shown.find('.compact-menu__title .menu-icon').exists()).toBe(true);
    shown.unmount();
    const hidden = mountCompact({ showGroupIcons: false });
    expect(hidden.find('.compact-menu__title .menu-icon').exists()).toBe(false);
    hidden.unmount();
  });
});

describe('compact collapsible groups', () => {
  it('renders groups as toggleable rows expanded along the active path', async () => {
    const wrapper = mountCompact({ collapsibleGroups: true });
    expect(wrapper.findAll('.compact-menu__title')).toHaveLength(0);
    expect(wrapper.text()).toContain('智能体');
    const aiRow = wrapper.findAll('.compact-menu__row').find(row => row.text().includes('AI 中心'))!;
    await aiRow.trigger('click');
    expect(wrapper.text()).not.toContain('智能体');
    await aiRow.trigger('click');
    expect(wrapper.text()).toContain('智能体');
    wrapper.unmount();
  });
});
