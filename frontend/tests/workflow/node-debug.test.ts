import { defineComponent, h } from 'vue';
import { flushPromises, mount } from '@vue/test-utils';
import { afterEach, expect, it, vi } from 'vitest';
import NodeDebug from '@/views/ai/workflow-editor/node-debug.vue';
import { readyDraft } from './draft-run.fixture';

const api = vi.hoisted(() => ({ nodeLatest: vi.fn(), nodeDebug: vi.fn(), allowed: true }));
vi.mock('@/service/api/workflows', () => ({ workflows: api }));
vi.mock('@/hooks/business/auth', () => ({ useAuth: () => ({ hasAuth: () => api.allowed }) }));
vi.mock('@/locales', () => ({ $t: (key: string) => key }));
const box = defineComponent({ setup: (_, ctx) => () => h('div', ctx.slots.default?.()) });
const button = { props: ['disabled'], template: '<button :disabled="disabled"><slot /></button>' };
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
        NForm: box,
        NAlert: box,
        NButton: button,
        RunInput: true,
        SchemaValue: true
      }
    }
  });
afterEach(() => {
  vi.clearAllMocks();
  api.allowed = true;
});

it('prefills from history, submits manual overrides and emits the started run', async () => {
  api.nodeLatest.mockImplementation((_code: string, id: string) =>
    Promise.resolve({
      data: { status: 'succeeded', run_input: { count: 1 }, output_json: id === 'start' ? { title: 'history' } : {} }
    })
  );
  const run = { id: 'r', status: 'queued', trigger_source: 'node_debug' };
  api.nodeDebug.mockResolvedValue({ data: run });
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
    expect(wrapper.emitted('started')?.[0]).toEqual([run]);
    expect(wrapper.find('.snapshot').exists()).toBe(false);
  } finally {
    wrapper.unmount();
  }
});

it('supports no history, manual input and read-only denial without a modal wrapper', async () => {
  api.nodeLatest.mockResolvedValue({ data: null });
  api.nodeDebug.mockResolvedValue({ data: { id: 'r', status: 'queued' } });
  const wrapper = make();
  try {
    await flushPromises();
    expect(wrapper.text()).toContain('workflow.nodeDebugNoHistory');
    expect(wrapper.find('.n-modal').exists()).toBe(false);
    wrapper.findComponent({ name: 'RunInput' }).vm.$emit('change', { input: {} });
    wrapper.findComponent({ name: 'SchemaValue' }).vm.$emit('change', { title: 'manual' });
    await wrapper.get('.execute').trigger('click');
    await flushPromises();
    expect(wrapper.emitted('started')).toHaveLength(1);
    await wrapper.setProps({ disabled: true });
    expect(wrapper.get('.execute').attributes('disabled')).toBeDefined();
  } finally {
    wrapper.unmount();
  }
});
