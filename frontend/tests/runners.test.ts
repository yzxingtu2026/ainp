import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushPromises, mount } from '@vue/test-utils';
import type { VueWrapper } from '@vue/test-utils';
import { nextTick } from 'vue';
import {
  NAlert,
  NButton,
  NCard,
  NDataTable,
  NDrawer,
  NDrawerContent,
  NEmpty,
  NFormItem,
  NInput,
  NList,
  NListItem,
  NModal,
  NPagination,
  NPopconfirm,
  NSpace,
  NThing,
  NTooltip
} from 'naive-ui';
import Runners from '@/views/ai/runners/index.vue';
import { useAuthStore } from '@/store/modules/auth';
import type { Runner } from '@/service/api/runners';

const api = vi.hoisted(() => ({
  listNodes: vi.fn(),
  listCredentials: vi.fn(),
  deleteRunner: vi.fn(),
  forceOffline: vi.fn()
}));
vi.mock('@/service/api/runners', () => ({
  ...api,
  createCredential: vi.fn(),
  issueCredential: vi.fn(),
  revokeCredential: vi.fn()
}));
vi.mock('@/locales', () => ({ $t: (key: string) => key }));
const push = vi.hoisted(() => vi.fn());
vi.mock('vue-router', async importOriginal => ({
  ...(await importOriginal<typeof import('vue-router')>()),
  useRouter: () => ({ push })
}));
vi.mock('@/store/modules/auth', async () => {
  const { reactive } = await import('vue');
  const store = reactive({ userInfo: { buttons: ['*'], tenantId: 'a', userId: 'u' } });
  return { useAuthStore: () => store };
});
vi.mock('@/hooks/business/auth', async () => {
  const { useAuthStore: store } = await import('@/store/modules/auth');
  return {
    useAuth: () => ({
      hasAuth: (permission: string) => store().userInfo.buttons.some(p => p === '*' || p === permission)
    })
  };
});

const row: Runner = {
  id: 'r1',
  name: 'alpha',
  status: 'offline',
  labels: ['cpu'],
  capacity: 1,
  protocol_version: 1,
  created_at: '',
  last_heartbeat_at: '',
  revoked_at: null
};
const mounted: VueWrapper[] = [];
async function mountPage(node = row, total = 1) {
  api.listNodes.mockResolvedValue({
    data: { items: [node], total, protocol_version: 1, has_online: node.status === 'online', has_credentials: true }
  });
  const wrapper = mount(Runners, {
    global: {
      components: {
        NAlert,
        NButton,
        NCard,
        NDataTable,
        NDrawer,
        NDrawerContent,
        NEmpty,
        NFormItem,
        NInput,
        NList,
        NListItem,
        NModal,
        NPagination,
        NPopconfirm,
        NSpace,
        NThing
      },
      stubs: { SvgIcon: true, RouterLink: { props: ['to'], template: '<a :href="to"><slot/></a>' } }
    }
  });
  mounted.push(wrapper);
  await flushPromises();
  return wrapper;
}
function deleteConfirm(wrapper: VueWrapper) {
  return wrapper.findAllComponents(NPopconfirm).find(p => p.text().includes('common.delete'))!;
}
beforeEach(() => {
  vi.clearAllMocks();
  useAuthStore().userInfo.buttons = ['*'];
  api.listCredentials.mockResolvedValue({ data: { items: [], total: 0 } });
  api.deleteRunner.mockResolvedValue({ error: null });
});
afterEach(() => mounted.splice(0).forEach(wrapper => wrapper.unmount()));

