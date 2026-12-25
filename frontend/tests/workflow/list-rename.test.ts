import { flushPromises, mount } from '@vue/test-utils';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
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
const input = {
  props: ['value', 'disabled', 'readonly'],
  emits: ['update:value'],
  template:
    '<input :value="value" :disabled="disabled" :readonly="readonly" @input="$emit(\'update:value\', $event.target.value)" />'
};
function renderList() {
  return mount(Workflows, {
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
        NSwitch: true,
        NTooltip: box,
        NDropdown: box,
        SvgIcon: true,
        NButton: {
          props: ['disabled', 'loading'],
          template: '<button :disabled="disabled"><slot /></button>'
        },
        NPopconfirm: box,
        NPagination: true,
        NModal: { props: ['show'], template: '<div v-if="show" class="modal"><slot /></div>' },
        NForm: box,
        NFormItem: box,
        NInput: input
      }
    }
  });
}

const message = { warning: vi.fn(), error: vi.fn(), success: vi.fn() };

beforeEach(() => {
  api.request.mockReset().mockResolvedValueOnce(list);
  api.permissions.clear();
  setLocale('zh-CN');
  message.warning.mockClear();
  message.error.mockClear();
  window.$message = message as unknown as typeof window.$message;
});
afterEach(() => {
  window.$message = undefined;
});

it('does not show rename without workflow.update', async () => {
  api.permissions.add('workflow.get');
  const wrapper = renderList();
  await flushPromises();
  expect(wrapper.text()).toContain('进入编辑器');
  expect(wrapper.text()).not.toContain('重命名');
  wrapper.unmount();
});

it('renames with the current revision, keeps code immutable and reloads on success', async () => {
  api.permissions.add('workflow.update');
  const renamed = { data: { items: [{ ...row, name: '新名称', revision: 8 }], total: 1 } };
  api.request.mockResolvedValueOnce({ data: { revision: 8 } }).mockResolvedValueOnce(renamed);
  const wrapper = renderList();
  await flushPromises();
  await wrapper.get('.row button').trigger('click');
  const inputs = wrapper.findAll('.modal input');
  expect(inputs[0].attributes('readonly')).toBeDefined();
  expect((inputs[0].element as HTMLInputElement).value).toBe('orders');
  expect(inputs[1].attributes('maxlength')).toBe('200');
  const submit = wrapper.get('.modal button');
  expect(submit.attributes('disabled')).toBeDefined();
  await inputs[1].setValue('新名称');
  expect(wrapper.get('.modal button').attributes('disabled')).toBeUndefined();
  await wrapper.get('.modal button').trigger('click');
  await flushPromises();
  const request = api.request.mock.calls[1][0];
  expect(request).toMatchObject({ url: '/api/v1/workflows/update', method: 'post', errorMode: 'custom' });
  expect(JSON.parse(request.data)).toEqual({ code: 'orders', revision: 7, name: '新名称' });
  expect(api.request.mock.calls[2][0].url).toBe('/api/v1/workflows/list');
  expect(wrapper.find('.modal').exists()).toBe(false);
  expect(wrapper.get('.table').text()).toContain('新名称');
  wrapper.unmount();
});

it('keeps the modal and draft on revision conflict with a Chinese prompt', async () => {
  api.permissions.add('workflow.update');
  api.request.mockResolvedValueOnce({ data: null, error: { isAxiosError: true, response: { data: { code: 40004 } } } });
  const wrapper = renderList();
  await flushPromises();
  await wrapper.get('.row button').trigger('click');
  await wrapper.findAll('.modal input')[1].setValue('新名称');
  await wrapper.get('.modal button').trigger('click');
  await flushPromises();
  expect(message.warning).toHaveBeenCalledWith('工作流已被他人更新，请刷新后重试');
  expect(wrapper.find('.modal').exists()).toBe(true);
  expect((wrapper.findAll('.modal input')[1].element as HTMLInputElement).value).toBe('新名称');
  expect(api.request).toHaveBeenCalledTimes(2);
  wrapper.unmount();
});

it('shows the English conflict prompt and delegates other failures to the envelope message', async () => {
  setLocale('en-US');
  api.permissions.add('workflow.update');
  api.request
    .mockResolvedValueOnce({ data: null, error: { isAxiosError: true, response: { data: { code: 40004 } } } })
    .mockResolvedValueOnce({
      data: null,
      error: { isAxiosError: true, response: { data: { code: 50000, message: 'backend exploded' } } }
    });
  const wrapper = renderList();
  await flushPromises();
  await wrapper.get('.row button').trigger('click');
  await wrapper.findAll('.modal input')[1].setValue('Renamed');
  await wrapper.get('.modal button').trigger('click');
  await flushPromises();
  expect(message.warning).toHaveBeenCalledWith('The workflow has been updated by someone else. Refresh and try again');
  await wrapper.get('.modal button').trigger('click');
  await flushPromises();
  expect(message.error).toHaveBeenCalledWith('backend exploded');
  expect(wrapper.find('.modal').exists()).toBe(true);
  wrapper.unmount();
});

it('trims the submitted name and blocks blank or unchanged submissions', async () => {
  api.permissions.add('workflow.update');
  api.request.mockResolvedValueOnce({ data: { revision: 8 } }).mockResolvedValueOnce(list);
  const wrapper = renderList();
  await flushPromises();
  await wrapper.get('.row button').trigger('click');
  const nameInput = wrapper.findAll('.modal input')[1];
  await nameInput.setValue('   ');
  expect(wrapper.get('.modal button').attributes('disabled')).toBeDefined();
  await wrapper.get('.modal button').trigger('click');
  await flushPromises();
  expect(api.request).toHaveBeenCalledTimes(1);
  await nameInput.setValue('  新名称  ');
  await wrapper.get('.modal button').trigger('click');
  await flushPromises();
  expect(JSON.parse(api.request.mock.calls[1][0].data).name).toBe('新名称');
  wrapper.unmount();
});
it('collapses rename and delete into the more dropdown beyond three visible actions', async () => {
  ['workflow.get', 'workflow.run_list', 'workflow.update', 'workflow.delete'].forEach(key => api.permissions.add(key));
  api.request.mockResolvedValueOnce({ data: { items: [], total: 0 } });
  const wrapper = renderList();
  await flushPromises();
  expect(wrapper.findAll('.table-actions__link:not(.table-actions__more)').map(link => link.text())).toEqual([
    '进入编辑器',
    '运行历史'
  ]);
  await wrapper.get('.table-actions__more').trigger('click');
  await flushPromises();
  const options = Array.from(document.querySelectorAll('.n-dropdown-option-body'));
  expect(options.map(option => option.textContent?.trim())).toEqual(['重命名', '删除']);
  (options.find(option => option.textContent?.trim() === '重命名') as HTMLElement).click();
  await flushPromises();
  expect(wrapper.find('.modal').exists()).toBe(true);
  expect(wrapper.findAll('.modal input')[0].attributes('readonly')).toBeDefined();
  wrapper.unmount();
  document.body.innerHTML = '';
});
