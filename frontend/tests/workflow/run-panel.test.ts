import { defineComponent, h } from 'vue';
import { flushPromises, mount } from '@vue/test-utils';
import { afterEach, expect, it, vi } from 'vitest';
import RunPanel from '@/views/ai/workflow-editor/run-panel.vue';
import { copyPlainText } from '@/components/ai/clipboard';
import type { Detail, Run } from '@/service/api/workflows';
import { readyDraft } from './draft-run.fixture';

const api = vi.hoisted(() => ({ runs: vi.fn(), status: vi.fn(), nodes: vi.fn(), cancel: vi.fn(), versions: vi.fn() }));
vi.mock('@/service/api/workflows', () => ({ workflows: api }));
vi.mock('@/hooks/business/auth', () => ({ useAuth: () => ({ hasAuth: () => true }) }));
vi.mock('@/locales', () => ({ $t: (key: string) => key }));
vi.mock('@iconify/vue', () => ({ Icon: { render: () => null } }));
vi.mock('@/components/ai/clipboard', () => ({ copyPlainText: vi.fn(async () => true) }));
const box = defineComponent({
  setup: (_, ctx) => () => h('div', [ctx.slots.default?.(), ctx.slots['header-extra']?.()])
});
const timelineItem = defineComponent({
  setup: (_, ctx) => () => h('div', { class: 'timeline-item' }, [ctx.slots.header?.(), ctx.slots.default?.()])
});
const select = defineComponent({ props: ['value', 'options'], emits: ['update:value'], setup: () => () => h('div') });
const snapshotStub = {
  props: ['record', 'input', 'output', 'level', 'meta', 'nodeType'],
  template: '<div class="snapshot-stub"><div v-if="record?.error" class="snapshot-error">{{ record.error }}</div></div>'
};
const baseStubs = {
  ...Object.fromEntries('NTimeline NTag NSpace'.split(' ').map(key => [key, box])),
  NAlert: { props: ['title'], template: '<div class="alert">{{ title }}<slot /></div>' },
  NEmpty: { props: ['description'], template: '<div class="empty">{{ description }}<slot name="extra" /></div>' },
  NPagination: { template: '<div class="pager" />' },
  NTimelineItem: timelineItem,
  NButton: { template: '<button><slot /></button>' },
  ButtonIcon: {
    props: ['icon', 'tooltipContent'],
    template: '<button class="button-icon" :title="tooltipContent" @click="$emit(\'click\')"><slot /></button>'
  },
  AppSelect: select,
  RunInput: true,
  IterationTimeline: true,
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
    expect(wrapper.text().match(/workflow.source_draft_debug/g)).toHaveLength(2);
    expect(wrapper.text().match(/workflow.draftRunBadge/g)).toHaveLength(1);
    expect(wrapper.text()).toContain('workflow.runSubtitle');
    expect(wrapper.text()).toContain('workflow.runUnavailable');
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

it('hides run ids, sorts the node timeline, formats durations and expands failed node snapshots', async () => {
  vi.useFakeTimers();
  vi.setSystemTime(new Date('2026-12-11T12:00:00Z'));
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
    version: { id: 'v', number: 7, status: 'published', graph_json: graph }
  };
  const run: Run = {
    id: 'aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee',
    version_id: 'v',
    trigger_source: 'manual',
    status: 'succeeded',
    error: 'run failed',
    started_at: '2026-12-11T00:00:00Z',
    finished_at: '2026-12-11T00:00:03Z',
    input_json: { order: 1 },
    output_json: { total: 2 }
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
    expect(wrapper.text()).not.toContain(run.id);
    expect(wrapper.get('.row-time').text()).toBe('workflow.today 00:00');
    expect(wrapper.get('.source-pill').text()).toBe('workflow.source_manual');
    expect(wrapper.findAll('.timeline-title').map(el => el.text())).toEqual(['A', 'B', 'C']);
    expect(wrapper.text()).toContain('workflow.timelineFailed');
    expect(wrapper.get('.failed-summary').text()).toContain('boom');
    expect(wrapper.text()).toContain('3.0 s');
    expect(wrapper.text()).not.toContain('3000 ms');
    expect(wrapper.text()).toContain('workflow.publishedVersion');
    expect(wrapper.text()).toContain('workflow.runDetail');
    const runSnapshot = wrapper.findAllComponents(snapshotStub)[0];
    expect(runSnapshot.props('level')).toBe('run');
    expect(runSnapshot.props('meta')).toBe(false);
    expect(runSnapshot.props('output')).toBeUndefined();
    expect(runSnapshot.props('record')).toMatchObject({ input_json: { order: 1 }, output_json: { total: 2 } });
    expect(wrapper.findAll('.alert').filter(alert => alert.text().includes('run failed'))).toHaveLength(0);
    expect(wrapper.findAll('.snapshot-error').map(error => error.text())).toEqual(['run failed']);
    expect(wrapper.findAll('.snapshot-stub')).toHaveLength(1);
    const toggle = wrapper.findAll('.node-row')[0];
    expect(toggle.attributes('aria-expanded')).toBe('false');
    await toggle.trigger('click');
    expect(wrapper.findAll('.snapshot-stub')).toHaveLength(2);
    expect(wrapper.findAll('.node-row')[0].attributes('aria-expanded')).toBe('true');
    await wrapper.findAll('.node-row')[0].trigger('click');
    expect(wrapper.findAll('.snapshot-stub')).toHaveLength(1);
    expect(wrapper.emitted('snapshot')?.at(-1)).toEqual(['v', expect.any(Object), undefined, run]);
  } finally {
    wrapper.unmount();
  }
});