describe('runner deletion', () => {
  it('uses shared actions and hides delete / the whole column as permission changes', async () => {
    const wrapper = await mountPage();
    expect(wrapper.getComponent(NDataTable).props('columns')?.at(-1)).toMatchObject({ key: 'actions', fixed: 'right' });
    expect(wrapper.findAll('.table-actions__link').map(button => button.text())).toEqual([
      'runners.details',
      'runners.disconnect',
      'common.delete'
    ]);
    useAuthStore().userInfo.buttons = ['operations.runner_list', 'operations.runner_job_list'];
    await nextTick();
    expect(wrapper.findAll('.table-actions__link').map(button => button.text())).toEqual(['runners.details']);
    useAuthStore().userInfo.buttons = ['operations.runner_list'];
    await nextTick();
    expect(wrapper.findAll('.table-actions__link').map(button => button.text())).toEqual(['runners.details']);
    expect(wrapper.get('a').attributes('href')).toBe('/ai/runners/r1');
    expect(wrapper.get('a').text()).toBe('alpha');
    await wrapper.get('.table-actions__link').trigger('click');
    expect(push).toHaveBeenCalledWith('/ai/runners/r1');
    useAuthStore().userInfo.buttons = [];
    await nextTick();
    expect(wrapper.getComponent(NDataTable).props('columns')).toHaveLength(7);
  });

  it('disables online deletion with a reason and cannot issue a delete', async () => {
    const wrapper = await mountPage({ ...row, status: 'online' });
    const button = wrapper.findAllComponents(NButton).find(b => b.text() === 'common.delete')!;
    expect(button.props('disabled')).toBe(true);
    const tooltip = wrapper.findAllComponents(NTooltip).find(t => !t.props('disabled'))!;
    expect(tooltip.text()).toContain('common.delete');
    expect(wrapper.find('.table-actions__item[tabindex="0"]').exists()).toBe(true);
    deleteConfirm(wrapper).vm.$emit('positive-click');
    await flushPromises();
    expect(api.deleteRunner).not.toHaveBeenCalled();
  });

  it('cancels without a request, confirms once, refreshes nodes and open credentials', async () => {
    const wrapper = await mountPage();
    const credentialsButton = wrapper.findAllComponents(NButton).find(b => b.text() === 'runners.credentials')!;
    await credentialsButton.trigger('click');
    await flushPromises();
    const confirm = deleteConfirm(wrapper);
    confirm.vm.$emit('negative-click');
    await flushPromises();
    expect(api.deleteRunner).not.toHaveBeenCalled();
    const listCalls = api.listNodes.mock.calls.length;
    const tokenCalls = api.listCredentials.mock.calls.length;
    confirm.vm.$emit('positive-click');
    confirm.vm.$emit('positive-click');
    await flushPromises();
    expect(api.deleteRunner).toHaveBeenCalledTimes(1);
    expect(api.deleteRunner).toHaveBeenCalledWith('r1', expect.any(String));
    expect(api.listNodes).toHaveBeenCalledTimes(listCalls + 1);
    expect(api.listCredentials).toHaveBeenCalledTimes(tokenCalls + 1);
  });

  it('keeps the list on API failure and allows retry with a fresh key', async () => {
    const wrapper = await mountPage();
    api.deleteRunner.mockResolvedValueOnce({ error: { code: 1 } });
    const calls = api.listNodes.mock.calls.length;
    const confirm = deleteConfirm(wrapper);
    confirm.vm.$emit('positive-click');
    await flushPromises();
    expect(api.listNodes).toHaveBeenCalledTimes(calls);
    confirm.vm.$emit('positive-click');
    await flushPromises();
    expect(api.deleteRunner).toHaveBeenCalledTimes(2);
    expect(api.deleteRunner.mock.calls[0][1]).not.toBe(api.deleteRunner.mock.calls[1][1]);
    expect(api.listNodes).toHaveBeenCalledTimes(calls + 1);
  });

  it('returns to the preceding page after deleting its last row', async () => {
    const wrapper = await mountPage(row, 21);
    wrapper.getComponent(NPagination).vm.$emit('update:page', 2);
    await flushPromises();
    expect(api.listNodes).toHaveBeenLastCalledWith({ page: 2, page_size: 20 });
    deleteConfirm(wrapper).vm.$emit('positive-click');
    await flushPromises();
    expect(api.listNodes).toHaveBeenLastCalledWith({ page: 1, page_size: 20 });
  });

  it('hides force-offline for revoked runners while retaining delete and details', async () => {
    const wrapper = await mountPage({ ...row, revoked_at: '2026-12-24T00:00:00Z' });
    expect(wrapper.findAll('.table-actions__link').map(button => button.text())).toEqual([
      'runners.details',
      'common.delete'
    ]);
  });
});
