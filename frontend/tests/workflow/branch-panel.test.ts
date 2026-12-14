import { mount } from '@vue/test-utils';
import { NButton, NInput, NInputNumber, NPopover, NSwitch, NTooltip } from 'naive-ui';
import { expect, it, vi } from 'vitest';
import AppSelect from '@/components/common/app-select.vue';
import BranchPanel from '@/views/ai/workflow-editor/branch-panel.vue';
import SmartField from '@/views/ai/workflow-editor/smart-field.vue';
import { bindPlan } from '@/views/ai/workflow-editor/binding';
import type { Graph, Values } from '@/utils/workflow/graph';

vi.mock('@/locales', () => ({
  $t: (key: string, params?: Record<string, unknown>) =>
    key === 'workflow.branchPreview' ? String(params?.conditions) : key
}));
vi.mock('@iconify/vue', () => ({ Icon: { render: () => null } }));

const graph: Graph = {
  schema_version: 1,
  nodes: [
    { id: 'source', type: 'action', name: '订单', config: {}, position: { x: 0, y: 0 } },
    { id: 'gate', type: 'branch', config: { condition: '$input/paid' }, position: { x: 0, y: 0 } }
  ],
  edges: []
};
function panel() {
  return mount(BranchPanel, {
    props: {
      value: graph.nodes[1].config,
      nodeId: 'gate',
      graph,
      catalog: { actions: [], node_types: [] },
      sources: []
    },
    global: { components: { NButton, NInput, NInputNumber, NPopover, NSwitch, NTooltip } }
  });
}
it('edits legacy rows, operator arity, match mode, typed literals and variable references', async () => {
  const view = panel();
  async function sync() {
    await view.setProps({ value: view.emitted('change')!.at(-1)![0] as Values });
  }
  expect(view.findAll('fieldset')).toHaveLength(1);
  expect(view.getComponent(SmartField).props('binding')?.label).toContain('paid');
  expect(view.find('.right').exists()).toBe(false);
  await view.get('.add').trigger('click');
  await sync();
  view.findAllComponents(AppSelect)[0].vm.$emit('update:value', 'any');
  await sync();
  expect(view.props('value').match).toBe('any');
  view.findAllComponents(AppSelect)[1].vm.$emit('update:value', 'gt');
  await sync();
  expect(view.findComponent(NInputNumber).exists()).toBe(true);
  view.getComponent(NInputNumber).vm.$emit('update:value', 100);
  await sync();
  expect((view.props('value').rules as Values[])[0].right).toBe(100);
  view.get('.right').getComponent(AppSelect).vm.$emit('update:value', 'ref');
  await sync();
  view.get('.right').getComponent(SmartField).vm.$emit('bind', '$input/expected');
  await sync();
  expect((view.props('value').rules as Values[])[0].right).toEqual({ path: '$input/expected' });
  view.findAllComponents(AppSelect)[1].vm.$emit('update:value', 'empty');
  await sync();
  expect(view.find('.right').exists()).toBe(false);
  expect((view.props('value').rules as Values[])[0]).not.toHaveProperty('right');
  await view.findAll('.remove')[1].trigger('click');
  await sync();
  expect(view.findAll('fieldset')).toHaveLength(1);
  expect(view.get('.remove').attributes('disabled')).toBeDefined();
  await view.setProps({ value: { match: 'all', rules: Array(16).fill({ left: '$input', operator: 'empty' }) } });
  expect(view.get('.add').attributes('disabled')).toBeDefined();
});
it('exposes a left operand to the canvas drag handler and reflects its bound name', async () => {
  const view = panel();
  const { bindKey, bindNode } = view.get<HTMLElement>('[data-bind-key]').element.dataset;
  const plan = bindPlan(graph, '$nodes/source/amount', { nodeId: bindNode!, key: bindKey! });
  if (!plan.ok || !('config' in plan)) throw Error('drop rejected');
  expect(plan.edge?.target).toBe('gate');
  await view.setProps({ value: plan.config, graph: { ...graph, edges: [plan.edge!] } });
  expect(view.get('.smart-chip').text()).toContain('订单 · amount');
  expect(view.get('.preview').text()).toContain('订单 · amount');
});

it('shows the template picker only for the literal text operand and uses labels in the preview', async () => {
  const view = panel();
  await view.setProps({
    sources: [{ key: '$input', label: '运行输入', type: 'object' }],
    value: { rules: [{ left: '$input/name', operator: 'eq', right: '前缀${$input/expected}' }] }
  });
  expect(view.findAll('.smart-insert')).toHaveLength(1);
  expect(view.get('.right .template-chip').text()).toContain('expected');
  expect(view.get('.preview').text()).not.toContain('$input');
  await view.setProps({
    value: { rules: [{ left: '$input/name', operator: 'eq', right: { path: '$input/expected' } }] }
  });
  expect(view.find('.smart-insert').exists()).toBe(false);
});
