import { mount } from '@vue/test-utils';
import { NButton, NInput, NPopover, NTooltip } from 'naive-ui';
import { expect, it, vi } from 'vitest';
import { aggregateGroups } from '@/utils/workflow/aggregate';
import type { Values } from '@/utils/workflow/graph';
import Panel from '@/views/ai/workflow-editor/aggregate-panel.vue';
import Card from '@/views/ai/workflow-editor/node-card-fields.vue';
import Snapshot from '@/views/ai/workflow-editor/node-snapshot.vue';
import SourceSelect from '@/views/ai/workflow-editor/source-select.vue';
import SmartField from '@/views/ai/workflow-editor/smart-field.vue';
import { cardFields, pickerTree } from '@/views/ai/workflow-editor/labels';
import { aggregateCatalog as catalog, aggregateGraph } from './aggregate-fixture';
import { record } from './iteration-fixture';

vi.mock('@/locales', () => ({
  $t: (key: string, args?: Record<string, unknown>) => [key, ...Object.values(args ?? {})].join(' ')
}));
vi.mock('@iconify/vue', () => ({ Icon: { render: () => null } }));
const global = { components: { NButton, NInput, NPopover, NTooltip } };

it('edits ordered candidates, repairs a stale chip and adds/removes groups', async () => {
  const graph = aggregateGraph(),
    node = graph.nodes[2],
    sources = pickerTree(graph, catalog, node.id);
  const view = mount(Panel, { props: { graph, catalog, nodeId: node.id, value: node.config, sources }, global });
  async function sync() {
    await view.setProps({ value: view.emitted('change')!.at(-1)![0] as Values });
  }
  const rows = () => aggregateGroups(view.props('value'));
  await view.findAll('[aria-label="workflow.aggregateDown"]')[0].trigger('click');
  await sync();
  expect(rows()[0].sources).toEqual(['$nodes/accounts/items/0/id', '$nodes/detail/id']);
  await view.findAll('[aria-label="workflow.aggregateUp"]')[1].trigger('click');
  await sync();
  view.findAllComponents(SmartField)[0].vm.$emit('unbind');
  await sync();
  const picker = view.findAllComponents(SourceSelect)[0];
  expect(picker.props('options').map(o => o.key)).toEqual(['$nodes/accounts', '$nodes/detail']);
  picker.vm.$emit('update:value', '$nodes/accounts/items');
  await sync();
  expect(view.findAllComponents(SmartField)[1].props('binding')?.issue).toBe('workflow.bindingTypeMismatch');
  view.findAllComponents(SmartField)[1].vm.$emit('bind', '$nodes/detail/id');
  await sync();
  expect(view.findAllComponents(SmartField)[1].props('binding')?.issue).toBeUndefined();
  await view
    .findAll('button')
    .find(b => b.text() === 'workflow.aggregateAddGroup')!
    .trigger('click');
  await sync();
  expect(rows()).toHaveLength(3);
  view.findAllComponents(NInput)[2].vm.$emit('update:value', 'other');
  await sync();
  expect(rows()[2].name).toBe('other');
  await view.findAll('[aria-label="workflow.aggregateRemoveGroup"]')[2].trigger('click');
  await sync();
  expect(rows()).toHaveLength(2);
});
it('shows the first group and remaining count, and renders match/skip annotations on each snapshot row', () => {
  const graph = aggregateGraph();
  const card = mount(Card, { props: { ...cardFields(graph.nodes[2], catalog, graph), aggregate: true }, global });
  expect(card.get('.field-name').text()).toBe('workflow.aggregateSummary username 2');
  expect(card.get('.field-more').text()).toBe('workflow.cardMore 1');
  expect(card.get('.card-inputs').text()).not.toContain('$nodes');
  const view = mount(Snapshot, {
    props: {
      nodeType: 'aggregate',
      meta: false,
      record: record('merge', {
        input_json: [
          { name: 'username', matched: 2, skipped: [1] },
          { name: 'list', matched: null, skipped: [] }
        ]
      })
    },
    global: { ...global, stubs: { NSpace: { template: '<div><slot /></div>' } } }
  });
  expect(view.text()).toContain('username · workflow.aggregateMatched 2 · workflow.aggregateSkipped 1');
  expect(view.text()).toContain('list · workflow.aggregateAllNull');
});
