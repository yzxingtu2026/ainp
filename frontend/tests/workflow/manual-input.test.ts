import { mount } from '@vue/test-utils';
import { NButton, NForm, NFormItem, NInput, NInputNumber, NSwitch } from 'naive-ui';
import { expect, it, vi } from 'vitest';
import { manualInput, validManualInput } from '@/utils/workflow/manual-input';
import type { Graph, Values } from '@/utils/workflow/graph';
import { bindingIssue, describe, pathSchema } from '@/views/ai/workflow-editor/catalog';
import { bindingLabel, pickerTree } from '@/views/ai/workflow-editor/labels';
import RunInput from '@/views/ai/workflow-editor/run-input.vue';
import ManualPanel from '@/views/ai/workflow-editor/manual-trigger-panel.vue';

vi.mock('@/locales', () => ({ $t: (key: string) => key }));
vi.mock('@iconify/vue', () => ({ Icon: { render: () => null } }));
const catalog = { actions: [], node_types: [] };
const contract = {
  type: 'object',
  properties: { name: { type: 'string', title: '姓名' }, count: { type: 'integer', title: '数量', default: 0 } },
  required: ['name']
};
const graph: Graph = {
  schema_version: 1,
  edges: [],
  nodes: [{ id: 'start', type: 'trigger.manual', position: { x: 0, y: 0 }, config: { input_schema: contract } }]
};
const global = { components: { NButton, NForm, NFormItem, NInput, NInputNumber, NSwitch } };

it('derives output and picker fields from the same input contract', () => {
  expect(validManualInput(contract)).toBe(true);
  expect(manualInput(graph)).toEqual(contract);
  expect(describe(graph.nodes[0], catalog).output).toEqual(contract);
  expect(pickerTree(graph, catalog, 'end')[0].children?.map(field => field.label)).toEqual(['姓名', '数量']);
  expect(bindingLabel(graph, catalog, '$input/name')).toContain('姓名');
  expect(pathSchema(graph, catalog, '$nodes/start/count')).toEqual(contract.properties.count);
  expect(bindingIssue(graph, catalog, 'end', '$input/missing')).toBe('workflow.bindingFieldMissing');
  expect(bindingIssue(graph, catalog, 'end', '$input/name', { type: 'integer' })).toBe('workflow.bindingTypeMismatch');
});

it('prefills a zero default, gates missing fields and malformed JSON, and switches back losslessly', async () => {
  const view = mount(RunInput, { global, props: { catalog, contract, value: { input: {} } } });
  expect(view.emitted('change')?.at(-1)).toEqual([{ input: { count: 0 } }]);
  await view.setProps({ value: { input: { count: 0 } } });
  expect(view.emitted('valid')?.at(-1)).toEqual([false]);
  expect(view.find('[role=alert]').exists()).toBe(true);
  await view.setProps({ value: { input: { count: 0, name: '李' } } });
  expect(view.emitted('valid')?.at(-1)).toEqual([true]);
  await view.get('.mode-json').trigger('click');
  await view.get('textarea').setValue('{');
  expect(view.emitted('valid')?.at(-1)).toEqual([false]);
  await view.get('textarea').setValue('{"name":"李","count":0}');
  await view.get('.mode-structured').trigger('click');
  expect(view.emitted('valid')?.at(-1)).toEqual([true]);
});

it('keeps duplicate names from replacing fields and clears the contract when the last field is removed', async () => {
  const panel = mount(ManualPanel, { global, props: { value: { input_schema: contract } } });
  await panel.get('.field-head input').setValue('count');
  expect(panel.get('[role=alert]').text()).toContain('manualKeyInvalid');
  expect(panel.emitted('change')).toBeUndefined();
  await panel.get('button[aria-label="common.delete"]').trigger('click');
  const next = panel.emitted('change')!.at(-1)![0] as Values;
  await panel.setProps({ value: next });
  await panel.get('button[aria-label="common.delete"]').trigger('click');
  expect(panel.emitted('change')?.at(-1)).toEqual([{}]);
});

it('disables the field name input in readonly mode', () => {
  const panel = mount(ManualPanel, { global, props: { value: { input_schema: contract }, disabled: true } });
  expect((panel.get('.field-head input').element as HTMLInputElement).disabled).toBe(true);
});
