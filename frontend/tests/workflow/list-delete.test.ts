import { flushPromises, mount } from '@vue/test-utils';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { NPopconfirm } from 'naive-ui';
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
vi.mock('@/store/modules/auth', () => ({
  useAuthStore: () => ({ userInfo: { userId: 'u', tenantId: 't', buttons: Array.from(api.permissions) } })
}));
vi.mock('vue-router', () => ({ useRouter: () => ({ push: vi.fn() }) }));
vi.mock('@/components/common/code-tag.vue', () => ({ default: {} }));
vi.mock('@/views/ai/workflows/connectors.vue', () => ({ default: {} }));

const row = { name: '订单流程', code: 'orders', revision: 7, enabled: true };
const list = { data: { items: [row], total: 1 } };
const box = { template: '<div><slot /></div>' };
const mounted: ReturnType<typeof mount>[] = [];
function renderList() {
  const wrapper = mount(Workflows, {
    global: {
      stubs: {
        NCard: box,
        NTabs: box,
        NTabPane: box,
        NDataTable: {
          props: ['columns', 'data'],
          template:
            '<div class="table"><div v-for="r in data" :key="r.code" class="row">' +
            '<span v-for="col in columns" :key="col.key" class="cell"><component :is="renderCell(col, r)" /></span>' +
            '</div></div>',
          methods: {
            renderCell(col: { render?: (r: unknown) => unknown; key: string }, r: Record<string, unknown>) {
              return () => (col.render ? col.render(r) : String(r[col.key] ?? ''));
            }
          }
        },
        SvgIcon: true,
        NPagination: { template: '<button class="next" @click="$emit(\'update:page\', 2)" />' },
        NModal: true,
        NForm: true,
        NFormItem: true,
        NInput: true
      }
    }
  });
  mounted.push(wrapper);
  return wrapper;
}
function positiveButton() {
  const buttons = Array.from(document.querySelectorAll('.n-popconfirm .n-button'));
  return buttons.find(button => button.textContent?.trim() === '删除' || button.textContent?.trim() === 'Delete') as
    | HTMLElement
    | undefined;
}

beforeEach(() => {
  api.request.mockReset().mockResolvedValueOnce(list);
  api.permissions.clear();
  setLocale('zh-CN');
});
afterEach(() => {
  mounted.splice(0).forEach(wrapper => wrapper.unmount());
  document.body.innerHTML = '';
});

it('does not show deletion to an editor without workflow.delete', async () => {
  api.permissions.add('workflow.get');
  const wrapper = renderList();
  await flushPromises();
  expect(wrapper.text()).toContain('进入编辑器');
  expect(wrapper.text()).not.toContain('删除');
});

it('confirms independently of edit access, posts the current revision and reloads on success', async () => {
  api.permissions.add('workflow.delete');
  api.request.mockResolvedValueOnce({ data: { revision: 8 } }).mockResolvedValueOnce({ data: { items: [], total: 0 } });
  const wrapper = renderList();
  await flushPromises();
  await wrapper.get('.table-actions__link').trigger('click');
  await flushPromises();
  expect(api.request).toHaveBeenCalledTimes(1);
  expect(document.body.textContent).toContain('运行历史将保留，但工作流将不再可访问且不可恢复');
  positiveButton()!.click();
  await flushPromises();
  const request = api.request.mock.calls[1][0];
  expect(request).toMatchObject({ url: '/api/v1/workflows/delete', method: 'post' });
  expect(JSON.parse(request.data)).toEqual({ code: 'orders', revision: 7 });
  expect(request.headers['Idempotency-Key']).toBeTruthy();
  expect(api.request.mock.calls[2][0].url).toBe('/api/v1/workflows/list');
  expect(wrapper.find('.row').exists()).toBe(false);
});

it('keeps the row and delegates the active-run conflict to the global request handler', async () => {
  setLocale('en-US');
  api.permissions.add('workflow.delete');
  api.request.mockResolvedValueOnce({ data: null, error: { response: { status: 409 } } });
  const wrapper = renderList();
  await flushPromises();
  await wrapper.get('.table-actions__link').trigger('click');
  await flushPromises();
  expect(document.body.textContent).toContain('Run history will be kept');
  positiveButton()!.click();
  await flushPromises();
  expect(api.request.mock.calls[1][0].errorMode).toBeUndefined();
  expect(api.request).toHaveBeenCalledTimes(2);
  expect(wrapper.text()).toContain('订单流程');
});

it('does not issue a delete when the confirmation is cancelled', async () => {
  api.permissions.add('workflow.delete');
  const wrapper = renderList();
  await flushPromises();
  const confirm = wrapper.findAllComponents(NPopconfirm)[0];
  confirm.vm.$emit('negative-click');
  await flushPromises();
  expect(api.request).toHaveBeenCalledTimes(1);
  expect(wrapper.find('.row').exists()).toBe(true);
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
  await wrapper.get('.table-actions__link').trigger('click');
  await flushPromises();
  positiveButton()!.click();
  await flushPromises();
  expect(api.request.mock.calls.map(([req]) => JSON.parse(req.data).page)).toEqual([1, 2, undefined, 1]);
});
it('confirms a danger action selected from the more dropdown before deleting', async () => {
  ['workflow.get', 'workflow.run_list', 'workflow.update', 'workflow.delete'].forEach(key => api.permissions.add(key));
  api.request
    .mockResolvedValueOnce({ data: { items: [], total: 0 } })
    .mockResolvedValueOnce({ data: { revision: 8 } })
    .mockResolvedValueOnce({ data: { items: [], total: 0 } });
  const wrapper = renderList();
  await flushPromises();
  await wrapper.get('.table-actions__more').trigger('click');
  await flushPromises();
  const options = Array.from(document.querySelectorAll('.n-dropdown-option-body'));
  const deleteOption = options.find(option => option.textContent?.trim() === '删除') as HTMLElement;
  expect(deleteOption.innerHTML).toContain('color');
  const base = api.request.mock.calls.length;
  deleteOption.click();
  await flushPromises();
  expect(api.request).toHaveBeenCalledTimes(base);
  expect(document.body.textContent).toContain('运行历史将保留，但工作流将不再可访问且不可恢复');
  positiveButton()!.click();
  await flushPromises();
  expect(api.request.mock.calls[base][0].url).toBe('/api/v1/workflows/delete');
  expect(api.request.mock.calls[base + 1][0].url).toBe('/api/v1/workflows/list');
  expect(wrapper.find('.row').exists()).toBe(false);
});
