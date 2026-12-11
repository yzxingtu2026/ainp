import { defineComponent, h } from 'vue';
import { flushPromises, mount } from '@vue/test-utils';
import { afterEach, expect, it, vi } from 'vitest';
import RunPanel from '@/views/ai/workflow-editor/run-panel.vue';
import type { Detail, Run } from '@/service/api/workflows';
import { readyDraft } from './draft-run.fixture';

const api = vi.hoisted(() => ({ runs: vi.fn(), status: vi.fn(), nodes: vi.fn(), cancel: vi.fn(), versions: vi.fn() }));
vi.mock('@/service/api/workflows', () => ({ workflows: api }));
vi.mock('@/hooks/business/auth', () => ({ useAuth: () => ({ hasAuth: () => true }) }));
vi.mock('@/locales', () => ({ $t: (key: string) => key }));
const box = defineComponent({
  setup: (_, ctx) => () => h('div', [ctx.slots.default?.(), ctx.slots['header-extra']?.()])
});
const select = defineComponent({ props: ['value', 'options'], emits: ['update:value'], setup: () => () => h('div') });
afterEach(() => {
  vi.clearAllMocks();
  vi.useRealTimers();
});

it('polls draft snapshots, marks history and details, cancels, and filters on the server', async () => {
  vi.useFakeTimers();
  const detail: Detail = {
    code: 'orders',
    name: 'Orders',
    description: '',
    enabled: false,
    revision: 3,
    published_version_id: null,
    version: { id: 'v', number: 1, status: 'draft', graph_json: readyDraft }
  };
  let run: Run = {
    id: 'run',
    version_id: 'v',
    trigger_source: 'draft_debug',
    graph_snapshot: readyDraft,
    started_at: '2026-12-11T00:00:00Z',
    status: 'running',
    input_json: {},
    output_json: null
  };
  api.runs.mockResolvedValue({ data: { items: [run], total: 1 } });
  api.status.mockImplementation(() => Promise.resolve({ data: run }));
  api.nodes.mockResolvedValue({ data: { items: [{ id: 'node-run', node_id: 'step', status: 'running' }], total: 1 } });
  api.cancel.mockImplementation(() => {
    run = { ...run, status: 'cancelled' };
    return Promise.resolve({ data: run });
  });
  const wrapper = mount(RunPanel, {
    props: { detail, catalog: { actions: [], node_types: [] }, active: true, started: run },
    global: {
      stubs: {
        ...Object.fromEntries(
          'NCard NSpace NTag NAlert NEmpty NCollapse NCollapseItem'.split(' ').map(key => [key, box])
        ),
        NButton: { template: '<button><slot /></button>' },
        AppSelect: select,
        CodeTag: true,
        RunInput: true,
        NodeSnapshot: true
      }
    }
  });
  try {
    await flushPromises();
    expect(wrapper.text().match(/workflow.draftRunBadge/g)).toHaveLength(2);
    expect(wrapper.emitted('snapshot')?.at(-1)).toEqual([
      'v',
      { step: { id: 'node-run', node_id: 'step', status: 'running' } },
      readyDraft
    ]);
    expect(api.versions).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1800);
    expect(api.status.mock.calls.length).toBeGreaterThan(1);
    const cancel = wrapper.findAll('button').find(button => button.text() === 'workflow.cancel')!;
    await cancel.trigger('click');
    await flushPromises();
    expect(api.cancel).toHaveBeenCalledWith('run');
    expect(wrapper.findAll('button').some(button => button.text() === 'workflow.cancel')).toBe(false);
    wrapper.getComponent(select).vm.$emit('update:value', 'draft_debug');
    await flushPromises();
    expect(api.runs).toHaveBeenLastCalledWith('orders', 1, 20, 'draft_debug');
  } finally {
    wrapper.unmount();
  }
});