it('derives the run output schema from the end mapping with media markers', async () => {
  const graph = {
    schema_version: 1,
    nodes: [
      { id: 'img', type: 'image.generate', config: {}, position: { x: 0, y: 0 } },
      { id: 'out', type: 'end', config: { mapping: { cover: '$nodes/img/attachment_id' } }, position: { x: 0, y: 0 } }
    ],
    edges: [{ source: 'img', target: 'out' }]
  };
  const detail: Detail = {
    code: 'orders',
    name: 'Orders',
    description: '',
    enabled: true,
    revision: 1,
    published_version_id: null,
    version: { id: 'v', number: 1, status: 'draft', graph_json: graph }
  };
  const run: Run = {
    id: 'run',
    version_id: 'v',
    trigger_source: 'draft_debug',
    graph_snapshot: graph,
    status: 'succeeded',
    started_at: '2026-12-11T00:00:00Z',
    finished_at: '2026-12-11T00:00:01Z',
    input_json: {},
    output_json: { cover: '11111111-2222-3333-4444-555555555555' }
  };
  api.runs.mockResolvedValue({ data: { items: [run], total: 1 } });
  api.status.mockResolvedValue({ data: run });
  api.nodes.mockResolvedValue({ data: { items: [], total: 0 } });
  const wrapper = mount(RunPanel, {
    props: {
      detail,
      catalog: {
        actions: [],
        node_types: [
          {
            id: 'image.generate',
            title: '生成图片',
            category: 'action',
            config_schema: {},
            output_schema: { type: 'object', properties: { attachment_id: { type: 'string', title: '生成附件标识' } } }
          },
          { id: 'end', title: '结束输出', category: 'control', config_schema: {}, output_schema: {} }
        ]
      },
      active: true,
      started: run
    },
    global: { stubs: baseStubs }
  });
  try {
    await flushPromises();
    const runSnapshot = wrapper.findAllComponents(snapshotStub)[0];
    expect(runSnapshot.props('output')).toEqual({
      type: 'object',
      properties: { cover: { type: 'string', title: 'cover', 'x-ainp-media': 'image' } }
    });
    expect(wrapper.text()).toContain('workflow.draftRunBadge');
  } finally {
    wrapper.unmount();
  }
});

it('selects runs by keyboard, labels all six sources and copies the run id with a toast', async () => {
  const detail: Detail = {
    code: 'orders',
    name: 'Orders',
    description: '',
    enabled: true,
    revision: 1,
    published_version_id: 'v',
    version: { id: 'v', number: 1, status: 'published', graph_json: { schema_version: 1, nodes: [], edges: [] } }
  };
  const sources = ['manual', 'draft_debug', 'node_debug', 'assistant', 'action_event', 'workflow'];
  const items: Run[] = sources.map((trigger_source, index) => ({
    id: `run-${index}`,
    version_id: 'v',
    trigger_source,
    status: 'succeeded',
    started_at: '2026-12-11T00:00:00Z',
    finished_at: '2026-12-11T00:00:01Z',
    input_json: {},
    output_json: {}
  }));
  api.runs.mockResolvedValue({ data: { items, total: items.length } });
  api.status.mockImplementation((id: string) => Promise.resolve({ data: items.find(item => item.id === id) }));
  api.nodes.mockResolvedValue({ data: { items: [], total: 0 } });
  const success = vi.fn();
  const warning = vi.fn();
  window.$message = { success, warning } as never;
  const wrapper = mount(RunPanel, {
    props: { detail, catalog: { actions: [], node_types: [] }, active: true },
    global: { stubs: baseStubs }
  });
  try {
    await flushPromises();
    expect(wrapper.findAll('.source-pill').map(el => el.text())).toEqual([
      'workflow.source_manual',
      'workflow.source_draft_debug',
      'workflow.source_node_debug',
      'workflow.source_assistant',
      'workflow.source_action_event',
      'workflow.source_workflow'
    ]);
    expect(wrapper.text()).toContain('workflow.selectRunHint');
    const rows = wrapper.findAll('.run-row');
    expect(rows[1].attributes('tabindex')).toBe('0');
    await rows[1].trigger('keydown.enter');
    await flushPromises();
    expect(api.status).toHaveBeenCalledWith('run-1');
    expect(wrapper.findAll('.run-row')[1].classes()).toContain('active');
    await wrapper.get('.copy-run-id').trigger('click');
    await flushPromises();
    expect(copyPlainText).toHaveBeenCalledWith('run-1');
    expect(success).toHaveBeenCalledWith('workflow.runIdCopied');
    expect(warning).not.toHaveBeenCalled();
  } finally {
    wrapper.unmount();
    window.$message = undefined as never;
  }
});
