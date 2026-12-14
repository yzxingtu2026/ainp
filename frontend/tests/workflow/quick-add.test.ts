import { defineComponent, h } from 'vue';
import { flushPromises, mount } from '@vue/test-utils';
import { afterEach, describe, expect, it, vi } from 'vitest';
import Editor from '@/views/ai/workflow-editor/index.vue';
import { expandedGroups, paletteOpen } from '@/views/ai/workflow-editor/palette-state';
import type { CanvasNode } from '@/utils/workflow/graph';
import type { Graph } from '@/utils/workflow/graph';
import type { Catalog } from '@/service/api/workflows';
import type { Edge } from '@xyflow/vue';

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
vi.mock('@iconify/vue', () => ({ Icon: { render: () => null } }));
vi.mock('@/composition/runtime', async () => {
  const { workflowNodes } = await import('../../examples/workflow-admin/nodes');
  return { getAdminApplication: () => ({ workflowNodes }) };
});
vi.mock('@/service/api/workflows', () => ({ workflows: api }));
vi.mock('@/hooks/business/auth', () => ({ useAuth: () => ({ hasAuth: (key: string) => !api.denied.includes(key) }) }));
vi.mock('@/store/modules/auth', () => ({ useAuthStore: () => ({ userInfo: { userId: 'u', tenantId: 't' } }) }));
vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { code: 'orders' }, query: {} }),
  useRouter: () => ({ push: vi.fn() }),
  onBeforeRouteUpdate: vi.fn(),
  onBeforeRouteLeave: vi.fn()
}));
vi.mock('@/locales', () => ({ $t: (key: string) => key }));
vi.mock('@/views/ai/workflow-editor/run-panel.vue', () => ({ default: { render: () => null } }));
vi.mock('@xyflow/vue', () => ({
  VueFlow: { name: 'VueFlow', props: ['nodes', 'edges'], template: '<div />' },
  addEdge: (edge: Edge, edges: Edge[]) => {
    const duplicate = edges.some(
      item =>
        item.source === edge.source &&
        item.target === edge.target &&
        (item.sourceHandle ?? null) === (edge.sourceHandle ?? null)
    );
    return duplicate ? edges : [...edges, { ...edge, id: edge.id ?? `edge-${edges.length}` }];
  },
  Background: { render: () => null },
  Controls: { render: () => null },
  MiniMap: { render: () => null },
  BaseEdge: { props: ['id', 'path', 'markerEnd'], template: '<path :id="id" :d="path" :marker-end="markerEnd" />' },
  EdgeLabelRenderer: { template: '<div><slot /></div>' },
  getBezierPath: () => ['M 0,0 C 0,0 0,0 0,0', 0, 0],
  Handle: {
    props: ['id', 'type', 'position', 'isConnectable'],
    template: '<div class="vue-flow__handle" :data-handleid="id" :data-handletype="type"><slot /></div>'
  },
  NodeToolbar: { template: '<div><slot /></div>' },
  Position: { Left: 'left', Right: 'right', Top: 'top', Bottom: 'bottom' }
}));

const box = defineComponent({ setup: (_, ctx) => () => h('div', ctx.slots.default?.()) });
const buttonStub = defineComponent({
  name: 'NButton',
  props: ['disabled'],
  setup: (props, ctx) => () => h('button', { disabled: Boolean(props.disabled) }, ctx.slots.default?.())
});
const drawerContent = defineComponent({
  name: 'NDrawerContent',
  setup: (_, ctx) => () => h('div', { class: 'drawer-content' }, ctx.slots.default?.())
});
const popover = defineComponent({
  name: 'NPopover',
  props: ['show', 'x', 'y', 'placement', 'width', 'to'],
  emits: ['clickoutside'],
  setup: (props, ctx) => () => (props.show ? h('div', { class: 'popover-stub' }, ctx.slots.default?.()) : null)
});
const searchInput = {
  props: ['value'],
  emits: ['update:value'],
  template: '<input :value="value" @input="$emit(\'update:value\', $event.target.value)" />'
};
const flow = defineComponent({
  name: 'VueFlow',
  props: ['nodes', 'edges'],
  emits: ['update:nodes', 'update:edges'],
  setup: (props, ctx) => () =>
    h(
      'div',
      props.nodes.map((node: CanvasNode) =>
        h(
          'div',
          { key: node.id, class: 'flow-node', 'data-node-id': node.id },
          ctx.slots['node-workflow']?.({ id: node.id, data: node.data, selected: Boolean(node.selected) })
        )
      )
    )
});
const stubs = {
  ...Object.fromEntries(
    'NTabs NTabPane NTag NSpace NAlert NDrawer NEmpty NSpin NFormItem'.split(' ').map(key => [key, box])
  ),
  NButton: buttonStub,
  NDrawerContent: drawerContent,
  NPopover: popover,
  NTooltip: { template: '<div><slot name="trigger" /><slot /></div>' },
  NInput: searchInput,
  VueFlow: flow
};

