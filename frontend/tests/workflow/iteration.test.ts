import { mount } from '@vue/test-utils';
import { expect, it, vi } from 'vitest';
import Timeline from '@/views/ai/workflow-editor/iteration-timeline.vue';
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
