import { flushPromises, mount } from '@vue/test-utils';
import { afterEach, expect, it, vi } from 'vitest';
import NodeResultPanel from '@/views/ai/workflow-editor/node-result-panel.vue';
import type { NodeRun, Run } from '@/service/api/workflows';
import { readyDraft } from './draft-run.fixture';

const api = vi.hoisted(() => ({ nodeLatest: vi.fn(), status: vi.fn(), nodes: vi.fn(), allowed: true }));
vi.mock('@/service/api/workflows', () => ({ workflows: api }));
vi.mock('@/hooks/business/auth', () => ({
  useAuth: () => ({ hasAuth: (key: string) => api.allowed || key !== 'workflow.node_run_latest' })
}));
vi.mock('@/locales', () => ({ $t: (key: string) => key }));
vi.mock('@iconify/vue', () => ({ Icon: { render: () => null } }));
const box = { template: '<div><slot /></div>' };
const snapshotStub = {
  props: ['record', 'input', 'output', 'nodeType', 'meta'],
  template: '<div class="snapshot" />'
};
const debugStub = {
  props: ['code', 'nodeId', 'disabled'],
  emits: ['started'],
  template:
    '<div class="debug-form"><button class="start" @click="$emit(\'started\', { id: \'r\', status: \'queued\' })">run</button></div>'
};
const stubs = {
  NTag: box,
  NAlert: box,
  NButton: { template: '<button><slot /></button>' },
  CodeTag: { props: ['codeSet', 'value'], template: '<i class="code-tag">{{ value }}</i>' },
  NodeSnapshot: snapshotStub,
  NodeDebug: debugStub
};
const latest = {
  id: 'nr-latest',
  node_id: 'step',
  run_id: 'r0',
  trigger_source: 'draft_debug',
  status: 'succeeded',
  started_at: '2026-12-11T00:00:00Z',
  finished_at: '2026-12-11T00:00:01Z',
  input_json: {},
  output_json: { ok: true },
  run_input: {}
};
const live = {
  id: 'nr-live',
  node_id: 'step',
  status: 'failed',
  started_at: '2026-12-12T00:00:00Z',
  finished_at: '2026-12-12T00:00:01Z',
  input_json: {},
  output_json: {},
  error: 'boom'
} as NodeRun;
const make = (props: Record<string, unknown> = {}) =>
  mount(NodeResultPanel, {
    props: {
      code: 'orders',
      nodeId: 'step',
      graph: readyDraft,
      catalog: { actions: [], node_types: [] },
      debugDisabled: false,
      expanded: false,
      input: false,
      live: null,
      activeRun: null,
      skipped: false,
      prepare: async () => 7,
      ...props
    },
    global: { stubs }
  });
afterEach(() => {
  vi.clearAllMocks();
  vi.useRealTimers();
  api.allowed = true;
});

it('renders nothing without a run and a collapsed badge bar from the latest record', async () => {
  api.nodeLatest.mockResolvedValue({ data: null });
  const wrapper = make();
  try {
    await flushPromises();
    expect(wrapper.find('[data-testid="node-result-panel"]').exists()).toBe(false);
    await wrapper.setProps({ live: latest as NodeRun });
    const bar = wrapper.get('[data-testid="result-panel-bar"]');
    expect(bar.attributes('aria-expanded')).toBe('false');
    expect(wrapper.text()).toContain('workflow.statusSucceeded');
    expect(wrapper.find('[data-testid="result-panel-body"]').exists()).toBe(false);
    await bar.trigger('click');
    expect(wrapper.emitted('toggle')).toHaveLength(1);
  } finally {
    wrapper.unmount();
  }
});

it('loads the latest run on mount, prefers the newer live record and exposes the history entry', async () => {
  api.nodeLatest.mockResolvedValue({ data: latest });
  const wrapper = make({ expanded: true, live });
  try {
    await flushPromises();
    expect(api.nodeLatest).toHaveBeenCalledWith('orders', 'step');
    const snapshot = wrapper.findComponent(snapshotStub);
    expect(snapshot.props('record')).toMatchObject({ id: 'nr-live' });
    expect(snapshot.props('meta')).toBe(false);
    expect(wrapper.text()).toContain('workflow.statusFailed');
    await wrapper.get('[data-testid="result-panel-history"]').trigger('click');
    expect(wrapper.emitted('inspect')).toHaveLength(1);
  } finally {
    wrapper.unmount();
  }
});

it('requests expansion when the latest recorded run failed', async () => {
  api.nodeLatest.mockResolvedValue({
    data: { ...latest, status: 'failed', error: 'boom' }
  });
  const wrapper = make();
  try {
    await flushPromises();
    expect(wrapper.emitted('autoExpand')).toHaveLength(1);
    expect(wrapper.get('[data-testid="node-result-panel"]').classes()).toContain('failed');
  } finally {
    wrapper.unmount();
  }
});