const catalog: Catalog = {
  node_types: [
    {
      id: 'trigger.manual',
      title: '手动触发',
      category: 'trigger',
      config_schema: { type: 'object' },
      output_schema: {}
    },
    { id: 'branch', title: '条件分支', category: 'control', config_schema: { type: 'object' }, output_schema: {} },
    { id: 'action', title: '执行动作', category: 'action', config_schema: { type: 'object' }, output_schema: {} },
    { id: 'end', title: '结束输出', category: 'end', config_schema: { type: 'object' }, output_schema: {} }
  ],
  actions: [
    {
      action_id: 'demo.echo',
      name: '回声',
      capability: 'demo',
      workflow_candidate: true,
      input_schema: { type: 'object' },
      output_schema: null
    }
  ]
};
const graph: Graph = {
  schema_version: 1,
  nodes: [
    { id: 'start', type: 'trigger.manual', config: {}, position: { x: 0, y: 0 } },
    { id: 'gate', type: 'branch', config: {}, position: { x: 240, y: 0 } }
  ],
  edges: [{ source: 'start', target: 'gate' }]
};

async function mountEditor(fixture: Graph = graph, catalogFixture: Catalog = catalog) {
  api.get.mockResolvedValue({
    data: { code: 'orders', revision: 1, version: { id: 'v', status: 'draft', graph_json: fixture } }
  });
  api.catalog.mockResolvedValue({ data: catalogFixture });
  const wrapper = mount(Editor, { global: { stubs } });
  await flushPromises();
  return wrapper;
}
function handle(wrapper: Awaited<ReturnType<typeof mountEditor>>, nodeId: string, handleId: string) {
  return wrapper.get(`[data-node-id="${nodeId}"] [data-handleid="${handleId}"]`);
}
function entry(wrapper: Awaited<ReturnType<typeof mountEditor>>, id: string) {
  return wrapper.get(`.quick-palette [data-entry-id="${id}"]`);
}

afterEach(() => {
  vi.clearAllMocks();
  api.denied = [];
  expandedGroups.value = new Set();
  paletteOpen.value = false;
});

