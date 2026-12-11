import { defineComponent, h } from 'vue';
import { flushPromises, mount } from '@vue/test-utils';
import { afterEach, expect, it, vi } from 'vitest';
import NodeDebug from '@/views/ai/workflow-editor/node-debug.vue';
import { debugDuration, debugParents, debugPrefill } from '@/utils/workflow/node-debug';
import { readyDraft } from './draft-run.fixture';
const api = vi.hoisted(() => ({
  nodeLatest: vi.fn(),
  nodeDebug: vi.fn(),
  status: vi.fn(),
  nodes: vi.fn(),
  allowed: true
}));
vi.mock('@/service/api/workflows', () => ({ workflows: api }));
vi.mock('@/hooks/business/auth', () => ({ useAuth: () => ({ hasAuth: () => api.allowed }) }));
vi.mock('@/locales', () => ({ $t: (key: string) => key }));
const box = defineComponent({ setup: (_, ctx) => () => h('div', ctx.slots.default?.()) });
const button = { props: ['disabled'], template: '<button :disabled="disabled"><slot /></button>' };
const snapshotStub = { props: ['record', 'input', 'output'], template: '<div class="snapshot" />' };
const make = () =>
  mount(NodeDebug, {
    props: {
      code: 'orders',
      nodeId: 'step',
      graph: readyDraft,
      catalog: { actions: [], node_types: [] },
      disabled: false,
      prepare: async () => 7
    },
    global: {
      stubs: {
        NModal: box,
        NForm: box,
        NAlert: box,
        NButton: button,
        RunInput: true,
        SchemaValue: true,
        NodeSnapshot: snapshotStub
      }
    }
  });
afterEach(() => {
  vi.clearAllMocks();
  api.allowed = true;
});
it('prefills, submits manual overrides and renders terminal output and duration', async () => {
  api.nodeLatest.mockImplementation((_code: string, id: string) =>
    Promise.resolve({
      data: { status: 'succeeded', run_input: { count: 1 }, output_json: id === 'start' ? { title: 'history' } : {} }
    })
  );
  const run = { id: 'r', status: 'succeeded', trigger_source: 'node_debug' };
  api.nodeDebug.mockResolvedValue({ data: run });
  api.status.mockResolvedValue({ data: run });
  api.nodes.mockResolvedValue({
    data: {
      items: [
        {
          id: 'nr',
          node_id: 'step',
          status: 'succeeded',
          output_json: { title: 'manual' },
          started_at: '2026-12-11T00:00:00Z',
          finished_at: '2026-12-11T00:00:00.025Z'
        }
      ]
    }
  });
  const wrapper = make();
  try {
    await flushPromises();
    expect(api.nodeLatest).toHaveBeenCalledWith('orders', 'step');
    expect(api.nodeLatest).toHaveBeenCalledWith('orders', 'start');
    const input = wrapper.findComponent({ name: 'RunInput' });
    expect(input.props('value')).toEqual({ input: { count: 1 } });
    input.vm.$emit('change', { input: { count: 2 } });
    wrapper.findComponent({ name: 'SchemaValue' }).vm.$emit('change', { title: 'manual' });
    wrapper.findComponent({ name: 'SchemaValue' }).vm.$emit('valid', false);
    await wrapper.vm.$nextTick();
    expect(wrapper.get('.execute').attributes('disabled')).toBeDefined();
    wrapper.findComponent({ name: 'SchemaValue' }).vm.$emit('valid', true);
    await wrapper.vm.$nextTick();
    await wrapper.get('.execute').trigger('click');
    await flushPromises();
    expect(api.nodeDebug).toHaveBeenCalledWith(
      'orders',
      'step',
      7,
      { count: 2 },
      { start: { title: 'manual' } },
      expect.any(String)
    );
    const snapshot = wrapper.findComponent(snapshotStub);
    expect(snapshot.props('record')).toMatchObject({
      node_id: 'step',
      output_json: { title: 'manual' },
      started_at: '2026-12-11T00:00:00Z',
      finished_at: '2026-12-11T00:00:00.025Z'
    });
    expect(wrapper.emitted('started')?.[0]).toEqual([run]);
  } finally {
    wrapper.unmount();
  }
});
it('supports no history, manual input, error rendering and read-only denial', async () => {
  api.nodeLatest.mockResolvedValue({ data: null });
  api.nodeDebug.mockResolvedValue({ data: { id: 'r', status: 'failed' } });
  api.status.mockResolvedValue({ data: { id: 'r', status: 'failed', error: '无权执行' } });
  api.nodes.mockResolvedValue({ data: { items: [] } });
  const wrapper = make();
  try {
    await flushPromises();
    expect(wrapper.text()).toContain('workflow.nodeDebugNoHistory');
    wrapper.findComponent({ name: 'RunInput' }).vm.$emit('change', { input: {} });
    wrapper.findComponent({ name: 'SchemaValue' }).vm.$emit('change', { title: 'manual' });
    await wrapper.get('.execute').trigger('click');
    await flushPromises();
    expect(wrapper.text()).toContain('无权执行');
    await wrapper.setProps({ disabled: true });
    expect(wrapper.get('.execute').attributes('disabled')).toBeDefined();
  } finally {
    wrapper.unmount();
  }
  expect(debugParents(readyDraft, 'step')).toHaveLength(1);
  expect(debugPrefill(null, [null], ['start']).found).toBe(false);
  expect(debugDuration('bad', 'bad')).toBeNull();
});
