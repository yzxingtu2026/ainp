import { defineComponent, h, nextTick, reactive } from 'vue';
import { flushPromises, mount } from '@vue/test-utils';
import { afterEach, expect, it, vi } from 'vitest';
import Editor from '@/views/ai/workflow-editor/index.vue';
import { expandedGroups, paletteOpen } from '@/views/ai/workflow-editor/palette-state';
import type { CanvasNode, Graph } from '@/utils/workflow/graph';
import type { Catalog, Detail } from '@/service/api/workflows';
import { candidateFixture } from './candidate-fixture';

const api = vi.hoisted(() => ({
  nodeLatest: vi.fn().mockResolvedValue({ data: null }),
  connectors: vi.fn(),
  preview: vi.fn(),
  get: vi.fn(),
  catalog: vi.fn(),
  update: vi.fn(() => Promise.resolve({ data: { revision: 1 } })),
  publish: vi.fn(),
  draftRun: vi.fn(),
  denied: [] as string[]
}));
vi.mock('@iconify/vue', async original => ({
  ...(await original<typeof import('@iconify/vue')>()),
  Icon: { name: 'Icon', props: ['icon'], render: () => null }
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
const searchInput = {
  props: ['value'],
  emits: ['update:value'],
  template: '<input :value="value" @input="$emit(\'update:value\', $event.target.value)" />'
};
const node: CanvasNode = {
  id: 'start',
  type: 'workflow',
  position: { x: 0, y: 0 },
  data: { kind: 'trigger.manual', config: {} }
};
const initial: Graph = { schema_version: 1, nodes: [], edges: [] };

it('counts and searches candidates only, and keeps excluded nodes editable with a recommendation notice', async () => {
  paletteOpen.value = true;
  const { catalog, graph } = candidateFixture();
  api.get.mockResolvedValue({
    data: { code: 'orders', revision: 1, version: { id: 'v', status: 'draft', graph_json: graph } }
  });
  api.catalog.mockResolvedValue({ data: catalog });
  const canvas = defineComponent({
    name: 'CandidateCanvas',
    props: ['nodes'],
    emits: ['node-double-click'],
    setup: (_, ctx) => () =>
      h('button', { class: 'select-legacy', onClick: () => ctx.emit('node-double-click', { node: { id: 'n2' } }) })
  });
  const wrapper = mount(Editor, { global: { stubs: { ...stubs, NInput: searchInput, VueFlow: canvas } } });
  try {
    await flushPromises();
    expect(wrapper.findAll('.group-count').map(el => el.text())).toEqual(['1']);
    expect(wrapper.find('[data-entry-id="ai.agent_get"]').exists()).toBe(true);
    expect(wrapper.find('[data-entry-id="ai.agent_update"]').exists()).toBe(false);
    expect(wrapper.find('[data-entry-id="ai.agent_run_cancel"]').exists()).toBe(false);
    await wrapper.get('.palette-search input').setValue('取消');
    expect(wrapper.find('.palette-empty').exists()).toBe(true);
    await wrapper.get('.palette-search input').setValue('智能体详情');
    expect(wrapper.findAll('.group-count').map(el => el.text())).toEqual(['1']);
    await wrapper.get('.select-legacy').trigger('click');
    expect(wrapper.text()).toContain('workflow.actionNotRecommended');
    const form = wrapper.findAllComponents({ name: 'SchemaForm' }).at(-1);
    expect(form?.props('disabled')).toBe(false);
    expect(form?.props('value')).toEqual({ name: '原值' });
    form?.vm.$emit('change', { name: '已修改' });
    await nextTick();
    const legacy = wrapper
      .getComponent(canvas)
      .props('nodes')
      .find((n: CanvasNode) => n.id === 'n2');
    expect(legacy.data.config.arguments).toEqual({ name: '已修改' });
  } finally {
    wrapper.unmount();
  }
});
afterEach(() => {
  vi.useRealTimers();
  vi.clearAllMocks();
  api.denied = [];
  expandedGroups.value = new Set();
  paletteOpen.value = false;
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
  let finish!: (v: { data: { revision: number } }) => void;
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
  paletteOpen.value = true;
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

it('drops a catalog Action, renders an example extension and edits nodes without a custom panel', async () => {
  paletteOpen.value = true;
  api.get.mockResolvedValue({
    data: { code: 'orders', name: 'Orders', revision: 1, version: { id: 'v', status: 'draft', graph_json: initial } }
  });
  const schema = { type: 'object', properties: { prefix: { type: 'string', description: 'Text prefix' } } };
  api.catalog.mockResolvedValue({
    data: {
      actions: [
        {
          action_id: 'demo.echo_text',
          name: '回显文本',
          capability: 'demo',
          workflow_candidate: true,
          input_schema: { type: 'object', properties: { text: { type: 'string', title: '输入文本' } } }
        }
      ],
      node_types: ['action', 'demo.echo_transform', 'demo.generic'].map(id => ({
        id,
        title: id,
        category: 'demo',
        config_schema: schema
      }))
    }
  });
  const canvas = defineComponent({
    props: { nodes: { type: Array<CanvasNode>, required: true } },
    emits: ['init'],
    mounted() {
      this.$emit('init', { screenToFlowPosition: () => ({ x: 16, y: 32 }) });
    },
    setup: (props, ctx) => () =>
      h(
        'div',
        props.nodes.map(n => ctx.slots['node-workflow']?.({ ...n, selected: n === props.nodes.at(-1) }))
      )
  });
  const wrapper = mount(Editor, {
    global: {
      stubs: {
        ...stubs,
        AppSelect: true,
        VueFlow: canvas,
        Handle: true,
        CodeTag: true,
        NForm: box,
        NFormItem: { props: ['label'], template: '<label>{{ label }}<slot /></label>' },
        NButton: { template: '<button><slot /></button>' }
      }
    }
  });
  try {
    await flushPromises();
    const transfer = new DataTransfer();
    expect(wrapper.get('[data-entry-id="demo.echo_text"]').attributes('title')).toBeUndefined();
    await wrapper.get('[data-entry-id="demo.echo_text"]').trigger('dragstart', { dataTransfer: transfer });
    await wrapper.get('main').trigger('drop', { dataTransfer: transfer });
    expect(wrapper.getComponent(canvas).props('nodes')[0]).toMatchObject({
      position: { x: 16, y: 32 },
      data: { kind: 'action', config: { action_id: 'demo.echo_text' } }
    });
    expect(wrapper.text()).toContain('输入文本');

    await wrapper.get('[data-entry-id="demo.echo_transform"]').trigger('click');
    await vi.waitFor(() => expect(wrapper.find('fieldset input').exists()).toBe(true));
    await wrapper.get('fieldset input').setValue('收到：');
    await vi.waitFor(() => expect(wrapper.get('article.selected').text()).toContain('收到：…'));

    await wrapper.get('[data-entry-id="demo.generic"]').trigger('click');
    expect(wrapper.text()).toContain('Text prefix');
    expect(wrapper.getComponent(canvas).props('nodes')).toHaveLength(3);
  } finally {
    wrapper.unmount();
  }
});

it('renders localized collapsible groups in order, highlights search hits and remembers manual expansion', async () => {
  paletteOpen.value = true;
  api.get.mockResolvedValue({
    data: { code: 'orders', revision: 1, version: { id: 'v', status: 'draft', graph_json: initial } }
  });
  api.catalog.mockResolvedValue({
    data: {
      groups: [
        { id: 'trigger', kind: 'category', title: '触发器' },
        { id: 'control', kind: 'category', title: '流程控制' },
        { id: 'action', kind: 'category', title: '执行动作' },
        { id: 'workflow', kind: 'capability', title: '工作流', icon: 'mdi:workflow-outline' },
        { id: 'ai', kind: 'capability', title: 'AI 中心', icon: 'mdi:creation-outline' }
      ],
      node_types: [
        { id: 'trigger.manual', title: '手动触发', category: 'trigger', config_schema: { type: 'object' } },
        { id: 'branch', title: '条件分支', category: 'control', config_schema: { type: 'object' } },
        { id: 'http', title: 'HTTP 请求', category: 'action', config_schema: { type: 'object' } }
      ],
      actions: [
        { action_id: 'workflow.list', name: '工作流列表', capability: 'workflow', workflow_candidate: true },
        { action_id: 'ai.chat', name: '模型对话', capability: 'ai', workflow_candidate: true }
      ]
    }
  });
  const mountEditor = () => mount(Editor, { global: { stubs: { ...stubs, NInput: searchInput, VueFlow: flow } } });
  const titles = (wrapper: ReturnType<typeof mountEditor>) =>
    wrapper.findAll('.group-header .group-title').map(el => el.text());
  const openTitles = (wrapper: ReturnType<typeof mountEditor>) =>
    wrapper.findAll('.palette-group.open .group-title').map(el => el.text());
  const wrapper = mountEditor();
  try {
    await flushPromises();
    expect(titles(wrapper)).toEqual(['触发器', '流程控制', '执行动作', 'AI 中心', '工作流']);
    expect(wrapper.findAll('.group-count').map(el => el.text())).toEqual(['1', '1', '1', '1', '1']);
    expect(openTitles(wrapper)).toEqual([]);

    const input = wrapper.get('.palette-search input');
    await input.setValue('手动');
    expect(openTitles(wrapper)).toEqual(['触发器']);
    await wrapper.get('.group-header').trigger('click');
    await input.setValue('');
    expect(openTitles(wrapper)).toEqual([]);

    await wrapper.findAll('.group-header')[1].trigger('click');
    expect(openTitles(wrapper)).toEqual(['流程控制']);

    await input.setValue('分支');
    expect(titles(wrapper)).toEqual(['流程控制']);
    expect(openTitles(wrapper)).toEqual(['流程控制']);
    expect(wrapper.get('.palette-group mark').text()).toBe('分支');

    await wrapper.get('.group-header').trigger('click');
    await input.setValue('没有这个节点');
    expect(wrapper.findAll('.palette-group')).toHaveLength(0);
    expect(wrapper.find('.palette-empty').exists()).toBe(true);

    await input.setValue('');
    expect(titles(wrapper)).toHaveLength(5);
    expect(openTitles(wrapper)).toEqual(['流程控制']);

    await wrapper.findAll('.group-header')[1].trigger('click');
    expect(openTitles(wrapper)).toEqual([]);
    await wrapper.findAll('.group-header')[3].trigger('click');
    expect(openTitles(wrapper)).toEqual(['AI 中心']);
  } finally {
    wrapper.unmount();
  }

  const returned = mountEditor();
  try {
    await flushPromises();
    expect(openTitles(returned)).toEqual(['AI 中心']);
  } finally {
    returned.unmount();
  }
});

it('keeps loaded edges, accepts store revalidation and rejects prospective duplicate connections', async () => {
  const stored: Graph = {
    schema_version: 1,
    nodes: [
      { id: 'start', type: 'trigger.manual', config: {}, position: { x: 0, y: 0 } },
      { id: 'hello', type: 'action', config: { action_id: 'demo.hello' }, position: { x: 200, y: 0 } },
      { id: 'next', type: 'action', config: { action_id: 'demo.hello' }, position: { x: 400, y: 0 } }
    ],
    edges: [{ source: 'start', target: 'hello', source_handle: 'default' }]
  };
  api.get.mockResolvedValue({
    data: {
      code: 'orders',
      name: 'Orders',
      revision: 1,
      version: { id: 'v', status: 'draft', graph_json: stored }
    }
  });
  api.catalog.mockResolvedValue({
    data: {
      actions: [],
      node_types: ['trigger.manual', 'action'].map(id => ({
        id,
        title: id,
        category: 'test',
        config_schema: { type: 'object' }
      }))
    }
  });
  const canvasStub = defineComponent({
    props: ['nodes', 'edges', 'isValidConnection'],
    emits: ['update:nodes', 'update:edges', 'connect'],
    setup: () => () => h('div')
  });
  const wrapper = mount(Editor, { global: { stubs: { ...stubs, VueFlow: canvasStub } } });
  try {
    await flushPromises();
    const canvas = wrapper.getComponent(canvasStub);
    expect(canvas.props('edges')).toMatchObject([{ id: 'edge-0', source: 'start', target: 'hello' }]);
    const isValid = canvas.props('isValidConnection') as (edge: unknown) => boolean;
    expect(
      isValid({ id: 'edge-0', source: 'start', target: 'hello', sourceHandle: 'default', targetHandle: null })
    ).toBe(true);
    expect(isValid({ source: 'start', target: 'hello', sourceHandle: 'default', targetHandle: null })).toBe(false);
    canvas.vm.$emit('connect', { source: 'hello', target: 'next', sourceHandle: 'default', targetHandle: null });
    await nextTick();
    expect(canvas.props('edges')).toHaveLength(2);
    canvas.vm.$emit('connect', { source: 'hello', target: 'next', sourceHandle: 'default', targetHandle: null });
    await nextTick();
    expect(canvas.props('edges')).toHaveLength(2);
  } finally {
    wrapper.unmount();
  }
});

it('starts a disabled unpublished draft only after showing the real-execution warning', async () => {
  const graph: Graph = {
    schema_version: 1,
    nodes: [{ id: 'start', type: 'trigger.manual', config: {}, position: { x: 0, y: 0 } }],
    edges: []
  };
  api.get.mockResolvedValue({
    data: {
      code: 'orders',
      name: 'Orders',
      revision: 7,
      enabled: false,
      published_version_id: null,
      version: { id: 'v', status: 'draft', graph_json: graph }
    }
  });
  api.catalog.mockResolvedValue({
    data: {
      actions: [],
      node_types: [{ id: 'trigger.manual', title: 'Start', category: 'trigger', config_schema: { type: 'object' } }]
    }
  });
  api.draftRun.mockResolvedValue({
    data: { id: 'run', version_id: 'v', trigger_source: 'draft_debug', status: 'queued', graph_snapshot: graph }
  });
  const wrapper = mount(Editor, {
    global: {
      stubs: {
        ...stubs,
        VueFlow: flow,
        NButton: { template: '<button><slot /></button>' },
        NModal: { props: ['show'], template: '<section v-if="show"><slot /><slot name="footer" /></section>' },
        RunInput: { template: '<div />' }
      }
    }
  });
  try {
    await flushPromises();
    const button = wrapper.get('[data-testid="draft-run"]');
    expect(button.attributes('disabled')).toBeUndefined();
    expect(wrapper.find('[data-testid="confirm-draft-run"]').exists()).toBe(false);
    await button.trigger('click');
    expect(wrapper.text()).toContain('workflow.draftRunWarning');
    expect(api.draftRun).not.toHaveBeenCalled();
    await wrapper.get('[data-testid="confirm-draft-run"]').trigger('click');
    await flushPromises();
    expect(api.draftRun).toHaveBeenCalledWith('orders', 7, {}, expect.any(String));
    expect(api.publish).not.toHaveBeenCalled();
    expect(wrapper.text()).toContain('workflow.draftRunPill');
  } finally {
    wrapper.unmount();
  }
});

it('disables invalid draft execution and hides the editor-only entry without update permission', async () => {
  api.get.mockResolvedValue({
    data: { code: 'orders', name: 'Orders', revision: 1, version: { id: 'v', status: 'draft', graph_json: initial } }
  });
  api.catalog.mockResolvedValue({ data: { actions: [], node_types: [{ id: 'trigger.manual', config_schema: {} }] } });
  const options = {
    global: { stubs: { ...stubs, VueFlow: flow, NButton: { template: '<button><slot /></button>' }, NModal: true } }
  };
  const invalid = mount(Editor, options);
  try {
    await flushPromises();
    expect(invalid.get('[data-testid="draft-run"]').attributes('disabled')).toBeDefined();
  } finally {
    invalid.unmount();
  }
  api.denied = ['workflow.update'];
  const readonly = mount(Editor, options);
  try {
    await flushPromises();
    expect(readonly.find('[data-testid="draft-run"]').exists()).toBe(false);
  } finally {
    readonly.unmount();
  }
});

it('duplicates the selected node without edges, warns on deleting a binding source and restores it in one undo', async () => {
  const { graph, catalog } = candidateFixture();
  graph.edges.push({ source: 'n0', target: 'n1' });
  graph.nodes[1].config.mapping = { name: '$nodes/n0/name' };
  api.get.mockResolvedValue({ data: { code: 'orders', revision: 1, version: { status: 'draft', graph_json: graph } } });
  api.catalog.mockResolvedValue({ data: catalog });
  const canvasStub = defineComponent({
    props: ['nodes', 'edges'],
    setup: (props, ctx) => () =>
      h(
        'div',
        (props.nodes as CanvasNode[]).map(n => ctx.slots['node-workflow']?.(n))
      )
  });
  const warning = vi.fn();
  vi.stubGlobal('$message', { warning });
  const wrapper = mount(Editor, {
    global: {
      stubs: {
        ...stubs,
        Handle: true,
        VueFlow: canvasStub,
        NButton: { template: '<button><slot /></button>' },
        NodeCardFields: true
      }
    }
  });
  try {
    await flushPromises();
    const canvas = wrapper.getComponent(canvasStub);
    const remove = vi.fn(({ nodes: [{ id }] }: { nodes: { id: string }[] }) => {
      canvas.vm.$emit(
        'update:nodes',
        canvas.props('nodes').filter((n: CanvasNode) => n.id !== id)
      );
      canvas.vm.$emit(
        'update:edges',
        canvas.props('edges').filter((e: { source: string; target: string }) => e.source !== id && e.target !== id)
      );
    });
    canvas.vm.$emit('init', { deleteElements: remove });
    await wrapper.get('article[data-bind-node="n1"]').trigger('contextmenu');
    await wrapper.get('main').trigger('keydown', { key: 'd', metaKey: true });
    const selection = canvas.props('nodes').filter((n: CanvasNode) => n.selected);
    expect(selection).toHaveLength(1);
    expect(selection[0].data).toMatchObject({
      name: '更新智能体workflow.copySuffix',
      config: { mapping: {}, arguments: { name: '原值' } }
    });
    expect(canvas.props('edges')).toHaveLength(1);
    await wrapper.get('article[data-bind-node="n0"]').trigger('contextmenu');
    await wrapper.get('article[data-bind-node="n0"] button.remove').trigger('click');
    expect(remove).toHaveBeenCalledWith({ nodes: [{ id: 'n0' }] });
    expect(warning).toHaveBeenCalledWith('workflow.bindingEdgeRemoved');
    expect(canvas.props('edges')).toHaveLength(0);
    await wrapper
      .findAll('.tools button')
      .find(button => button.text() === 'workflow.undo')!
      .trigger('click');
    expect(canvas.props('nodes').map((n: CanvasNode) => n.id)).toContain('n0');
    expect(canvas.props('edges')).toMatchObject([{ source: 'n0', target: 'n1' }]);
  } finally {
    wrapper.unmount();
    vi.unstubAllGlobals();
  }
});

it('saves inspector text on a legacy graph and reloads it on the node card', async () => {
  vi.useFakeTimers();
  const { catalog, graph } = candidateFixture();
  api.get.mockResolvedValue({
    data: { code: 'orders', revision: 1, version: { id: 'v', status: 'draft', graph_json: graph } }
  });
  api.catalog.mockResolvedValue({ data: catalog });
  const canvasStub = defineComponent({
    props: ['nodes'],
    setup: (props, ctx) => () =>
      h(
        'div',
        (props.nodes as CanvasNode[]).map(n => ctx.slots['node-workflow']?.(n))
      )
  });
  const options = {
    global: {
      stubs: {
        ...stubs,
        VueFlow: canvasStub,
        Handle: true,
        NInput: searchInput,
        SchemaForm: true,
        NodeCardFields: true,
        NodeInspector: true,
        NDrawerContent: { template: '<section><header><slot name="header" /></header><slot /></section>' },
        NodeMetaEditor: {
          props: ['nodeId', 'name', 'description', 'fallback'],
          emits: ['update:name', 'update:description'],
          template:
            '<div class="meta-stub"><input class="meta-name" :value="name" @input="$emit(\'update:name\', $event.target.value)" /><input class="meta-description" :value="description" @input="$emit(\'update:description\', $event.target.value)" /></div>'
        }
      }
    }
  };
  let wrapper = mount(Editor, options);
  try {
    await flushPromises();
    const card = wrapper.get('article[data-bind-node="n1"]');
    expect(card.get('.node-title').text()).toBe('更新智能体');
    expect(card.find('.description').exists()).toBe(false);
    expect(card.text()).not.toContain('ai.agent_update');
    wrapper.getComponent(canvasStub).vm.$emit('node-double-click', { node: { id: 'n1' } });
    await nextTick();
    await wrapper.get('.meta-name').setValue('审批');
    await wrapper.get('.meta-description').setValue('提交经理审批');
    await vi.advanceTimersByTimeAsync(700);
    expect(api.update).toHaveBeenCalledWith('orders', 1, {
      graph_json: expect.objectContaining({
        nodes: expect.arrayContaining([
          expect.objectContaining({ id: 'n1', name: '审批', description: '提交经理审批' })
        ])
      })
    });
    const saved = vi.mocked(api.update).mock.lastCall as unknown as [string, number, { graph_json: Graph }];
    wrapper.unmount();
    api.get.mockResolvedValue({
      data: { code: 'orders', revision: 2, version: { id: 'v', status: 'draft', graph_json: saved[2].graph_json } }
    });
    wrapper = mount(Editor, options);
    await flushPromises();
    const restored = wrapper.get('article[data-bind-node="n1"]');
    expect(restored.get('.node-title').text()).toBe('审批');
    expect(restored.get('.description').text()).toBe('提交经理审批');
  } finally {
    wrapper.unmount();
  }
});

it('keeps the drawer pure config, opens the history inspector from the panel and routes debug to the panel input', async () => {
  const graph: Graph = {
    schema_version: 1,
    nodes: [{ id: 'start', type: 'trigger.manual', config: {}, position: { x: 0, y: 0 } }],
    edges: []
  };
  api.get.mockResolvedValue({
    data: { code: 'orders', name: 'Orders', revision: 1, version: { id: 'v', status: 'draft', graph_json: graph } }
  });
  api.catalog.mockResolvedValue({
    data: {
      actions: [],
      node_types: [{ id: 'trigger.manual', title: 'Start', category: 'trigger', config_schema: { type: 'object' } }]
    }
  });
  const canvas = defineComponent({
    name: 'InspectorCanvas',
    props: ['nodes'],
    setup: (props, ctx) => () =>
      h(
        'div',
        (props.nodes as CanvasNode[]).map(n => ctx.slots['node-workflow']?.({ ...n, selected: true }))
      )
  });
  const wrapper = mount(Editor, {
    global: {
      stubs: {
        ...stubs,
        VueFlow: canvas,
        Handle: true,
        CodeTag: true,
        NModal: { props: ['show'], template: '<section v-if="show" class="modal"><slot /></section>' },
        NodeInspector: {
          props: ['nodeId', 'debugDisabled'],
          emits: ['debug'],
          template:
            '<div class="inspector-stub"><button class="inspector-debug" @click="$emit(\'debug\')">debug</button></div>'
        },
        NodeResultPanel: {
          props: ['nodeId', 'expanded', 'input'],
          emits: ['toggle', 'inspect'],
          template:
            '<div class="result-stub" :data-input="input" :data-expanded="expanded"><button class="panel-history" @click="$emit(\'inspect\')">history</button><button class="panel-toggle" @click="$emit(\'toggle\')">toggle</button></div>'
        },
        AttachmentPreview: true
      }
    }
  });
  try {
    await flushPromises();
    expect(wrapper.find('.inspector-stub').exists()).toBe(false);
    await wrapper.get('.inspect').trigger('click');
    expect(wrapper.find('.inspector-stub').exists()).toBe(false);
    expect(wrapper.find('.node-debug-form').exists()).toBe(false);
    await wrapper.get('.panel-history').trigger('click');
    expect(wrapper.find('.inspector-stub').exists()).toBe(true);
    await wrapper.get('.inspector-debug').trigger('click');
    expect(wrapper.find('.inspector-stub').exists()).toBe(false);
    expect(wrapper.get('.result-stub').attributes('data-input')).toBe('true');
    expect(wrapper.get('.result-stub').attributes('data-expanded')).toBe('true');
    await wrapper.get('.panel-toggle').trigger('click');
    expect(wrapper.get('.result-stub').attributes('data-input')).toBe('false');
    expect(wrapper.get('.result-stub').attributes('data-expanded')).toBe('false');
  } finally {
    wrapper.unmount();
  }
});

it('shows custom names with a type badge in the drawer header and routes description edits to the meta popover', async () => {
  const openDescription = vi.fn();
  const graph: Graph = {
    schema_version: 1,
    nodes: [
      { id: 'start', type: 'trigger.manual', config: {}, position: { x: 0, y: 0 } },
      {
        id: 'n2',
        type: 'trigger.manual',
        config: {},
        position: { x: 300, y: 0 },
        name: '接单节点',
        description: '接收订单并校验'
      }
    ],
    edges: []
  };
  api.get.mockResolvedValue({
    data: { code: 'orders', name: 'Orders', revision: 1, version: { id: 'v', status: 'draft', graph_json: graph } }
  });
  api.catalog.mockResolvedValue({
    data: {
      actions: [],
      node_types: [{ id: 'trigger.manual', title: 'Start', category: 'trigger', config_schema: { type: 'object' } }]
    }
  });
  const canvas = defineComponent({
    name: 'MetaCanvas',
    props: ['nodes'],
    setup: (props, ctx) => () =>
      h(
        'div',
        (props.nodes as CanvasNode[]).map(n => ctx.slots['node-workflow']?.({ ...n, selected: true }))
      )
  });
  const metaStub = defineComponent({
    props: ['nodeId', 'name', 'description', 'fallback'],
    setup(_, { expose }) {
      expose({ openDescription });
      return () => h('button', { class: 'meta-stub' });
    }
  });
  const drawerStubs = {
    ...stubs,
    VueFlow: canvas,
    Handle: true,
    CodeTag: true,
    NodeResultPanel: true,
    AttachmentPreview: true,
    NDrawerContent: { template: '<section><header><slot name="header" /></header><slot /></section>' },
    NodeMetaEditor: metaStub
  };
  const wrapper = mount(Editor, { global: { stubs: drawerStubs } });
  try {
    await flushPromises();
    const cards = wrapper.findAllComponents({ name: 'WorkflowNode' });
    await cards[0].find('.inspect').trigger('click');
    expect(wrapper.get('.drawer-title-text').text()).toBe('Start');
    expect(wrapper.get('.drawer-type-badge').text()).toBe('Start');
    expect(wrapper.find('.drawer-description').exists()).toBe(false);
    expect(wrapper.find('.meta-stub').exists()).toBe(true);
    await cards[1].find('.inspect').trigger('click');
    expect(wrapper.get('.drawer-title-text').text()).toBe('接单节点');
    expect(wrapper.get('.drawer-type-badge').text()).toBe('Start');
    expect(wrapper.get('.drawer-description').text()).toBe('接收订单并校验');
    cards[1].vm.$emit('edit-description');
    await nextTick();
    expect(openDescription).toHaveBeenCalledTimes(1);
  } finally {
    wrapper.unmount();
  }
  api.denied.push('workflow.update');
  const readonly = mount(Editor, { global: { stubs: drawerStubs } });
  try {
    await flushPromises();
    await readonly.findAllComponents({ name: 'WorkflowNode' })[0].find('.inspect').trigger('click');
    expect(readonly.get('.drawer-title-text').text()).toBe('Start');
    expect(readonly.find('.meta-stub').exists()).toBe(false);
  } finally {
    readonly.unmount();
  }
});

it('expands failed node panels by default, collapses on success and keeps a single expanded panel', async () => {
  const graph: Graph = {
    schema_version: 1,
    nodes: [
      { id: 'n1', type: 'trigger.manual', config: {}, position: { x: 0, y: 0 } },
      { id: 'n2', type: 'action', config: {}, position: { x: 300, y: 0 } }
    ],
    edges: [{ source: 'n1', target: 'n2' }]
  };
  api.get.mockResolvedValue({
    data: {
      code: 'orders',
      name: 'Orders',
      revision: 1,
      version: { id: 'v', number: 1, status: 'draft', graph_json: graph }
    }
  });
  api.catalog.mockResolvedValue({
    data: {
      actions: [],
      node_types: [
        { id: 'trigger.manual', title: 'Start', category: 'trigger', config_schema: {}, output_schema: {} },
        { id: 'action', title: 'Action', category: 'action', config_schema: {}, output_schema: {} }
      ]
    }
  });
  const canvas = defineComponent({
    name: 'PanelCanvas',
    props: ['nodes'],
    setup: (props, ctx) => () =>
      h(
        'div',
        (props.nodes as CanvasNode[]).map(n => ctx.slots['node-workflow']?.({ ...n, selected: false }))
      )
  });
  const runPanel = defineComponent({
    name: 'RunPanel',
    props: ['detail', 'catalog', 'started', 'active'],
    emits: ['snapshot'],
    setup: () => () => h('div')
  });
  const wrapper = mount(Editor, {
    global: {
      stubs: {
        ...stubs,
        VueFlow: canvas,
        Handle: true,
        RunPanel: runPanel,
        NodeResultPanel: {
          props: ['nodeId', 'expanded', 'input'],
          emits: ['toggle'],
          template:
            '<div class="result-stub" :data-node="nodeId" :data-expanded="expanded"><button class="panel-toggle" @click="$emit(\'toggle\')">toggle</button></div>'
        }
      }
    }
  });
  const run = {
    id: 'r1',
    version_id: 'v',
    trigger_source: 'draft_debug',
    status: 'running',
    started_at: '2026-12-12T00:00:00Z',
    input_json: {},
    output_json: null
  };
  const row = (id: string, status: string) => ({
    id: 'nr-' + id,
    node_id: id,
    status,
    started_at: '2026-12-12T00:00:00Z',
    finished_at: '2026-12-12T00:00:01Z',
    input_json: {},
    output_json: {}
  });
  const expandedOf = (id: string) => wrapper.get(`.result-stub[data-node="${id}"]`).attributes('data-expanded');
  try {
    await flushPromises();
    const panel = wrapper.getComponent(runPanel);
    panel.vm.$emit('snapshot', 'v', { n1: row('n1', 'succeeded'), n2: row('n2', 'failed') }, undefined, {
      ...run,
      status: 'failed'
    });
    await flushPromises();
    expect(expandedOf('n2')).toBe('true');
    expect(expandedOf('n1')).toBe('false');
    await wrapper.get('.result-stub[data-node="n1"] .panel-toggle').trigger('click');
    expect(expandedOf('n1')).toBe('true');
    expect(expandedOf('n2')).toBe('false');
    panel.vm.$emit('snapshot', 'v', { n1: row('n1', 'succeeded'), n2: row('n2', 'running') }, undefined, run);
    await flushPromises();
    panel.vm.$emit('snapshot', 'v', { n1: row('n1', 'succeeded'), n2: row('n2', 'succeeded') }, undefined, {
      ...run,
      status: 'succeeded'
    });
    await flushPromises();
    expect(expandedOf('n2')).toBe('false');
    expect(expandedOf('n1')).toBe('true');
  } finally {
    wrapper.unmount();
  }
});

it('hides identity fields in the drawer and keeps identity plus mapping config when saving', async () => {
  vi.useFakeTimers();
  const bound: Graph = {
    schema_version: 1,
    nodes: [
      { id: 'start', type: 'trigger.manual', config: {}, position: { x: 0, y: 0 } },
      {
        id: 'echo',
        type: 'action',
        config: { action_id: 'demo.echo', arguments: { text: '原值' }, mapping: { text: '$input/msg' } },
        position: { x: 200, y: 0 }
      }
    ],
    edges: [{ source: 'start', target: 'echo' }]
  };
  api.get.mockResolvedValue({
    data: { code: 'orders', revision: 1, version: { id: 'v', status: 'draft', graph_json: bound } }
  });
  api.catalog.mockResolvedValue({
    data: {
      actions: [
        {
          action_id: 'demo.echo',
          name: '回声',
          capability: 'demo',
          workflow_candidate: true,
          input_schema: { type: 'object', properties: { text: { type: 'string', title: '文本' } } },
          output_schema: { type: 'object' }
        }
      ],
      node_types: [
        {
          id: 'trigger.manual',
          title: '开始',
          category: 'trigger',
          config_schema: { type: 'object' },
          output_schema: { type: 'object', properties: { msg: { type: 'string' } } }
        },
        {
          id: 'action',
          title: '执行动作',
          category: 'action',
          config_schema: {
            type: 'object',
            required: ['action_id'],
            properties: { action_id: { type: 'string' }, arguments: { type: 'object' }, mapping: { type: 'object' } }
          },
          output_schema: { type: 'object' }
        }
      ]
    }
  });
  const canvas = defineComponent({
    name: 'IdentityCanvas',
    props: ['nodes'],
    emits: ['node-double-click'],
    setup: (_, ctx) => () =>
      h('button', { class: 'select-echo', onClick: () => ctx.emit('node-double-click', { node: { id: 'echo' } }) })
  });
  const wrapper = mount(Editor, { global: { stubs: { ...stubs, VueFlow: canvas } } });
  try {
    await flushPromises();
    await wrapper.get('.select-echo').trigger('click');
    await nextTick();
    const forms = wrapper.findAllComponents({ name: 'SchemaForm' });
    const configForm = forms.find(item => Object.hasOwn(item.props('value') as object, 'action_id'))!;
    expect(Object.keys(configForm.props('schema').properties ?? {})).toEqual([]);
    expect(forms.at(-1)!.props('mapping')).toEqual({ text: '$input/msg' });
    forms.at(-1)!.vm.$emit('change', { text: '新值' });
    await nextTick();
    const config = wrapper
      .getComponent(canvas)
      .props('nodes')
      .find((n: CanvasNode) => n.id === 'echo').data.config;
    expect(config).toEqual({ action_id: 'demo.echo', arguments: { text: '新值' }, mapping: { text: '$input/msg' } });
    await vi.advanceTimersByTimeAsync(700);
    expect(api.update).toHaveBeenLastCalledWith('orders', 1, {
      graph_json: {
        schema_version: 1,
        edges: [{ source: 'start', target: 'echo' }],
        nodes: [
          { id: 'start', type: 'trigger.manual', config: {}, position: { x: 0, y: 0 } },
          {
            id: 'echo',
            type: 'action',
            config: { action_id: 'demo.echo', arguments: { text: '新值' }, mapping: { text: '$input/msg' } },
            position: { x: 200, y: 0 }
          }
        ]
      }
    });
  } finally {
    wrapper.unmount();
  }
});

it('keeps the palette collapsed by default, expands it as an overlay inside the canvas and remembers the session state', async () => {
  api.get.mockResolvedValue({
    data: { code: 'orders', revision: 1, version: { id: 'v', status: 'draft', graph_json: initial } }
  });
  api.catalog.mockResolvedValue({
    data: {
      actions: [],
      node_types: [{ id: 'trigger.manual', title: 'Start', category: 'trigger', config_schema: { type: 'object' } }]
    }
  });
  const mountEditor = () => mount(Editor, { global: { stubs: { ...stubs, VueFlow: flow } } });
  const wrapper = mountEditor();
  try {
    await flushPromises();
    expect(wrapper.find('.palette').exists()).toBe(false);
    const rail = wrapper.get('.canvas [data-testid="palette-expand"]');
    expect(rail.attributes('title')).toBe('workflow.paletteExpand');
    expect(rail.attributes('aria-label')).toBe('workflow.paletteExpand');
    expect(rail.getComponent({ name: 'Icon' }).props('icon')).toBe('mdi:chevron-double-down');
    await wrapper.get('[data-testid="palette-expand"]').trigger('click');
    const canvas = wrapper.get('.canvas');
    expect(canvas.find('[data-testid="palette-panel"]').exists()).toBe(true);
    expect(canvas.find('.palette-search').exists()).toBe(true);
    expect(wrapper.find('[data-testid="palette-expand"]').exists()).toBe(false);
    const collapse = wrapper.get('[data-testid="palette-collapse"]');
    expect(collapse.attributes('title')).toBe('workflow.paletteCollapse');
    expect(collapse.attributes('aria-label')).toBe('workflow.paletteCollapse');
    expect(collapse.getComponent({ name: 'Icon' }).props('icon')).toBe('mdi:chevron-double-up');
    await wrapper.get('[data-testid="palette-collapse"]').trigger('click');
    expect(wrapper.find('.palette').exists()).toBe(false);
    await wrapper.get('[data-testid="palette-expand"]').trigger('click');
    wrapper.get('.canvas [data-testid="palette-panel"]');
  } finally {
    wrapper.unmount();
  }
  const returned = mountEditor();
  try {
    await flushPromises();
    returned.get('.canvas [data-testid="palette-panel"]');
  } finally {
    returned.unmount();
  }
});

it('switches panes from the header segment and jumps to run history from the draft run pill', async () => {
  const graph: Graph = {
    schema_version: 1,
    nodes: [{ id: 'start', type: 'trigger.manual', config: {}, position: { x: 0, y: 0 } }],
    edges: []
  };
  api.get.mockResolvedValue({
    data: {
      code: 'orders',
      name: 'Orders',
      revision: 7,
      enabled: false,
      published_version_id: null,
      version: { id: 'v', status: 'draft', graph_json: graph }
    }
  });
  api.catalog.mockResolvedValue({
    data: {
      actions: [],
      node_types: [{ id: 'trigger.manual', title: 'Start', category: 'trigger', config_schema: { type: 'object' } }]
    }
  });
  api.draftRun.mockResolvedValue({
    data: { id: 'run', version_id: 'v', trigger_source: 'draft_debug', status: 'queued', graph_snapshot: graph }
  });
  const wrapper = mount(Editor, {
    global: {
      stubs: {
        ...stubs,
        VueFlow: flow,
        NButton: { template: '<button><slot /></button>' },
        NModal: { props: ['show'], template: '<section v-if="show"><slot /><slot name="footer" /></section>' },
        RunInput: { template: '<div />' }
      }
    }
  });
  try {
    await flushPromises();
    expect(wrapper.get('[data-testid="tab-canvas"]').attributes('aria-selected')).toBe('true');
    const hidden = (selector: string) => wrapper.get(selector).attributes('style')?.includes('display: none') ?? false;
    expect(hidden('.canvas')).toBe(false);
    expect(hidden('.runs-pane')).toBe(true);
    await wrapper.get('[data-testid="tab-runs"]').trigger('click');
    expect(hidden('.canvas')).toBe(true);
    expect(hidden('.runs-pane')).toBe(false);
    await wrapper.get('[data-testid="tab-canvas"]').trigger('click');
    expect(hidden('.canvas')).toBe(false);
    await wrapper.get('[data-testid="draft-run"]').trigger('click');
    await wrapper.get('[data-testid="confirm-draft-run"]').trigger('click');
    await flushPromises();
    const pill = wrapper.get('[data-testid="draft-run-pill"]');
    expect(pill.text()).toContain('workflow.draftRunPill');
    await pill.trigger('click');
    expect(hidden('.runs-pane')).toBe(false);
    expect(wrapper.find('[data-testid="draft-run-pill"]').exists()).toBe(false);
  } finally {
    wrapper.unmount();
  }
});

it('shows validation issues as a dismissible canvas overlay instead of a stacked alert row', async () => {
  const graph: Graph = {
    schema_version: 1,
    nodes: [{ id: 'done', type: 'end', config: {}, position: { x: 0, y: 0 } }],
    edges: []
  };
  api.get.mockResolvedValue({
    data: { code: 'orders', revision: 1, version: { id: 'v', status: 'draft', graph_json: graph } }
  });
  api.catalog.mockResolvedValue({
    data: { actions: [], node_types: [{ id: 'end', title: 'End', category: 'control', config_schema: {} }] }
  });
  const wrapper = mount(Editor, { global: { stubs: { ...stubs, VueFlow: flow } } });
  try {
    await flushPromises();
    const alert = wrapper.get('.canvas [data-testid="canvas-alert"]');
    expect(alert.text()).toContain('workflow.endIncoming');
    await wrapper.get('.alert-close').trigger('click');
    expect(wrapper.find('[data-testid="canvas-alert"]').exists()).toBe(false);
  } finally {
    wrapper.unmount();
  }
});

const edgeStored: Graph = {
  schema_version: 1,
  nodes: [
    { id: 'start', type: 'trigger.manual', config: {}, position: { x: 0, y: 0 } },
    {
      id: 'hello',
      type: 'action',
      config: { action_id: 'demo.hello', mapping: { text: '$nodes/start/data' } },
      position: { x: 200, y: 0 }
    },
    { id: 'next', type: 'action', config: { action_id: 'demo.hello' }, position: { x: 400, y: 0 } }
  ],
  edges: [
    { source: 'start', target: 'hello', source_handle: 'default' },
    { source: 'hello', target: 'next', source_handle: 'default' }
  ]
};
const edgeCanvas = defineComponent({
  name: 'EdgeCanvas',
  props: ['nodes', 'edges', 'deleteKeyCode'],
  emits: ['update:nodes', 'update:edges'],
  setup: (props, ctx) => () =>
    h(
      'div',
      (props.edges as Array<{ id: string }>).map(edge =>
        h(
          'div',
          { class: 'edge-slot', 'data-edge-id': edge.id },
          ctx.slots['edge-default']?.({
            ...edge,
            sourceX: 0,
            sourceY: 0,
            targetX: 100,
            targetY: 40,
            sourcePosition: 'right',
            targetPosition: 'left',
            selected: true
          })
        )
      )
    )
});
const edgeStubs = {
  ...stubs,
  VueFlow: edgeCanvas,
  BaseEdge: { props: ['id', 'path'], template: '<path :id="id" :d="path" />' },
  EdgeLabelRenderer: { template: '<div><slot /></div>' }
};
function mockEdgeDraft() {
  api.get.mockResolvedValue({
    data: {
      code: 'orders',
      name: 'Orders',
      revision: 1,
      version: { id: 'v', status: 'draft', graph_json: structuredClone(edgeStored) }
    }
  });
  api.catalog.mockResolvedValue({
    data: {
      actions: [],
      node_types: ['trigger.manual', 'action'].map(id => ({
        id,
        title: id,
        category: 'test',
        config_schema: { type: 'object' }
      }))
    }
  });
}

it('deletes edges from the midpoint button and warns only for broken bindings', async () => {
  mockEdgeDraft();
  const warning = vi.fn();
  window.$message = { warning } as unknown as typeof window.$message;
  const wrapper = mount(Editor, { global: { stubs: edgeStubs } });
  try {
    await flushPromises();
    const canvas = wrapper.getComponent(edgeCanvas);
    expect(canvas.props('deleteKeyCode')).toEqual(['Delete', 'Backspace']);
    expect(wrapper.findAll('.edge-remove')).toHaveLength(2);
    await wrapper.get('[data-edge-id="edge-1"] .edge-remove').trigger('click');
    expect(canvas.props('edges')).toMatchObject([{ id: 'edge-0' }]);
    expect(warning).not.toHaveBeenCalled();
    await wrapper.get('[data-edge-id="edge-0"] .edge-remove').trigger('click');
    expect(canvas.props('edges')).toHaveLength(0);
    expect(warning).toHaveBeenCalledWith('workflow.bindingEdgeRemoved');
  } finally {
    wrapper.unmount();
    window.$message = undefined;
  }
});

it('keeps edge deletion disabled in read-only mode', async () => {
  mockEdgeDraft();
  api.denied = ['workflow.update'];
  const wrapper = mount(Editor, { global: { stubs: edgeStubs } });
  try {
    await flushPromises();
    const canvas = wrapper.getComponent(edgeCanvas);
    expect(canvas.props('deleteKeyCode')).toBeNull();
    expect(wrapper.findAll('.edge-remove')).toHaveLength(0);
    await wrapper.get('.edge-slot g').trigger('pointerenter');
    expect(wrapper.findAll('.edge-remove')).toHaveLength(0);
  } finally {
    wrapper.unmount();
  }
});

it('shows run glance, follows the running node, pauses on user moves and jumps to history on failure', async () => {
  const graph: Graph = {
    schema_version: 1,
    nodes: [
      { id: 'n1', type: 'trigger.manual', config: {}, position: { x: 0, y: 0 } },
      { id: 'n2', type: 'action', config: {}, position: { x: 1000, y: 500 } }
    ],
    edges: [{ source: 'n1', target: 'n2' }]
  };
  api.get.mockResolvedValue({
    data: {
      code: 'orders',
      name: 'Orders',
      description: '',
      enabled: true,
      revision: 1,
      published_version_id: null,
      version: { id: 'v', number: 1, status: 'draft', graph_json: graph }
    }
  });
  api.catalog.mockResolvedValue({
    data: {
      actions: [],
      node_types: [
        { id: 'trigger.manual', title: 'Start', category: 'trigger', config_schema: {}, output_schema: {} },
        { id: 'action', title: 'Action', category: 'action', config_schema: {}, output_schema: {} }
      ]
    }
  });
  const setCenter = vi.fn();
  const fakeFlow = { viewport: { value: { x: 0, y: 0, zoom: 1 } }, setCenter };
  const canvas = defineComponent({
    name: 'FollowCanvas',
    props: ['nodes', 'edges'],
    emits: ['init', 'moveStart'],
    setup: () => () => h('div')
  });
  const runPanel = defineComponent({
    name: 'RunPanel',
    props: ['detail', 'catalog', 'started', 'active'],
    emits: ['snapshot'],
    setup: () => () => h('div')
  });
  const message = { error: vi.fn(), success: vi.fn(), warning: vi.fn() };
  window.$message = message as unknown as typeof window.$message;
  const runningRun = {
    id: 'r1',
    version_id: 'v',
    trigger_source: 'draft_debug',
    status: 'running',
    started_at: '2026-12-12T00:00:00Z',
    input_json: {},
    output_json: null
  };
  const failedRun = {
    ...runningRun,
    id: 'r2',
    status: 'failed',
    finished_at: '2026-12-12T00:00:03Z',
    error: 'boom'
  };
  const records = {
    n1: {
      id: 'nr1',
      node_id: 'n1',
      status: 'succeeded',
      started_at: '2026-12-12T00:00:00Z',
      finished_at: '2026-12-12T00:00:01Z',
      input_json: {},
      output_json: {}
    },
    n2: {
      id: 'nr2',
      node_id: 'n2',
      status: 'running',
      started_at: '2026-12-12T00:00:01Z',
      input_json: {},
      output_json: null
    }
  };
  const wrapper = mount(Editor, {
    global: {
      stubs: {
        ...stubs,
        VueFlow: canvas,
        RunPanel: runPanel,
        NButton: { template: '<button><slot /></button>' }
      }
    }
  });
  try {
    await flushPromises();
    const follow = () => wrapper.get('[data-testid="follow-run"]');
    expect(follow().text()).toBe('workflow.followRun');
    const panel = wrapper.getComponent(runPanel);
    wrapper.getComponent(canvas).vm.$emit('init', fakeFlow);
    panel.vm.$emit('snapshot', 'v', records, undefined, runningRun);
    await flushPromises();
    expect(wrapper.text()).toContain('workflow.runningProgress');
    expect(setCenter).toHaveBeenCalledWith(1100, 540, { duration: 300, zoom: 1 });
    wrapper.getComponent(canvas).vm.$emit('moveStart', { event: new MouseEvent('mousedown'), viewport: {} });
    await nextTick();
    expect(follow().text()).toBe('workflow.followRunPaused');
    setCenter.mockClear();
    panel.vm.$emit('snapshot', 'v', { ...records }, undefined, runningRun);
    await flushPromises();
    expect(setCenter).not.toHaveBeenCalled();
    await follow().trigger('click');
    expect(follow().text()).toBe('workflow.followRun');
    wrapper.getComponent(canvas).vm.$emit('moveStart', { event: null, viewport: {} });
    await nextTick();
    expect(follow().text()).toBe('workflow.followRun');
    await follow().trigger('click');
    expect(follow().text()).toBe('workflow.followRunPaused');
    panel.vm.$emit('snapshot', 'v', {}, undefined, { ...runningRun, id: 'r2', status: 'queued' });
    await flushPromises();
    expect(follow().text()).toBe('workflow.followRun');
    panel.vm.$emit('snapshot', 'v', { ...records, n2: { ...records.n2, status: 'failed' } }, undefined, failedRun);
    await flushPromises();
    expect(wrapper.get('[data-testid="run-glance-pill"]').text()).toContain('workflow.statusFailed');
    expect(message.error).toHaveBeenCalledTimes(1);
    const toast = message.error.mock.calls[0][1].render();
    toast.props.onClick();
    await nextTick();
    expect(wrapper.getComponent(runPanel).props('active')).toBe(true);
    expect(wrapper.getComponent(runPanel).props('started')).toMatchObject({ id: 'r2' });
    await wrapper.get('[data-testid="run-glance-pill"]').trigger('click');
    expect(wrapper.getComponent(runPanel).props('started')).toMatchObject({ id: 'r2' });
  } finally {
    wrapper.unmount();
    window.$message = undefined as unknown as typeof window.$message;
  }
});

it('projects body children, focuses the existing canvas, scopes the palette and reparents a dragged node', async () => {
  const { catalog, example, child } = await import('./iteration-fixture');
  const graph = example();
  graph.nodes.push(child('new-step', 'action'));
  api.get.mockResolvedValue({
    data: { code: 'orders', revision: 1, version: { id: 'v', status: 'draft', graph_json: graph } }
  });
  api.catalog.mockResolvedValue({ data: catalog });
  paletteOpen.value = true;
  const wrapper = mount(Editor, { global: { stubs: { ...stubs, VueFlow: flow } } });
  try {
    await flushPromises();
    const canvas = wrapper.getComponent(flow);
    const children = () => (canvas.props('nodes') as CanvasNode[]).filter(n => n.parentId === 'loop');
    expect(children()[0]).toMatchObject({ extent: 'parent', data: { localId: 'detail' } });
    expect(wrapper.find('[data-entry-id="iteration.break"]').exists()).toBe(false);
    const fitView = vi.fn();
    canvas.vm.$emit('init', { fitView, screenToFlowPosition: (point: unknown) => point });
    canvas.vm.$emit('node-double-click', { node: { id: 'loop' } });
    await nextTick();
    expect(fitView).toHaveBeenCalledWith(expect.objectContaining({ nodes: children() }));
    expect(wrapper.find('[data-entry-id="iteration.break"]').exists()).toBe(true);
    expect(wrapper.find('[data-entry-id="iteration"]').exists()).toBe(false);
    const grab = (canvas.props('nodes') as CanvasNode[]).find(n => n.id === 'new-step')!;
    const drag = { node: grab, nodes: [grab], event: new MouseEvent('mouseup', { clientX: 90, clientY: 200 }) };
    canvas.vm.$emit('node-drag-start', drag);
    canvas.vm.$emit('node-drag-stop', drag);
    await nextTick();
    expect(children().map(n => n.data.localId)).toEqual(['detail', 'new-step']);
    const moved = children()[1];
    const outside = { node: moved, nodes: [moved], event: new MouseEvent('mouseup', { clientX: 9000, clientY: 200 }) };
    canvas.vm.$emit('node-drag-start', outside);
    canvas.vm.$emit('node-drag-stop', outside);
    await nextTick();
    expect(children()[1].position).toEqual(moved.position);
    canvas.vm.$emit('pane-click');
    await nextTick();
    expect(wrapper.find('[data-entry-id="iteration.continue"]').exists()).toBe(false);
  } finally {
    wrapper.unmount();
  }
});

it('keeps iteration template labels scoped to the closing drawer until unmount', async () => {
  const { catalog, example } = await import('./iteration-fixture');
  const graph = example();
  const body = graph.nodes.find(n => n.id === 'loop')!.config.graph as Graph;
  const text = '批量更新-${$item/id}';
  body.nodes[0].config.arguments = { description: text };
  const actions = structuredClone(catalog.actions);
  actions[1].input_schema = { properties: { id: { type: 'string' }, description: { type: 'string' } } };
  api.get.mockResolvedValue({
    data: { code: 'orders', revision: 1, version: { id: 'v', status: 'draft', graph_json: graph } }
  });
  api.catalog.mockResolvedValue({ data: { ...catalog, actions } });
  const drawer = defineComponent({ emits: ['update:show'], setup: (_, ctx) => () => h('div', ctx.slots.default?.()) });
  const wrapper = mount(Editor, { global: { stubs: { ...stubs, VueFlow: flow, NDrawer: drawer } } });
  try {
    await flushPromises();
    const canvas = wrapper.getComponent(flow);
    const loopChild = (canvas.props('nodes') as CanvasNode[]).find(n => n.parentId === 'loop')!;
    const open = () => canvas.vm.$emit('node-double-click', { node: loopChild });
    open();
    await nextTick();
    const input = wrapper.getComponent({ name: 'TemplateInput' });
    const display = input.props('display');
    const before = display('$item/id');
    expect(before.label).toContain('Account ID');
    wrapper.getComponent(drawer).vm.$emit('update:show', false);
    // The leaving drawer can still render chips after the selection is cleared.
    expect(display('$item/id')).toEqual(before);
    await nextTick();
    expect(wrapper.find('.template-editor').exists()).toBe(false);
    open();
    await nextTick();
    expect(wrapper.getComponent({ name: 'TemplateInput' }).props('value')).toBe(text);
  } finally {
    wrapper.unmount();
  }
});

it('keeps multiline prompt editing stable across drawer close, reopen and node deletion', async () => {
  const catalog: Catalog = {
    node_types: [
      {
        id: 'trigger.manual',
        title: '开始',
        category: 'trigger',
        config_schema: { type: 'object' },
        output_schema: { type: 'object' }
      },
      {
        id: 'image.generate',
        title: '生成图片',
        category: 'action',
        config_schema: {
          type: 'object',
          properties: {
            waive_confirmation: { type: 'boolean', title: '允许工作流付费生成' },
            arguments: {
              type: 'object',
              properties: {
                prompt: { type: 'string', title: '生成提示词', maxLength: 16000, 'x-ainp-multiline': true }
              }
            }
          }
        },
        output_schema: { type: 'object', properties: { attachment_id: { type: 'string' } } }
      }
    ],
    actions: []
  };
  const text = '第一段\n\n  第二段 ${$input/name}';
  const graph: Graph = {
    schema_version: 1,
    nodes: [
      {
        id: 'start',
        type: 'trigger.manual',
        config: { input_schema: { type: 'object', properties: { name: { type: 'string' } } } },
        position: { x: 0, y: 0 }
      },
      {
        id: 'img',
        type: 'image.generate',
        config: { waive_confirmation: false, arguments: { prompt: text } },
        position: { x: 200, y: 0 }
      }
    ],
    edges: [{ source: 'start', target: 'img' }]
  };
  api.get.mockResolvedValue({
    data: { code: 'orders', revision: 1, version: { id: 'v', status: 'draft', graph_json: graph } }
  });
  api.catalog.mockResolvedValue({ data: catalog });
  const drawer = defineComponent({ emits: ['update:show'], setup: (_, ctx) => () => h('div', ctx.slots.default?.()) });
  const wrapper = mount(Editor, {
    global: {
      stubs: {
        ...stubs,
        VueFlow: flow,
        NDrawer: drawer,
        NModal: { props: ['show'], template: '<section v-if="show"><slot /><slot name="footer" /></section>' }
      }
    }
  });
  try {
    await flushPromises();
    const canvas = wrapper.getComponent(flow);
    const img = (canvas.props('nodes') as CanvasNode[]).find(n => n.id === 'img')!;
    const open = () => canvas.vm.$emit('node-double-click', { node: img });
    open();
    await nextTick();
    const input = wrapper.getComponent({ name: 'TemplateInput' });
    expect(input.props('multiline')).toBe(true);
    expect(input.props('value')).toBe(text);
    const element = wrapper.get('.template-editor').element as HTMLElement;
    const edited = '第一段\n\n  第二段改名 ${$input/name}\n第三段';
    element.textContent = edited;
    element.dispatchEvent(new InputEvent('input', { bubbles: true }));
    await nextTick();
    wrapper.getComponent(drawer).vm.$emit('update:show', false);
    await nextTick();
    expect(wrapper.find('.template-editor').exists()).toBe(false);
    open();
    await nextTick();
    expect(wrapper.getComponent({ name: 'TemplateInput' }).props('value')).toBe(edited);
    const remaining = (canvas.props('nodes') as CanvasNode[]).filter(n => n.id !== 'img');
    canvas.vm.$emit('update:nodes', remaining);
    await nextTick();
    expect(wrapper.find('.template-editor').exists()).toBe(false);
  } finally {
    wrapper.unmount();
  }
});

it('freezes the selected canvas for a Run and preserves local edits made during receipt refresh', async () => {
  vi.useFakeTimers();
  const { capturePageContext, preparePageContextRun } = await import('@/composables/page-context');
  const detail = {
    id: 'workflow-1',
    code: 'orders',
    revision: 1,
    version: {
      id: 'draft',
      status: 'draft',
      graph_json: { ...initial, nodes: [{ id: 'start', type: 'trigger.manual', config: {}, position: node.position }] }
    }
  };
  api.get.mockResolvedValue({ data: detail });
  api.catalog.mockResolvedValue({
    data: {
      node_types: [
        {
          id: 'trigger.manual',
          title: 'Start',
          category: 'trigger',
          config_schema: { type: 'object' },
          output_schema: {}
        }
      ],
      actions: []
    }
  });
  const wrapper = mount(Editor, { global: { stubs: { ...stubs, VueFlow: flow } } });
  try {
    await flushPromises();
    const canvas = wrapper.getComponent(flow);
    canvas.vm.$emit('update:nodes', [{ ...node, selected: true }]);
    await nextTick();
    const snapshot = capturePageContext();
    expect(snapshot?.ui_state).toMatchObject({ selection: 'node', node: 'start', save_state: 'saved' });
    expect(snapshot?.resource_refs?.[0].revision).toBe('1');
    expect(() => preparePageContextRun(snapshot, true)).toThrow('workflow.waitForRun');
    const receive = preparePageContextRun(snapshot, false)!;
    const result = {
      status: 'completed',
      data: { code: 'orders', edit_path: '/ai/workflows/orders/edit', dry_run: false, revision: 2 }
    };
    api.get.mockResolvedValueOnce({ data: { ...detail, revision: 2 } });
    await receive('action__workflow_apply', result);
    expect(capturePageContext()?.resource_refs?.[0].revision).toBe('2');
    expect(canvas.props('nodes')[0].selected).toBe(true);

    let finish!: (value: unknown) => void;
    api.get.mockImplementationOnce(
      () =>
        new Promise(resolve => {
          finish = resolve;
        })
    );
    const pending = receive('action__workflow_apply', { ...result, data: { ...result.data, revision: 3 } });
    canvas.vm.$emit('update:nodes', [{ ...node, position: { x: 64, y: 48 } }]);
    await nextTick();
    expect(() => preparePageContextRun(capturePageContext(), false)).toThrow('workflow.saveBeforeChat');
    finish({ data: { ...detail, revision: 3 } });
    await pending;
    await vi.advanceTimersByTimeAsync(800);
    expect(api.update).not.toHaveBeenCalled();
    expect(canvas.props('nodes')[0].position.x).toBe(64);
    expect(wrapper.text()).toContain('workflow.keepLocal');
    expect(capturePageContext()?.ui_state?.save_state).toBe('conflict');
    identity.userId = 'next-account';
    await flushPromises();
    api.get.mockClear();
    await receive('action__workflow_apply', { ...result, data: { ...result.data, revision: 4 } });
    expect(api.get).not.toHaveBeenCalled();
    api.denied.push('workflow.get');
    expect(() => preparePageContextRun(capturePageContext(), false)).toThrow('workflow.saveBeforeChat');
    wrapper.unmount();
    identity.userId = 'u';
    api.get.mockClear();
    await receive('action__workflow_apply', result);
    expect(api.get).not.toHaveBeenCalled();
    expect(capturePageContext()).toBeUndefined();
  } finally {
    if (wrapper.exists()) wrapper.unmount();
  }
});
