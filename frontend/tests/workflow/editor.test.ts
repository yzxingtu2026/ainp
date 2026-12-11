import { defineComponent, h, nextTick } from 'vue';
import { flushPromises, mount } from '@vue/test-utils';
import { afterEach, expect, it, vi } from 'vitest';
import Editor from '@/views/ai/workflow-editor/index.vue';
import type { CanvasNode, Graph } from '@/utils/workflow/graph';
import type { Detail } from '@/service/api/workflows';

const api = vi.hoisted(() => ({
  connectors: vi.fn(),
  preview: vi.fn(),
  get: vi.fn(),
  catalog: vi.fn(),
  update: vi.fn(),
  publish: vi.fn()
}));
vi.mock('@/service/api/workflows', () => ({ workflows: api }));
vi.mock('@/hooks/business/auth', () => ({ useAuth: () => ({ hasAuth: () => true }) }));
vi.mock('@/store/modules/auth', () => ({ useAuthStore: () => ({ userInfo: { userId: 'u', tenantId: 't' } }) }));
vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { code: 'orders' }, query: {} }),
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
const stubs = Object.fromEntries(
  'NTabs NTabPane NTag NSpace NButton NAlert NDrawer NDrawerContent NEmpty NSpin NInput'.split(' ').map(k => [k, box])
);
const node: CanvasNode = {
  id: 'start',
  type: 'workflow',
  position: { x: 0, y: 0 },
  data: { kind: 'trigger.manual', config: {} }
};
const initial: Graph = { schema_version: 1, nodes: [], edges: [] };
afterEach(() => {
  vi.useRealTimers();
  vi.clearAllMocks();
});
it('serializes overlapping draft edits, advances revision and publishes only the saved graph', async () => {
  vi.useFakeTimers();
  const detail: Detail = {
    code: 'orders',
    name: 'Orders',
    description: '',
    revision: 1,
    enabled: true,
    published_version_id: null,
    version: { number: 1, id: 'v1', status: 'draft', graph_json: initial }
  };
  api.get.mockImplementation(() => Promise.resolve({ data: structuredClone(detail) }));
  api.catalog.mockResolvedValue({
    data: {
      actions: [],
      node_types: [{ id: 'trigger.manual', title: 'Start', category: 'trigger', config_schema: { type: 'object' } }]
    }
  });
  let finish!: (v: unknown) => void;
  api.update
    .mockImplementationOnce(
      () =>
        new Promise(resolve => {
          finish = resolve;
        })
    )
    .mockResolvedValueOnce({ data: { revision: 3 } });
  api.publish.mockResolvedValue({ data: { revision: 4 } });
  const wrapper = mount(Editor, {
    global: { stubs: { ...stubs, NButton: { template: '<button><slot /></button>' }, VueFlow: flow } }
  });
  try {
    await flushPromises();
    const canvas = wrapper.getComponent(flow);
    canvas.vm.$emit('update:nodes', [node]);
    await nextTick();
    await vi.advanceTimersByTimeAsync(700);
    expect(api.update).toHaveBeenCalledTimes(1);
    canvas.vm.$emit('update:nodes', [{ ...node, position: { x: 32, y: 48 } }]);
    await nextTick();
    await vi.advanceTimersByTimeAsync(700);
    expect(api.update).toHaveBeenCalledTimes(1);
    finish({ data: { revision: 2 } });
    await flushPromises();
    await vi.advanceTimersByTimeAsync(700);
    expect(api.update).toHaveBeenLastCalledWith('orders', 2, {
      graph_json: {
        schema_version: 1,
        edges: [],
        nodes: [{ id: 'start', type: 'trigger.manual', position: { x: 32, y: 48 }, config: {} }]
      }
    });
    const button = wrapper.findAll('button').find(el => el.text() === 'workflow.publish');
    expect(button).toBeDefined();
    await button!.trigger('click');
    await flushPromises();
    expect(api.publish).toHaveBeenCalledWith('orders', 3);
  } finally {
    wrapper.unmount();
  }
});

it('previews an enabled connector and projects only the selected portable capability onto the canvas', async () => {
  const cap = {
    name: 'lookup',
    description: '查询订单',
    input_schema: { type: 'object', properties: {} },
    risk: 'medium',
    fingerprint: 'abc',
    side_effect: 'external'
  };
  api.get.mockResolvedValue({
    data: { code: 'orders', revision: 2, version: { graph_json: initial, status: 'draft' } }
  });
  api.catalog.mockResolvedValue({
    data: {
      actions: [],
      node_types: [{ id: 'connector.call', title: '调用连接器', config_schema: { type: 'object' } }]
    }
  });
  api.connectors.mockResolvedValue({
    data: {
      total: 2,
      items: [
        { name: '订单系统', code: 'merchant', enabled: true },
        { name: '禁用', code: 'off', enabled: false }
      ]
    }
  });
  api.preview.mockResolvedValue({ data: { capabilities: [cap] } });
  const wrapper = mount(Editor, {
    global: { stubs: { ...stubs, NButton: { template: '<button><slot /></button>' }, VueFlow: flow } }
  });
  try {
    await flushPromises();
    const button = (label: string) => wrapper.findAll('button').find(b => b.text() === label);
    expect(button('禁用')).toBeUndefined();
    expect(button('merchant · lookup')).toBeUndefined();
    await button('订单系统')!.trigger('click');
    await flushPromises();
    expect(api.preview).toHaveBeenCalledWith('merchant');
    await button('merchant · lookup')!.trigger('click');
    expect(wrapper.getComponent(flow).props('nodes')).toMatchObject([
      {
        data: {
          kind: 'connector.call',
          config: { connector_code: 'merchant', capability: 'lookup', fingerprint: 'abc' }
        }
      }
    ]);
  } finally {
    wrapper.unmount();
  }
});
