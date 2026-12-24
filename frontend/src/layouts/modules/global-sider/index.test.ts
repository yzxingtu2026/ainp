import { describe, expect, it, vi } from 'vitest';
import { mount } from '@vue/test-utils';
import { GLOBAL_SIDER_MENU_ID } from '@/constants/app';
import GlobalSider from './index.vue';

const state = vi.hoisted(() => ({
  siderCollapse: false,
  isMobile: false
}));

vi.mock('@/store/modules/app', () => ({
  useAppStore: () => ({ ...state, toggleSiderCollapse: vi.fn() })
}));

vi.mock('@/store/modules/theme', () => ({
  useThemeStore: () => ({
    layout: { mode: 'vertical' },
    header: { height: 40 },
    sider: { inverted: false },
    darkMode: false
  })
}));

vi.mock('@/store/modules/route', () => ({
  useRouteStore: () => ({
    globalAiLauncherRoute: { path: '/ai/workspace', meta: { title: '智能工作空间' } }
  })
}));

vi.mock('@/store/modules/ai-assistant', () => ({
  useAiAssistantStore: () => ({ visible: false, toggle: vi.fn() })
}));

vi.mock('@/locales', () => ({ $t: (key: string) => key }));

vi.mock(import('vue-router'), async importOriginal => {
  const actual = await importOriginal();
  return {
    ...actual,
    useRoute: () => ({ path: '/home' }) as unknown as ReturnType<typeof actual.useRoute>,
    useRouter: () => ({ push: vi.fn() }) as unknown as ReturnType<typeof actual.useRouter>
  };
});

const globalStubs = {
  DarkModeContainer: { template: '<div class="dark-mode-container"><slot /></div>' },
  GlobalLogo: { template: '<div class="global-logo" />' },
  MenuToggler: { template: '<button class="menu-toggler" />' },
  AiMascot: { template: '<span class="ai-mascot" />' },
  NTooltip: { template: '<div class="tooltip-stub"><slot name="trigger" /><slot /></div>' }
};

function mountSider() {
  return mount(GlobalSider, { global: { stubs: globalStubs } });
}

describe('global sider AI workspace slot', () => {
  it('pins the AI launcher below the scrollable menu area and above the collapse footer', () => {
    state.siderCollapse = false;
    const wrapper = mountSider();
    const container = wrapper.get('.dark-mode-container');
    const children = container.element.children;
    const menuArea = wrapper.get(`#${GLOBAL_SIDER_MENU_ID}`);
    const launcher = wrapper.get('.ai-launcher-wrap--sider');
    const footer = wrapper.get('.sider-collapse-footer');

    const order = Array.from(children);
    expect(order.indexOf(menuArea.element)).toBeLessThan(order.indexOf(launcher.element));
    expect(order.indexOf(launcher.element)).toBeLessThan(order.indexOf(footer.element));
    expect(menuArea.element.contains(launcher.element)).toBe(false);
    expect(launcher.text()).toContain('智能工作空间');
    wrapper.unmount();
  });

  it('keeps the pinned AI launcher reachable in collapsed icon-only mode', () => {
    state.siderCollapse = true;
    const wrapper = mountSider();
    const launcher = wrapper.get('.ai-launcher-wrap--sider');
    expect(launcher.find('.ai-launcher__label').exists()).toBe(false);
    expect(launcher.find('.ai-mascot').exists()).toBe(true);
    const menuArea = wrapper.get(`#${GLOBAL_SIDER_MENU_ID}`);
    expect(menuArea.element.contains(launcher.element)).toBe(false);
    state.siderCollapse = false;
    wrapper.unmount();
  });
});