it('shows a collapsed skipped bar without records and the skip hint when expanded', async () => {
  api.nodeLatest.mockResolvedValue({ data: null });
  const wrapper = make({ skipped: true });
  try {
    await flushPromises();
    expect(wrapper.text()).toContain('workflow.statusSkipped');
    expect(wrapper.find('[data-testid="result-panel-body"]').exists()).toBe(false);
    await wrapper.setProps({ expanded: true });
    expect(wrapper.text()).toContain('workflow.resultPanel.skipped');
  } finally {
    wrapper.unmount();
  }
});

it('shows the current video stage on the collapsed bar', async () => {
  api.nodeLatest.mockResolvedValue({ data: null });
  const wrapper = make({
    live: {
      ...live,
      status: 'running',
      finished_at: undefined,
      error: undefined,
      video: { stage: 'generating', started_at: live.started_at, elapsed_ms: 5000, stage_elapsed_ms: 2000 }
    } as NodeRun
  });
  try {
    await flushPromises();
    const bar = wrapper.get('[data-testid="result-panel-bar"]');
    expect(bar.find('.code-tag').text()).toBe('generating');
    expect(wrapper.text()).toContain('workflow.statusRunning');
  } finally {
    wrapper.unmount();
  }
});

it('stops an in-flight debug poll from rescheduling after unmount', async () => {
  vi.useFakeTimers();
  api.nodeLatest.mockResolvedValue({ data: null });
  let resolveStatus: (value: { data: Run }) => void = () => {};
  const deferred = new Promise<{ data: Run }>(resolve => {
    resolveStatus = resolve;
  });
  api.status.mockReturnValue(deferred);
  api.nodes.mockResolvedValue({ data: { items: [] } });
  const wrapper = make({ expanded: true, input: true });
  await flushPromises();
  await wrapper.get('.start').trigger('click');
  await flushPromises();
  expect(api.status).toHaveBeenCalledTimes(1);
  wrapper.unmount();
  resolveStatus({ data: { id: 'r', status: 'running' } as Run });
  await flushPromises();
  await vi.advanceTimersByTimeAsync(5000);
  expect(api.status).toHaveBeenCalledTimes(1);
});

it('runs the debug input state, polls to completion and emits finished for the accordion decision', async () => {
  vi.useFakeTimers();
  api.nodeLatest.mockResolvedValue({ data: null });
  const record = { ...live, id: 'nr-debug', status: 'succeeded', error: undefined };
  api.status.mockResolvedValue({ data: { id: 'r', status: 'succeeded' } as Run });
  api.nodes.mockResolvedValue({ data: { items: [record] } });
  const wrapper = make({ expanded: true, input: true });
  try {
    await flushPromises();
    expect(wrapper.find('.debug-form').exists()).toBe(true);
    await wrapper.get('.start').trigger('click');
    await flushPromises();
    expect(wrapper.emitted('started')?.[0]).toEqual([{ id: 'r', status: 'queued' }]);
    await wrapper.setProps({ input: false });
    expect(wrapper.emitted('finished')?.[0]).toEqual([record, 'succeeded']);
    expect(api.status).toHaveBeenCalledWith('r');
    expect(api.nodes).toHaveBeenCalledWith('r');
  } finally {
    wrapper.unmount();
  }
});

it('keeps polling while the debug run is active and reports failed runs without a node record', async () => {
  vi.useFakeTimers();
  api.nodeLatest.mockResolvedValue({ data: null });
  api.status
    .mockResolvedValueOnce({ data: { id: 'r', status: 'running' } as Run })
    .mockResolvedValue({ data: { id: 'r', status: 'failed', error: '无权执行' } as Run });
  api.nodes.mockResolvedValue({ data: { items: [] } });
  const wrapper = make({ expanded: true, input: true });
  try {
    await flushPromises();
    await wrapper.get('.start').trigger('click');
    await flushPromises();
    expect(wrapper.emitted('finished')).toBeUndefined();
    await wrapper.setProps({ input: false });
    await vi.advanceTimersByTimeAsync(1000);
    expect(wrapper.emitted('finished')?.[0]).toEqual([null, 'failed']);
    expect(wrapper.text()).toContain('无权执行');
  } finally {
    wrapper.unmount();
  }
});

it('never queries the latest record without the node_run_latest permission', async () => {
  api.allowed = false;
  const wrapper = make();
  try {
    await flushPromises();
    expect(api.nodeLatest).not.toHaveBeenCalled();
    expect(wrapper.find('[data-testid="node-result-panel"]').exists()).toBe(false);
  } finally {
    wrapper.unmount();
  }
});