describe('handle quick-add popover', () => {
  it('opens on a branch handle click, filters illegal targets and connects with the clicked handle preserved', async () => {
    const wrapper = await mountEditor();
    try {
      expect(wrapper.find('.quick-palette').exists()).toBe(false);
      await handle(wrapper, 'gate', 'true').trigger('click', { clientX: 0, clientY: 0 });
      const palette = wrapper.get('.quick-palette');
      expect(palette.attributes('aria-label')).toBe('workflow.quickAddTitle');
      expect(entry(wrapper, 'trigger.manual').attributes('disabled')).toBeDefined();
      expect(entry(wrapper, 'end').attributes('disabled')).toBeUndefined();
      await entry(wrapper, 'demo.echo').trigger('click');
      expect(wrapper.find('.quick-palette').exists()).toBe(false);
      const canvas = wrapper.getComponent(flow);
      const nodes = canvas.props('nodes') as CanvasNode[];
      const fresh = nodes.find(node => node.id !== 'start' && node.id !== 'gate');
      expect(fresh?.data.kind).toBe('action');
      expect(fresh?.position).toEqual({ x: 480, y: 0 });
      expect(fresh?.selected).toBe(true);
      const edges = canvas.props('edges') as Edge[];
      expect(edges.at(-1)).toMatchObject({
        source: 'gate',
        target: fresh?.id,
        sourceHandle: 'true',
        targetHandle: 'input'
      });
      expect(wrapper.find('.drawer-content').exists()).toBe(false);
    } finally {
      wrapper.unmount();
    }
  });

  it('greys out every entry when the clicked branch handle already has an outgoing edge', async () => {
    const fixture: Graph = {
      ...graph,
      nodes: [...graph.nodes, { id: 'sink', type: 'action', config: {}, position: { x: 480, y: 0 } }],
      edges: [...graph.edges, { source: 'gate', target: 'sink', source_handle: 'true' }]
    };
    const wrapper = await mountEditor(fixture);
    try {
      await handle(wrapper, 'gate', 'true').trigger('click', { clientX: 0, clientY: 0 });
      const buttons = wrapper.findAll('.quick-palette [data-entry-id]');
      expect(buttons.length).toBeGreaterThan(0);
      for (const button of buttons) expect(button.attributes('disabled')).toBeDefined();
    } finally {
      wrapper.unmount();
    }
  });

  it('builds an upstream node from a target handle click and rejects end as a source', async () => {
    const wrapper = await mountEditor();
    try {
      await handle(wrapper, 'gate', 'input').trigger('click', { clientX: 0, clientY: 0 });
      expect(entry(wrapper, 'end').attributes('disabled')).toBeDefined();
      await entry(wrapper, 'demo.echo').trigger('click');
      const canvas = wrapper.getComponent(flow);
      const nodes = canvas.props('nodes') as CanvasNode[];
      const fresh = nodes.find(node => node.id !== 'start' && node.id !== 'gate');
      expect(fresh?.position).toEqual({ x: 0, y: 0 });
      const edges = canvas.props('edges') as Edge[];
      expect(edges.at(-1)).toMatchObject({
        source: fresh?.id,
        target: 'gate',
        sourceHandle: null,
        targetHandle: 'input'
      });
    } finally {
      wrapper.unmount();
    }
  });

  it('defaults an upstream branch to its true handle and keeps a single end node', async () => {
    const fixture: Graph = {
      ...graph,
      nodes: [...graph.nodes, { id: 'done', type: 'end', config: {}, position: { x: 720, y: 0 } }]
    };
    const wrapper = await mountEditor(fixture);
    try {
      await handle(wrapper, 'gate', 'input').trigger('click', { clientX: 0, clientY: 0 });
      expect(entry(wrapper, 'end').attributes('disabled')).toBeDefined();
      await entry(wrapper, 'branch').trigger('click');
      const canvas = wrapper.getComponent(flow);
      const nodes = canvas.props('nodes') as CanvasNode[];
      const fresh = nodes.find(node => !['start', 'gate', 'done'].includes(node.id));
      expect(fresh?.data.kind).toBe('branch');
      const edges = canvas.props('edges') as Edge[];
      expect(edges.at(-1)).toMatchObject({ source: fresh?.id, target: 'gate', sourceHandle: 'true' });
    } finally {
      wrapper.unmount();
    }
  });

  it('searches within the popover and closes on Escape without touching the graph', async () => {
    const wrapper = await mountEditor();
    try {
      await handle(wrapper, 'start', 'default').trigger('click', { clientX: 0, clientY: 0 });
      const before = wrapper.getComponent(flow).props('nodes') as CanvasNode[];
      await wrapper.get('.quick-palette input').setValue('回声');
      expect(wrapper.findAll('.quick-palette [data-entry-id]').map(el => el.attributes('data-entry-id'))).toEqual([
        'demo.echo'
      ]);
      await wrapper.get('.quick-palette input').setValue('不存在');
      expect(wrapper.find('.quick-palette .palette-empty').exists()).toBe(true);
      await wrapper.get('.quick-palette').trigger('keydown.esc');
      expect(wrapper.find('.quick-palette').exists()).toBe(false);
      expect(wrapper.getComponent(flow).props('nodes')).toEqual(before);
    } finally {
      wrapper.unmount();
    }
  });

  it('closes on Escape even when focus is outside the popover', async () => {
    const wrapper = await mountEditor();
    try {
      await handle(wrapper, 'start', 'default').trigger('click', { clientX: 0, clientY: 0 });
      expect(wrapper.find('.quick-palette').exists()).toBe(true);
      document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
      await flushPromises();
      expect(wrapper.find('.quick-palette').exists()).toBe(false);
    } finally {
      wrapper.unmount();
    }
  });

  it('quick-adds a downstream end node and selects it with the connecting edge in place', async () => {
    const wrapper = await mountEditor();
    try {
      await handle(wrapper, 'start', 'default').trigger('click', { clientX: 0, clientY: 0 });
      await entry(wrapper, 'end').trigger('click');
      const canvas = wrapper.getComponent(flow);
      const nodes = canvas.props('nodes') as CanvasNode[];
      const fresh = nodes.find(node => node.id !== 'start' && node.id !== 'gate');
      expect(fresh?.data.kind).toBe('end');
      expect(fresh?.selected).toBe(true);
      const edges = canvas.props('edges') as Edge[];
      expect(edges.at(-1)).toMatchObject({
        source: 'start',
        target: fresh?.id,
        sourceHandle: 'default',
        targetHandle: 'input'
      });
      expect(wrapper.find('.quick-palette').exists()).toBe(false);
    } finally {
      wrapper.unmount();
    }
  });

  it('offers no plus affordance and no popover in read-only mode', async () => {
    api.denied = ['workflow.update'];
    const wrapper = await mountEditor();
    try {
      expect(wrapper.find('.handle-plus').exists()).toBe(false);
      await handle(wrapper, 'gate', 'true').trigger('click', { clientX: 0, clientY: 0 });
      expect(wrapper.find('.quick-palette').exists()).toBe(false);
    } finally {
      wrapper.unmount();
    }
  });
});

