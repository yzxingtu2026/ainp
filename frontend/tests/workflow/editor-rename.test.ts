import { defineComponent, h, nextTick, reactive } from 'vue';
import { flushPromises, mount } from '@vue/test-utils';
import { afterEach, expect, it, vi } from 'vitest';
import Editor from '@/views/ai/workflow-editor/index.vue';
import type { CanvasNode, Graph } from '@/utils/workflow/graph';
import type { Detail } from '@/service/api/workflows';

const api = vi.hoisted(() => ({
  nodeLatest: vi.fn().mockResolvedValue({ data: null }),
  connectors: vi.fn(),
  preview: vi.fn(),
  get: vi.fn(),
  catalog: vi.fn(),
  update: vi.fn(),
  publish: vi.fn(),
  draftRun: vi.fn(),
  denied: [] as string[]
}));
vi.mock('@iconify/vue', async original => ({
  ...(await original<typeof import('@iconify/vue')>()),
  Icon: { render: () => null }
}));
vi.mock('@/composition/runtime', async () => {
  const { workflowNodes } = await import('../../examples/workflow-admin/nodes');
  return { getAdminApplication: () => ({ workflowNodes }) };
});
vi.mock('@/service/api/workflows', () => ({ workflows: api }));
vi.mock('@/hooks/business/auth', () => ({ useAuth: () => ({ hasAuth: (key: string) => !api.denied.includes(key) }) }));
const identity = reactive({ userId: 'u', tenantId: 't' });
vi.mock('@/store/modules/auth', () => ({ useAuthStore: () => ({ userInfo: identity }) }));
vi.mock('vue-router', () => ({
  useRoute: () => ({ name: 'ai_workflow-editor', params: { code: 'orders' }, query: {} }),
  useRouter: () => ({ push: vi.fn() }),
  onBeforeRouteUpdate: vi.fn(),
  onBeforeRouteLeave: vi.fn()
}));
vi.mock('@/locales', () => ({ $t: (key: string) => key }));
vi.mock('@/views/ai/workflow-editor/run-panel.vue', () => ({ default: { render: () => null } }));
const box = defineComponent({ setup: (_, ctx) => () => h('div', ctx.slots.default?.()) });
const flow = defineComponent({
  name: 'VueFlow',
  props: ['nodes', 'edges'],
  emits: ['update:nodes', 'update:edges'],
  setup: () => () => h('div')
});
const stubs = {
  ...Object.fromEntries(
    'NTabs NTabPane NTag NSpace NButton NAlert NDrawer NDrawerContent NEmpty NSpin NInput'.split(' ').map(k => [k, box])
  ),
  NodeToolbar: box,
  NFormItem: box,
  NTooltip: { template: '<div><slot name="trigger" /><slot /></div>' }
};
const node: CanvasNode = {
  id: 'start',
  type: 'workflow',
  position: { x: 0, y: 0 },
  data: { kind: 'trigger.manual', config: {} }
};
const initial: Graph = { schema_version: 1, nodes: [], edges: [] };
function detailFixture(): Detail {
  return {
    code: 'orders',
    name: 'Orders',
    description: '',
    revision: 1,
    enabled: true,
    published_version_id: null,
    version: { number: 1, id: 'v1', status: 'draft', graph_json: initial }
  };
}
function mountEditor() {
  api.get.mockImplementation(() => Promise.resolve({ data: detailFixture() }));
  api.catalog.mockResolvedValue({
    data: {
      actions: [],
      node_types: [{ id: 'trigger.manual', title: 'Start', category: 'trigger', config_schema: { type: 'object' } }]
    }
  });
  return mount(Editor, { global: { stubs: { ...stubs, VueFlow: flow } } });
}
afterEach(() => {
  vi.useRealTimers();
  vi.clearAllMocks();
  api.denied = [];
  identity.tenantId = 't';
  window.$message = undefined;
});

it('renames inline from the header and saves the canvas against the advanced revision', async () => {
  vi.useFakeTimers();
  api.update.mockResolvedValueOnce({ data: { revision: 2 } }).mockResolvedValueOnce({ data: { revision: 3 } });
  const wrapper = mountEditor();
  try {
    await flushPromises();
    const heading = wrapper.get('h2');
    expect(heading.text()).toBe('Orders');
    await heading.trigger('click');
    const input = wrapper.get('.rename-input');
    expect((input.element as HTMLInputElement).value).toBe('Orders');
    await input.setValue('Renamed');
    await input.trigger('keydown.enter');
    await flushPromises();
    expect(api.update).toHaveBeenCalledWith('orders', 1, { name: 'Renamed' }, { errorMode: 'custom' });
    expect(wrapper.get('h2').text()).toBe('Renamed');
    expect(wrapper.find('.rename-input').exists()).toBe(false);
    const canvas = wrapper.getComponent(flow);
    canvas.vm.$emit('update:nodes', [node]);
    await nextTick();
    await vi.advanceTimersByTimeAsync(700);
    expect(api.update).toHaveBeenLastCalledWith('orders', 2, {
      graph_json: {
        schema_version: 1,
        edges: [],
        nodes: [{ id: 'start', type: 'trigger.manual', position: { x: 0, y: 0 }, config: {} }]
      }
    });
  } finally {
    wrapper.unmount();
  }
});

