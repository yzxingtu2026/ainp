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
const timelineItem = defineComponent({
  setup: (_, ctx) => () => h('div', { class: 'timeline-item' }, [ctx.slots.header?.(), ctx.slots.default?.()])
});
const select = defineComponent({ props: ['value', 'options'], emits: ['update:value'], setup: () => () => h('div') });
const snapshotStub = {
  props: ['record', 'input', 'output', 'level', 'meta'],
  template: '<div class="snapshot-stub"><div v-if="record?.error" class="snapshot-error">{{ record.error }}</div></div>'
};
const baseStubs = {
  ...Object.fromEntries('NCard NSpace NTag NEmpty NTimeline'.split(' ').map(key => [key, box])),
  NAlert: { props: ['title'], template: '<div class="alert">{{ title }}<slot /></div>' },
  NTimelineItem: timelineItem,
  NButton: { template: '<button><slot /></button>' },
  AppSelect: select,
  CodeTag: true,
  RunInput: true,
  NodeSnapshot: snapshotStub
};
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
    global: { stubs: baseStubs }
  });
  try {
    await flushPromises();
    expect(wrapper.text().match(/workflow.draftRunBadge/g)).toHaveLength(2);
    expect(wrapper.emitted('snapshot')?.at(-1)).toEqual([
      'v',
      { step: { id: 'node-run', node_id: 'step', status: 'running' } },
      readyDraft,
      run
    ]);
    expect(api.versions).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(999);
    expect(api.status).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(1);
    expect(api.status).toHaveBeenCalledTimes(2);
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

it('shows run I/O on top, sorts the node timeline and expands failed node snapshots', async () => {
  const graph = {
    schema_version: 1,
    nodes: ['a', 'b', 'c'].map(id => ({ id, type: 't' + id, config: {}, position: { x: 0, y: 0 } })),
    edges: []
  };
  const detail: Detail = {
    code: 'orders',
    name: 'Orders',
    description: '',
    enabled: true,
    revision: 1,
    published_version_id: 'v',
    version: { id: 'v', number: 1, status: 'published', graph_json: graph }
  };
  const run: Run = {
    id: 'run',
    version_id: 'v',
    trigger_source: 'manual',
    status: 'succeeded',
    error: 'run failed',
    started_at: '2026-12-11T00:00:00Z',
    finished_at: '2026-12-11T00:00:03Z',
    input_json: { order: 1 },
    output_json: { total: 2 },
    graph_snapshot: graph
  };
  const records = [
    {
      id: 'r-c',
      node_id: 'c',
      status: 'failed',
      started_at: '2026-12-11T00:00:02Z',
      finished_at: '2026-12-11T00:00:03Z',
      input_json: {},
      output_json: null,
      error: 'boom'
    },
    {
      id: 'r-a',
      node_id: 'a',
      status: 'succeeded',
      started_at: '2026-12-11T00:00:00Z',
      finished_at: '2026-12-11T00:00:01Z',
      input_json: {},
      output_json: { ok: true }
    },
    {
      id: 'r-b',
      node_id: 'b',
      status: 'succeeded',
      started_at: '2026-12-11T00:00:01Z',
      finished_at: '2026-12-11T00:00:02Z',
      input_json: {},
      output_json: {}
    }
  ];
  api.runs.mockResolvedValue({ data: { items: [run], total: 1 } });
  api.status.mockResolvedValue({ data: run });
  api.nodes.mockResolvedValue({ data: { items: records, total: 3 } });
  const wrapper = mount(RunPanel, {
    props: {
      detail,
      catalog: {
        actions: [],
        node_types: ['a', 'b', 'c'].map(id => ({
          id: 't' + id,
          title: id.toUpperCase(),
          category: 'action',
          config_schema: {},
          output_schema: {}
        }))
      },
      active: true,
      started: run
    },
    global: { stubs: baseStubs }
  });
  try {
    await flushPromises();
    expect(wrapper.findAll('.timeline-title').map(el => el.text())).toEqual(['A', 'B', 'C']);
    expect(wrapper.text()).toContain('workflow.timelineFailed');
    expect(wrapper.get('.failed-summary').text()).toContain('boom');
    expect(wrapper.text()).toContain('3000 ms');
    expect(wrapper.text()).toContain('workflow.published');
    const runSnapshot = wrapper.findAllComponents(snapshotStub)[0];
    expect(runSnapshot.props('level')).toBe('run');
    expect(runSnapshot.props('meta')).toBe(false);
    expect(runSnapshot.props('record')).toMatchObject({ input_json: { order: 1 }, output_json: { total: 2 } });
    expect(wrapper.findAll('.alert').filter(alert => alert.text().includes('run failed'))).toHaveLength(0);
    expect(wrapper.findAll('.snapshot-error').map(error => error.text())).toEqual(['run failed']);
    expect(wrapper.findAll('.snapshot-stub')).toHaveLength(1);
    const toggle = wrapper.findAll('.io-toggle')[0];
    await toggle.trigger('click');
    expect(wrapper.findAll('.snapshot-stub')).toHaveLength(2);
    await toggle.trigger('click');
    expect(wrapper.findAll('.snapshot-stub')).toHaveLength(1);
    expect(wrapper.emitted('snapshot')?.at(-1)).toEqual(['v', expect.any(Object), graph, run]);
  } finally {
    wrapper.unmount();
  }
});