describe('body entry quick-add popover', () => {
  const loopCatalog: Catalog = {
    node_types: [
      ...catalog.node_types,
      { id: 'iteration', title: '迭代', category: 'control', config_schema: { type: 'object' }, output_schema: {} },
      {
        id: 'iteration.break',
        title: '终止循环',
        category: 'control',
        config_schema: { type: 'object' },
        output_schema: {}
      },
      {
        id: 'iteration.continue',
        title: '继续下一轮',
        category: 'control',
        config_schema: { type: 'object' },
        output_schema: {}
      }
    ],
    actions: catalog.actions
  };
  const loopGraph: Graph = {
    schema_version: 1,
    nodes: [
      { id: 'start', type: 'trigger.manual', config: {}, position: { x: 0, y: 0 } },
      {
        id: 'loop',
        type: 'iteration',
        config: { input: '', output: {}, graph: { nodes: [], edges: [] } },
        position: { x: 240, y: 0 }
      }
    ],
    edges: [{ source: 'start', target: 'loop' }]
  };

  it('scopes the palette to the loop body and builds the first child from the entry plus', async () => {
    const wrapper = await mountEditor(loopGraph, loopCatalog);
    try {
      expect(wrapper.find('.loop-empty').exists()).toBe(true);
      expect(wrapper.find('.loop-warning').exists()).toBe(true);
      expect(wrapper.find('.loop-fields').exists()).toBe(false);
      await handle(wrapper, 'loop', 'body-entry').trigger('click', { clientX: 0, clientY: 0 });
      expect(entry(wrapper, 'iteration.break').attributes('disabled')).toBeUndefined();
      expect(entry(wrapper, 'iteration.continue').attributes('disabled')).toBeUndefined();
      expect(wrapper.find('.quick-palette [data-entry-id="iteration"]').exists()).toBe(false);
      expect(wrapper.find('.quick-palette [data-entry-id="trigger.manual"]').exists()).toBe(false);
      expect(wrapper.find('.quick-palette [data-entry-id="end"]').exists()).toBe(false);
      await entry(wrapper, 'demo.echo').trigger('click');
      const canvas = wrapper.getComponent(flow);
      const nodes = canvas.props('nodes') as CanvasNode[];
      const child = nodes.find(node => node.parentId === 'loop');
      expect(child?.data.kind).toBe('action');
      expect(child?.position).toEqual({ x: 56, y: 160 });
      expect(child?.selected).toBe(true);
      const edges = canvas.props('edges') as Edge[];
      expect(edges.at(-1)).toMatchObject({
        source: 'loop',
        target: child?.id,
        sourceHandle: 'body-entry',
        targetHandle: 'input'
      });
      expect(wrapper.find('.loop-empty').exists()).toBe(false);
    } finally {
      wrapper.unmount();
    }
  });

  it('greys out every entry once the body entry edge is connected', async () => {
    const fixture = structuredClone(loopGraph);
    fixture.nodes[1].config.graph = {
      nodes: [{ id: 'step', type: 'action', config: { action_id: 'demo.echo' }, position: { x: 0, y: 0 } }],
      edges: []
    };
    const wrapper = await mountEditor(fixture, loopCatalog);
    try {
      await handle(wrapper, 'loop', 'body-entry').trigger('click', { clientX: 0, clientY: 0 });
      const buttons = wrapper.findAll('.quick-palette [data-entry-id]');
      expect(buttons.length).toBeGreaterThan(0);
      for (const button of buttons) expect(button.attributes('disabled')).toBeDefined();
    } finally {
      wrapper.unmount();
    }
  });

  it('offers no entry plus and no popover in read-only mode', async () => {
    api.denied = ['workflow.update'];
    const wrapper = await mountEditor(loopGraph, loopCatalog);
    try {
      expect(handle(wrapper, 'loop', 'body-entry').find('.handle-plus').exists()).toBe(false);
      await handle(wrapper, 'loop', 'body-entry').trigger('click', { clientX: 0, clientY: 0 });
      expect(wrapper.find('.quick-palette').exists()).toBe(false);
    } finally {
      wrapper.unmount();
    }
  });
});