it('keeps the draft and holds local changes when the revision conflicts', async () => {
  vi.useFakeTimers();
  const warning = vi.fn();
  window.$message = { warning } as unknown as typeof window.$message;
  api.update.mockResolvedValueOnce({ data: null, error: { isAxiosError: true, response: { data: { code: 40004 } } } });
  const wrapper = mountEditor();
  try {
    await flushPromises();
    await wrapper.get('h2').trigger('click');
    const input = wrapper.get('.rename-input');
    await input.setValue('Renamed');
    await input.trigger('keydown.enter');
    await flushPromises();
    expect(warning).toHaveBeenCalledWith('workflow.renameConflict');
    expect((wrapper.get('.rename-input').element as HTMLInputElement).value).toBe('Renamed');
    const canvas = wrapper.getComponent(flow);
    canvas.vm.$emit('update:nodes', [node]);
    await nextTick();
    await vi.advanceTimersByTimeAsync(700);
    expect(api.update).toHaveBeenCalledTimes(1);
  } finally {
    wrapper.unmount();
  }
});

it('cancels on Esc and skips empty or unchanged names', async () => {
  api.update.mockResolvedValue({ data: { revision: 2 } });
  const wrapper = mountEditor();
  try {
    await flushPromises();
    await wrapper.get('h2').trigger('click');
    await wrapper.get('.rename-input').setValue('   ');
    await wrapper.get('.rename-input').trigger('keydown.enter');
    await flushPromises();
    expect(api.update).not.toHaveBeenCalled();
    expect(wrapper.find('.rename-input').exists()).toBe(false);
    await wrapper.get('h2').trigger('click');
    await wrapper.get('.rename-input').setValue('Orders');
    await wrapper.get('.rename-input').trigger('blur');
    await flushPromises();
    expect(api.update).not.toHaveBeenCalled();
    expect(wrapper.find('.rename-input').exists()).toBe(false);
    await wrapper.get('h2').trigger('click');
    await wrapper.get('.rename-input').setValue('Other');
    await wrapper.get('.rename-input').trigger('keydown.esc');
    await flushPromises();
    expect(api.update).not.toHaveBeenCalled();
    expect(wrapper.find('.rename-input').exists()).toBe(false);
    expect(wrapper.get('h2').text()).toBe('Orders');
  } finally {
    wrapper.unmount();
  }
});

it('commits on blur and reports non-conflict failures with the envelope message', async () => {
  const error = vi.fn();
  window.$message = { error } as unknown as typeof window.$message;
  api.update.mockResolvedValueOnce({
    data: null,
    error: { isAxiosError: true, response: { data: { code: 50000, message: 'boom' } } }
  });
  const wrapper = mountEditor();
  try {
    await flushPromises();
    await wrapper.get('h2').trigger('click');
    const input = wrapper.get('.rename-input');
    await input.setValue('Renamed');
    await input.trigger('blur');
    await flushPromises();
    expect(api.update).toHaveBeenCalledWith('orders', 1, { name: 'Renamed' }, { errorMode: 'custom' });
    expect(error).toHaveBeenCalledWith('boom');
    expect((wrapper.get('.rename-input').element as HTMLInputElement).value).toBe('Renamed');
  } finally {
    wrapper.unmount();
  }
});

it('does not open the inline editor without update permission', async () => {
  api.denied = ['workflow.update'];
  const wrapper = mountEditor();
  try {
    await flushPromises();
    await wrapper.get('h2').trigger('click');
    expect(wrapper.find('.rename-input').exists()).toBe(false);
  } finally {
    wrapper.unmount();
  }
});

it('drops the inline draft when the editor reloads for another tenant or workflow', async () => {
  api.update.mockResolvedValue({ data: { revision: 2 } });
  const wrapper = mountEditor();
  try {
    await flushPromises();
    await wrapper.get('h2').trigger('click');
    await wrapper.get('.rename-input').setValue('Renamed');
    identity.tenantId = 't2';
    await flushPromises();
    expect(wrapper.find('.rename-input').exists()).toBe(false);
    expect(wrapper.get('h2').text()).toBe('Orders');
    expect(api.update).not.toHaveBeenCalled();
  } finally {
    wrapper.unmount();
  }
});
