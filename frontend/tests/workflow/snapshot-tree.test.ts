import { mount } from '@vue/test-utils';
import { describe, expect, it, vi } from 'vitest';
import NodeSnapshot from '@/views/ai/workflow-editor/node-snapshot.vue';
import SnapshotTree from '@/views/ai/workflow-editor/snapshot-tree.vue';
import { writeJson } from '@/utils/workflow/graph';
import type { Schema } from '@/utils/workflow/graph';

vi.mock('@iconify/vue', () => ({ Icon: { render: () => null } }));
vi.mock('@/locales', () => ({ $t: (key: string) => key }));
vi.mock('@/components/common/code-tag.vue', () => ({
  default: { props: ['codeSet', 'value'], template: '<i class="code-tag">{{ value }}</i>' }
}));
const box = { template: '<div><slot /></div>' };
const global = {
  stubs: {
    NAlert: { props: ['title'], template: '<div class="alert">{{ title }}<slot /></div>' },
    NSpace: box,
    NTag: box,
    NButton: { template: '<button><slot /></button>' }
  }
};
const output: Schema = {
  type: 'object',
  properties: {
    user: { type: 'object', title: '用户', properties: { name: { type: 'string', title: '姓名' } } }
  }
};
const record = {
  id: 'nr',
  node_id: 'step',
  status: 'failed',
  started_at: '2026-12-11T00:00:00Z',
  finished_at: '2026-12-11T00:00:00.025Z',
  input_json: { count: 1 },
  output_json: { user: { name: 'Alice' } },
  error: 'boom',
  trigger_source: 'node_debug'
};

describe('snapshot tree', () => {
  it('expands nested values on demand', async () => {
    const wrapper = mount(SnapshotTree, {
      props: { value: { user: { name: 'Alice' } }, schema: output },
      global
    });
    expect(wrapper.findAll('.tree-name').map(el => el.text())).toEqual(['用户']);
    const toggle = wrapper.get('.tree-toggle');
    expect(toggle.attributes('aria-expanded')).toBe('false');
    await toggle.trigger('click');
    expect(wrapper.findAll('.tree-name').map(el => el.text())).toEqual(['用户', '姓名']);
    expect(wrapper.get('.tree-toggle').attributes('aria-expanded')).toBe('true');
    expect(wrapper.text()).toContain('Alice');
    await wrapper.get('.tree-toggle').trigger('click');
    expect(wrapper.findAll('.tree-name').map(el => el.text())).toEqual(['用户']);
  });
});