describe('iteration input binding replacement', () => {
  const rebindCatalog: Catalog = {
    node_types: [
      ...catalog.node_types,
      {
        id: 'iteration',
        title: '迭代',
        category: 'control',
        config_schema: { type: 'object', properties: { input: { title: '输入', type: 'string' } } },
        output_schema: {}
      }
    ],
    actions: [
      ...catalog.actions,
      {
        action_id: 'demo.feed',
        name: 'Feed',
        capability: 'demo',
        workflow_candidate: true,
        input_schema: { type: 'object' },
        output_schema: {
          type: 'object',
          properties: { items: { title: 'Items', type: 'array', items: { type: 'string' } } }
        }
      }
    ]
  };
  const rebindGraph: Graph = {
    schema_version: 1,
    nodes: [
      {
        id: 'start',
        type: 'trigger.manual',
        config: {
          input_schema: {
            type: 'object',
            properties: { items: { title: 'Items', type: 'array', items: { type: 'string' } } }
          }
        },
        position: { x: 0, y: 0 }
      },
      { id: 'feed', type: 'action', config: { action_id: 'demo.feed' }, position: { x: 240, y: 120 } },
      {
        id: 'loop',
        type: 'iteration',
        config: {
          input: '$nodes/start/items',
          output: {},
          graph: {
            nodes: [{ id: 'step', type: 'action', config: { action_id: 'demo.echo' }, position: { x: 0, y: 0 } }],
            edges: []
          }
        },
        position: { x: 480, y: 0 }
      }
    ],
    edges: [{ source: 'start', target: 'loop' }]
  };

  it('replaces the previous incoming edge when binding another output to the iteration input', async () => {
    const wrapper = await mountEditor(rebindGraph, rebindCatalog);
    const original = document.elementFromPoint;
    try {
      expect(wrapper.find('.loop-warning').exists()).toBe(false);
      const target = wrapper.get('[data-node-id="loop"] [data-bind-key="input"]');
      Object.defineProperty(document, 'elementFromPoint', {
        configurable: true,
        value: () => target.element
      });
      await wrapper.get('[data-node-id="feed"] .port-dot').trigger('pointerdown', { clientX: 0, clientY: 0 });
      window.dispatchEvent(new MouseEvent('pointermove', { clientX: 20, clientY: 20 }));
      window.dispatchEvent(new MouseEvent('pointerup', { clientX: 20, clientY: 20 }));
      await flushPromises();
      const edges = wrapper.getComponent(flow).props('edges') as Edge[];
      expect(edges.filter(edge => edge.target === 'loop')).toEqual([
        expect.objectContaining({ source: 'feed', target: 'loop' })
      ]);
      expect(wrapper.find('.loop-warning').exists()).toBe(false);
    } finally {
      if (original) Object.defineProperty(document, 'elementFromPoint', { configurable: true, value: original });
      else Reflect.deleteProperty(document, 'elementFromPoint');
      wrapper.unmount();
    }
  });
});
