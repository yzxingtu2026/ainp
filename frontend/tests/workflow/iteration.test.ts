import { mount } from '@vue/test-utils';
import { expect, it, vi } from 'vitest';
import Timeline from '@/views/ai/workflow-editor/iteration-timeline.vue';
import IterationPanel from '@/views/ai/workflow-editor/iteration-panel.vue';
import AppSelect from '@/components/common/app-select.vue';
import { pickerTree } from '@/views/ai/workflow-editor/labels';
import { scopedBody } from '@/views/ai/workflow-editor/catalog';
import { bodyOf } from '@/utils/workflow/iteration';
import { catalog, child, example, record } from './iteration-fixture';

vi.mock('@/locales', () => ({
  $t: (key: string, params?: Record<string, unknown>) => [key, ...Object.values(params ?? {})].join(' ')
}));

it('offers scoped item fields and index in the body and aggregated array items in the outer cascade', () => {
  const graph = example(),
    loop = graph.nodes[2],
    body = scopedBody(graph, loop, catalog);
  const tree = pickerTree(body, catalog, 'detail');
  expect(tree.map(o => o.key)).toEqual(['$item', '$index']);
  expect(tree[0].children?.[0]).toMatchObject({ key: '$item/id', label: 'Account ID' });
  const outer = pickerTree(graph, catalog, 'end');
  expect(outer.find(o => o.key === '$nodes/loop')?.children?.[0].children?.[0].key).toBe('$nodes/loop/details/0');
});
it('edits loop output modes in the mounted panel', async () => {
  const graph = example();
  const wrapper = mount(IterationPanel, {
    props: { graph, node: graph.nodes[2], catalog },
    global: {
      stubs: {
        NFormItem: { template: '<div><slot /></div>' },
        NInputNumber: true,
        NRadioGroup: true,
        NRadioButton: true,
        NAlert: true,
        SmartField: true,
        EndPanel: true,
        AppSelect: true
      }
    }
  });
  wrapper.findComponent(AppSelect).vm.$emit('update:value', 'first_non_null');
  expect(wrapper.emitted('change')?.at(-1)?.[0]).toMatchObject({ output_modes: { details: 'first_non_null' } });
});
it('shows collapsed per-round records and distinguishes a control placeholder from a completed round', async () => {
  const loop = example().nodes[2];
  bodyOf(loop.config).nodes.push(child('stop', 'iteration.break'));
  const parent = record('loop', {
    input_json: { executed: 2, input_length: 3 },
    output_json: { details: [null, null] }
  });
  const records = [
    record('detail', { parent_run_id: parent.id, item_index: 0 }),
    record('stop', { parent_run_id: parent.id, item_index: 1 })
  ];
  const wrapper = mount(Timeline, {
    props: { parent, records, node: loop, catalog },
    global: { stubs: { NTag: { template: '<span><slot /></span>' }, NodeSnapshot: true } }
  });
  expect(wrapper.get('details').attributes('open')).toBeUndefined();
  const timeline = wrapper.get<HTMLDetailsElement>('details');
  timeline.element.open = true;
  await timeline.trigger('toggle');
  const rounds = wrapper.findAll('.round');
  expect(rounds).toHaveLength(2);
  expect(rounds[0].text()).not.toContain('workflow.iterationPlaceholder');
  expect(rounds[1].text()).toContain('workflow.iterationPlaceholder workflow.iterationBroken');
  (rounds[1].element as HTMLDetailsElement).open = true;
  await rounds[1].trigger('toggle');
  expect(rounds[1].get('details').get('summary').text()).toContain('iteration.break');
});

it('labels cancelled and unexecuted rounds and forwards media events from round snapshots', async () => {
  const loop = example().nodes[2];
  const parent = record('loop', { status: 'cancelled', input_json: { executed: 3, input_length: 9 } });
  const records = [
    record('detail', { parent_run_id: parent.id, item_index: 0 }),
    record('detail', { parent_run_id: parent.id, item_index: 1, status: 'cancelled' })
  ];
  const snapshotStub = {
    props: ['record', 'nodeType'],
    emits: ['copy', 'preview'],
    template: '<button class="snapshot-media" @click="$emit(\'preview\', \'attachment-id\')">media</button>'
  };
  const wrapper = mount(Timeline, {
    props: { parent, records, node: loop, catalog },
    global: { stubs: { NTag: { template: '<span><slot /></span>' }, NodeSnapshot: snapshotStub } }
  });
  const timeline = wrapper.get<HTMLDetailsElement>('details');
  timeline.element.open = true;
  await timeline.trigger('toggle');
  const rounds = wrapper.findAll('.round');
  expect(rounds).toHaveLength(3);
  expect(rounds[1].text()).toContain('workflow.statusCancelled');
  expect(rounds[2].text()).toContain('workflow.iterationPending');
  (rounds[0].element as HTMLDetailsElement).open = true;
  await rounds[0].trigger('toggle');
  const row = rounds[0].get('details');
  (row.element as HTMLDetailsElement).open = true;
  await row.trigger('toggle');
  await row.get('.snapshot-media').trigger('click');
  expect(wrapper.emitted('preview')?.[0]).toEqual(['attachment-id']);
});
