import { mount } from '@vue/test-utils';
import { NButton, NCard, NForm, NFormItem, NSpace, NSwitch } from 'naive-ui';
import { expect, it, vi } from 'vitest';
import SettingPanel from '@/views/system/settings/setting-panel.vue';
import { executionPolicy } from './execution-policy-fixture';

vi.mock('@/store/modules/auth', () => ({ useAuthStore: () => ({ userInfo: { buttons: ['*'] } }) }));
vi.mock('@/store/modules/brand', () => ({ useBrandStore: () => ({}), BRAND_SETTING_KEY: 'general.brand' }));
vi.mock('@/locales', () => ({ $t: (key: string) => key }));
vi.mock('@admin-application', () => ({ adminApplication: {} }));
vi.mock('@/service/api', () => ({}));
vi.mock('@/components/common/remote-select.vue', () => ({ default: {} }));
vi.mock('@/components/common/markdown-editor.vue', () => ({ default: {} }));

it('renders the policy switches, hides deletion when writes are disabled and restores its value', async () => {
  const panel = mount(SettingPanel, {
    props: { definition: executionPolicy },
    global: {
      components: { NButton, NCard, NForm, NFormItem, NSpace, NSwitch },
      stubs: {
        NPopconfirm: true, NAlert: true, NTag: true, NInput: true, NInputNumber: true, NColorPicker: true,
        AppSelect: true, AttachmentPicker: true, SystemLogo: true
      }
    }
  });
  const switches = () => panel.findAllComponents(NSwitch);
  expect(panel.text()).toContain('节点执行策略');
  expect(panel.text()).toContain('允许工作流执行删除类动作');
  expect(switches().map(item => item.props('value'))).toEqual([true, false]);
  await switches()[1].trigger('click');
  await switches()[0].trigger('click');
  expect(panel.text()).not.toContain('允许工作流执行删除类动作');
  expect(switches()).toHaveLength(1);
  await switches()[0].trigger('click');
  expect(switches().map(item => item.props('value'))).toEqual([true, true]);

  await panel.setProps({ definition: { ...executionPolicy, revision: 1, source: 'tenant', values: { allow_write: false, allow_destructive: true } } });
  expect(switches().map(item => item.props('value'))).toEqual([false]);
  expect(panel.findComponent({ name: 'NPopconfirm' }).exists()).toBe(true);
});
