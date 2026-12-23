import { flushPromises, mount } from '@vue/test-utils';
import { beforeEach, expect, it, vi } from 'vitest';
import { setLocale } from '@/locales';
import Workflows from '@/views/ai/workflows/index.vue';

const api = vi.hoisted(() => ({ request: vi.fn(), permissions: new Set<string>() }));
vi.mock('@/service/request', async () => {
  const errors = await import('@/service/request/error');
  return {
    request: api.request,
    getRequestErrorMessage: errors.getRequestErrorMessage,
    isRevisionConflictError: errors.isRevisionConflictError
  };
});
vi.mock('@/hooks/common/table', () => ({
  toListPageQuery: ({ page, pageSize }: { page: number; pageSize: number }) => ({ page, page_size: pageSize })
}));
vi.mock('@/hooks/business/auth', () => ({ useAuth: () => ({ hasAuth: (key: string) => api.permissions.has(key) }) }));
vi.mock('@/store/modules/auth', () => ({ useAuthStore: () => ({ userInfo: { userId: 'u', tenantId: 't' } }) }));
vi.mock('vue-router', () => ({ useRouter: () => ({ push: vi.fn() }) }));
vi.mock('@/components/common/code-tag.vue', () => ({ default: {} }));
vi.mock('@/views/ai/workflows/connectors.vue', () => ({ default: {} }));

const row = { name: '订单流程', code: 'orders', revision: 7, enabled: true };
const list = { data: { items: [row], total: 1 } };
const box = { template: '<div><slot /></div>' };
function renderList() {
  return mount(Workflows, {
    global: {
      stubs: {
        NCard: box,
        NTabs: box,
        NTabPane: box,
        NSpin: box,
        NTable: { template: '<table><slot /></table>' },
        NSpace: box,
        NSwitch: true,
        NButton: { template: '<button><slot /></button>' },
        NPopconfirm: {
          template: `<div><slot name="trigger" /><div class="prompt"><slot /></div>
            <button class="confirm" @click="$emit('positive-click')" /></div>`
        },
        NPagination: { template: '<button class="next" @click="$emit(\'update:page\', 2)" />' },
        NModal: true,
        NForm: true,
        NFormItem: true,
        NInput: true
      }
    }
  });
}

beforeEach(() => {
  api.request.mockReset().mockResolvedValueOnce(list);
  api.permissions.clear();
  setLocale('zh-CN');
});

it('does not show deletion to an editor without workflow.delete', async () => {
  api.permissions.add('workflow.get');
  const wrapper = renderList();
  await flushPromises();
  expect(wrapper.text()).toContain('进入编辑器');
  expect(wrapper.text()).not.toContain('删除');
  wrapper.unmount();
});

it('confirms independently of edit access, posts the current revision and reloads on success', async () => {
  api.permissions.add('workflow.delete');
  api.request.mockResolvedValueOnce({ data: { revision: 8 } }).mockResolvedValueOnce({ data: { items: [], total: 0 } });
  const wrapper = renderList();
  await flushPromises();
  await wrapper.get('tbody button').trigger('click');
  expect(api.request).toHaveBeenCalledTimes(1);
  expect(wrapper.get('.prompt').text()).toContain('订单流程');
  expect(wrapper.get('.prompt').text()).toContain('运行历史将保留，但工作流将不再可访问且不可恢复');
  await wrapper.get('.confirm').trigger('click');
  await flushPromises();
  const request = api.request.mock.calls[1][0];
  expect(request).toMatchObject({ url: '/api/v1/workflows/delete', method: 'post' });
  expect(JSON.parse(request.data)).toEqual({ code: 'orders', revision: 7 });
  expect(request.headers['Idempotency-Key']).toBeTruthy();
  expect(api.request.mock.calls[2][0].url).toBe('/api/v1/workflows/list');
  expect(wrapper.find('tbody tr').exists()).toBe(false);
  wrapper.unmount();
});

it('keeps the row and delegates the active-run conflict to the global request handler', async () => {
  setLocale('en-US');
  api.permissions.add('workflow.delete');
  api.request.mockResolvedValueOnce({ data: null, error: { response: { status: 409 } } });
  const wrapper = renderList();
  await flushPromises();
  expect(wrapper.get('.prompt').text()).toContain('Run history will be kept');
  await wrapper.get('.confirm').trigger('click');
  await flushPromises();
  expect(api.request.mock.calls[1][0].errorMode).toBeUndefined();
  expect(api.request).toHaveBeenCalledTimes(2);
  expect(wrapper.text()).toContain('订单流程');
  wrapper.unmount();
});

it('returns to the preceding page after deleting the last row', async () => {
  api.permissions.add('workflow.delete');
  const lastPage = { data: { items: [row], total: 21 } };
  api.request
    .mockReset()
    .mockResolvedValueOnce(lastPage)
    .mockResolvedValueOnce(lastPage)
    .mockResolvedValueOnce({ data: { revision: 8 } })
    .mockResolvedValueOnce({ data: { items: [], total: 0 } });
  const wrapper = renderList();
  await flushPromises();
  await wrapper.get('.next').trigger('click');
  await flushPromises();
  await wrapper.get('.confirm').trigger('click');
  await flushPromises();
  expect(api.request.mock.calls.map(([req]) => JSON.parse(req.data).page)).toEqual([1, 2, undefined, 1]);
  wrapper.unmount();
});