describe('node snapshot', () => {
  it('shows only observed video stages and elapsed time, including in compact and legacy views', async () => {
    const video = { stage: 'queued', started_at: record.started_at, elapsed_ms: 12300, stage_elapsed_ms: 350 };
    const wrapper = mount(NodeSnapshot, {
      props: { nodeType: 'video.generate', record: { ...record, video }, meta: false },
      global
    });
    expect(wrapper.get('.code-tag').text()).toBe('queued');
    expect(wrapper.text()).toContain('12.3 s');
    expect(wrapper.text()).toContain('350 ms');
    expect(wrapper.text()).not.toContain('%');
    await wrapper.setProps({ record: { ...record, video: { ...video, stage: 'generating', stage_elapsed_ms: 0 } } });
    expect(wrapper.get('.code-tag').text()).toBe('generating');
    expect(wrapper.text()).toContain('0 ms');
    await wrapper.setProps({
      record: { ...record, video: { ...video, stage: 'expired', finished_at: record.finished_at } }
    });
    expect(wrapper.get('.code-tag').text()).toBe('expired');
    expect(wrapper.text()).not.toContain('workflow.stageElapsed');
    await wrapper.setProps({ record });
    expect(wrapper.find('.code-tag').exists()).toBe(false);
    expect(wrapper.text()).not.toContain('workflow.videoElapsed');
  });

  it('renders observed stage history with times, sanitized failure reason and the unknown-result hint', async () => {
    const video = {
      stage: 'unknown',
      started_at: '2026-12-15T10:12:00Z',
      finished_at: '2026-12-15T10:12:14Z',
      elapsed_ms: 14000,
      stage_elapsed_ms: 0,
      error_category: 'interrupted',
      history: [
        { stage: 'submitting', started_at: '2026-12-15T10:12:00Z', finished_at: '2026-12-15T10:12:02Z' },
        { stage: 'unknown', started_at: '2026-12-15T10:12:02Z', finished_at: '2026-12-15T10:12:14Z' }
      ]
    };
    const wrapper = mount(NodeSnapshot, {
      props: { nodeType: 'video.generate', record: { ...record, video }, meta: false },
      global
    });
    expect(wrapper.text()).toContain('workflow.videoError.interrupted');
    expect(wrapper.text()).toContain('workflow.videoUnknownHint');
    const items = wrapper.get('.stage-history').findAll('li');
    expect(items).toHaveLength(2);
    expect(items[0].text()).toContain('submitting');
    expect(items[0].text()).toContain('2026-12-15 10:12');
    expect(items[0].text()).toContain('2.0 s');
    expect(items[1].text()).toContain('12.0 s');
    expect(wrapper.text()).not.toContain('generating');
    expect(wrapper.text()).not.toContain('%');
    await wrapper.setProps({
      record: {
        ...record,
        video: { ...video, stage: 'cancelled', error_category: 'cancelled', history: video.history }
      }
    });
    expect(wrapper.text()).toContain('workflow.videoError.cancelled');
    expect(wrapper.text()).not.toContain('workflow.videoUnknownHint');
    await wrapper.setProps({
      record: {
        ...record,
        video: { stage: 'queued', started_at: record.started_at, elapsed_ms: 100, stage_elapsed_ms: 100 }
      }
    });
    expect(wrapper.find('.stage-history').exists()).toBe(false);
    expect(wrapper.text()).not.toContain('workflow.videoError');
  });

  it('marks the in-progress stage row without an end time or duration', () => {
    const video = {
      stage: 'generating',
      started_at: '2026-12-15T10:12:00Z',
      elapsed_ms: 5000,
      stage_elapsed_ms: 3000,
      history: [
        { stage: 'submitting', started_at: '2026-12-15T10:12:00Z', finished_at: '2026-12-15T10:12:02Z' },
        { stage: 'generating', started_at: '2026-12-15T10:12:02Z' }
      ]
    };
    const wrapper = mount(NodeSnapshot, {
      props: { nodeType: 'video.generate', record: { ...record, status: 'running', video }, meta: false },
      global
    });
    const items = wrapper.get('.stage-history').findAll('li');
    expect(items[1].text()).toContain('workflow.stageRunning');
    expect(items[1].text()).not.toContain('2026-12-15 10:12:14');
    expect(wrapper.text()).toContain('workflow.stageElapsed');
    expect(wrapper.text()).not.toContain('%');
  });

  it('distinguishes a short supplier response from incomplete storage', async () => {
    const output_json = { requested_count: 4, returned_count: 2, count: 2 };
    const wrapper = mount(NodeSnapshot, {
      props: { nodeType: 'image.generate', record: { ...record, status: 'succeeded', error: '', output_json } },
      global
    });
    expect(wrapper.text()).toContain('workflow.imageShortfall');
    await wrapper.setProps({ record: { ...record, output_json: { ...output_json, count: 1 } } });
    expect(wrapper.text()).not.toContain('workflow.imageShortfall');
    expect(wrapper.text()).toContain('boom');
  });

  it('shows why a skipped reference resolved to null in both snapshot modes', async () => {
    const path = '$nodes/detail/id';
    const wrapper = mount(NodeSnapshot, {
      props: { record: { ...record, skipped_sources: [path], input_json: { id: null } } },
      global
    });
    expect(wrapper.text()).toContain('workflow.sourceSkipped');
    expect(wrapper.get('code').text()).toBe(path);
    await wrapper.get('.mode-json').trigger('click');
    expect(wrapper.get('code').text()).toBe(path);
    expect(wrapper.findAll('pre')[0].text()).toContain('null');
  });
  it('puts the error first and shows status, source and duration badges with schema trees', () => {
    const wrapper = mount(NodeSnapshot, { props: { record, output }, global });
    const alert = wrapper.get('.alert');
    expect(alert.text()).toContain('boom');
    expect(wrapper.element.firstElementChild).toBe(alert.element);
    expect(wrapper.get('.code-tag').text()).toBe('failed');
    expect(wrapper.text()).toContain('workflow.nodeDebug');
    expect(wrapper.text()).toContain('25 ms');
    expect(wrapper.findAll('.tree-name').map(el => el.text())).toContain('用户');
    expect(wrapper.find('pre').exists()).toBe(false);
  });
  it('toggles structured and JSON views round-trip', async () => {
    const wrapper = mount(NodeSnapshot, { props: { record, output }, global });
    await wrapper.get('.mode-json').trigger('click');
    const blocks = wrapper.findAll('pre');
    expect(blocks).toHaveLength(2);
    expect(blocks[0].text()).toBe(writeJson(record.input_json, true));
    expect(blocks[1].text()).toBe(writeJson(record.output_json, true));
    expect(wrapper.find('.snapshot-tree').exists()).toBe(false);
    await wrapper.get('.mode-structured').trigger('click');
    expect(wrapper.find('pre').exists()).toBe(false);
    expect(wrapper.findAll('.snapshot-tree')).toHaveLength(2);
  });
  it('uses run headings, hides absent run output and keeps the segmented switch without meta badges', () => {
    const wrapper = mount(NodeSnapshot, {
      props: { record: { ...record, output_json: null }, level: 'run', meta: false },
      global
    });
    expect(wrapper.text()).toContain('workflow.input');
    expect(wrapper.text()).not.toContain('workflow.nodeInput');
    expect(wrapper.text()).not.toContain('workflow.runOutput');
    expect(wrapper.find('.code-tag').exists()).toBe(false);
    expect(wrapper.find('.mode-switch').exists()).toBe(true);
    expect(wrapper.get('.mode-structured').attributes('aria-pressed')).toBe('true');
    expect(wrapper.findAll('.snapshot-tree')).toHaveLength(1);
  });
  it('hides an empty run output object while keeping the run input tree', () => {
    const wrapper = mount(NodeSnapshot, {
      props: { record: { ...record, output_json: {} }, level: 'run', meta: false },
      global
    });
    expect(wrapper.text()).toContain('workflow.input');
    expect(wrapper.text()).not.toContain('workflow.runOutput');
    expect(wrapper.findAll('.snapshot-tree')).toHaveLength(1);
  });
});
