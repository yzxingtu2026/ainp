import { flushPromises, mount } from '@vue/test-utils';
import { afterEach, expect, it, vi } from 'vitest';
import NodeInspector from '@/views/ai/workflow-editor/node-inspector.vue';
import type { NodeRun, Run } from '@/service/api/workflows';
import { readyDraft } from './draft-run.fixture';

const api = vi.hoisted(() => ({ nodeLatest: vi.fn(), allowed: true }));
vi.mock('@/service/api/workflows', () => ({ workflows: api }));
vi.mock('@/hooks/business/auth', () => ({
  useAuth: () => ({ hasAuth: (key: string) => api.allowed || key !== 'workflow.node_run_latest' })
}));
vi.mock('@/locales', () => ({ $t: (key: string) => key }));
const box = { template: '<div><slot /></div>' };
const snapshotStub = { props: ['record', 'input', 'output'], template: '<div class="snapshot" />' };
const stubs = {
  NSpace: box,
  NSpin: box,
  NEmpty: { props: ['description'], template: '<div class="empty">{{ description }}</div>' },
  NButton: { props: ['disabled', 'loading'], template: '<button :disabled="disabled"><slot /></button>' },
  NodeSnapshot: snapshotStub
};
const latest = {
  id: 'nr',
  node_id: 'step',
  run_id: 'r1',
  trigger_source: 'draft_debug',
  status: 'succeeded',
  started_at: '2026-12-11T00:00:00Z',
  finished_at: '2026-12-11T00:00:01Z',
  input_json: {},
  output_json: { ok: true },
  run_input: {}
};
const make = (props: Record<string, unknown> = {}) =>
  mount(NodeInspector, {
    props: {
      code: 'orders',
      nodeId: 'step',
      graph: readyDraft,
      catalog: { actions: [], node_types: [] },
      live: null,
      activeRun: null,
      debugDisabled: false,
      ...props
    },
    global: { stubs }
  });
afterEach(() => {
  vi.clearAllMocks();
  vi.useRealTimers();
  api.allowed = true;
});

it('loads the latest record, shows times and forwards the debug entry', async () => {
  api.nodeLatest.mockResolvedValue({ data: latest });
  const wrapper = make();
  try {
    await flushPromises();
    expect(api.nodeLatest).toHaveBeenCalledWith('orders', 'step');
    const snapshot = wrapper.findComponent(snapshotStub);
    expect(snapshot.props('record')).toMatchObject({ run_id: 'r1', trigger_source: 'draft_debug' });
    expect(wrapper.text()).toContain('workflow.startedAt');
    expect(wrapper.text()).toContain('workflow.finishedAt');
    expect(wrapper.get('details code').text()).toBe('step');
    await wrapper.get('details button').trigger('click');
    expect(wrapper.emitted('copyId')).toHaveLength(1);
    await wrapper.get('.debug-entry').trigger('click');
    expect(wrapper.emitted('debug')).toHaveLength(1);
  } finally {
    wrapper.unmount();
  }
});

it('shows the empty state without a debug entry for read-only viewers', async () => {
  api.nodeLatest.mockResolvedValue({ data: null });
  const wrapper = make({ debugDisabled: true });
  try {
    await flushPromises();
    expect(wrapper.get('.empty').text()).toBe('workflow.inspectorEmpty');
    expect(wrapper.find('.debug-entry').exists()).toBe(false);
  } finally {
    wrapper.unmount();
  }
});

it('polls while the active run is running and refreshes on live record changes', async () => {
  vi.useFakeTimers();
  api.nodeLatest.mockResolvedValue({ data: { ...latest, status: 'running', finished_at: undefined } });
  const activeRun = { id: 'r1', status: 'running' } as Run;
  const wrapper = make({ activeRun });
  try {
    await flushPromises();
    expect(api.nodeLatest).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(999);
    expect(api.nodeLatest).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(1);
    expect(api.nodeLatest).toHaveBeenCalledTimes(2);
    await wrapper.setProps({ activeRun: { ...activeRun, status: 'succeeded' } });
    await flushPromises();
    expect(api.nodeLatest).toHaveBeenCalledTimes(3);
    await vi.advanceTimersByTimeAsync(1800);
    expect(api.nodeLatest).toHaveBeenCalledTimes(3);
    await wrapper.setProps({ live: { id: 'nr2', node_id: 'step', status: 'running' } as NodeRun });
    await flushPromises();
    expect(api.nodeLatest).toHaveBeenCalledTimes(4);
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
    expect(wrapper.get('.empty').text()).toBe('workflow.inspectorEmpty');
  } finally {
    wrapper.unmount();
  }
});

it('keeps the selected run when a later run of the same node is returned', async () => {
  api.nodeLatest.mockResolvedValue({ data: latest });
  const wrapper = make({ activeRun: { id: 'older' } as Run, live: { ...latest, id: 'older-node', run_id: 'older' } });
  try {
    await flushPromises();
    expect(wrapper.getComponent(snapshotStub).props('record').id).toBe('older-node');
    await wrapper.setProps({ live: null });
    expect(wrapper.findComponent(snapshotStub).exists()).toBe(false);
  } finally {
    wrapper.unmount();
  }
});
