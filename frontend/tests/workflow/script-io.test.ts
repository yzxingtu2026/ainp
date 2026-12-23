import { nextTick } from 'vue';
import { mount } from '@vue/test-utils';
import {
  NAlert,
  NButton,
  NForm,
  NFormItem,
  NInput,
  NInputNumber,
  NPopover,
  NSpace,
  NSwitch,
  NTag,
  NTooltip
} from 'naive-ui';
import { expect, it, vi } from 'vitest';
import type { Graph, Values } from '@/utils/workflow/graph';
import { bindingIssue, describe, endOutputSchema, pathSchema, validDraft } from '@/views/ai/workflow-editor/catalog';
import { pickerTree, searchPicker } from '@/views/ai/workflow-editor/labels';
import ScriptPanel from '@/views/ai/workflow-editor/script-panel.vue';
import SourceCascade from '@/views/ai/workflow-editor/source-cascade.vue';
import AgentOutput from '@/views/ai/workflow-editor/agent-output.vue';
import { catalog as base, child } from './iteration-fixture';

vi.mock('@/locales', () => ({ $t: (key: string) => key }));
vi.mock('@iconify/vue', () => ({ Icon: { render: () => null } }));
vi.mock('monaco-editor/esm/vs/editor/editor.api', () => ({
  editor: {
    create: () => ({ onDidChangeModelContent: vi.fn(), getModel: vi.fn(), dispose: vi.fn(), updateOptions: vi.fn() })
  }
}));
vi.mock('monaco-editor/esm/vs/basic-languages/javascript/javascript.contribution', () => ({}));
vi.mock('monaco-editor/esm/vs/basic-languages/python/python.contribution', () => ({}));

const schema = {
  type: 'object',
  properties: {
    arguments: { type: 'object' },
    mapping: { type: 'object' },
    output_schema: { type: 'object' },
    source: { type: 'string' }
  }
};
const catalog = {
  ...base,
  node_types: [
    ...base.node_types,
    { id: 'script', title: 'Script', category: 'action', config_schema: schema, output_schema: { type: 'object' } }
  ]
};
const config = {
  language: 'python',
  source: 'print("${$nodes/unreachable/path}")',
  arguments: { msg: '${HOME} / ', n: '${$nodes/removed/n}' },
  mapping: { n: '$input/n' }
};

it('mixes an argument literal with a picked reference and edits output without adding agent options', async () => {
  const view = mount(ScriptPanel, {
    props: { schema, value: config, sources: [{ key: '$input/n', type: 'integer', label: 'Count' }] },
    global: {
      components: {
        NAlert,
        NButton,
        NForm,
        NFormItem,
        NInput,
        NInputNumber,
        NPopover,
        NSpace,
        NSwitch,
        NTag,
        NTooltip
      },
      stubs: {
        NModal: true,
        NRadioGroup: true,
        NRadioButton: true,
        NPopover: { template: '<div><slot name="trigger"/><slot/></div>' },
        NSelect: true
      }
    }
  });
  const last = () => view.emitted('change')!.at(-1)![0] as Values;
  expect(view.text()).toContain('from ainp_io import arguments');
  const args = view.get('[data-field-key="arguments"]');
  expect(args.findAll('.smart-insert')).toHaveLength(2);
  expect(view.get('[data-field-key="mapping"]').find('.smart-insert').exists()).toBe(false);
  await nextTick();
  const first = args.get('.template-editor');
  expect(first.text()).toContain('${HOME}');
  await args.get('.smart-insert').trigger('click');
  args.getComponent(SourceCascade).vm.$emit('select', '$input/n');
  expect(last().arguments).toMatchObject({ msg: expect.stringContaining('${$input/n}') });
  expect((last().arguments as Values).msg).toContain('${HOME}');
  expect(last().mapping).toEqual(config.mapping);
  await view.setProps({ value: last() });
  const output = view.getComponent(AgentOutput);
  await output.get('textarea').setValue('{"total":16}');
  await output.getComponent(NButton).trigger('click');
  expect(last().output_schema).toMatchObject({
    type: 'object',
    required: ['total'],
    properties: { total: { type: 'integer' } }
  });
  expect(last()).not.toHaveProperty('output_mode');
  await view.setProps({ value: last() });
  expect(output.text()).toContain('total');
  await output.get('.json-source textarea').setValue('{"type":"object","properties":{"optional":{"type":"string"}}}');
  expect(last().output_schema).toEqual({ type: 'object', properties: { optional: { type: 'string' } } });
  await view.setProps({ value: last(), disabled: true });
  expect(output.get('.json-source textarea').attributes('disabled')).toBeDefined();
  view.unmount();
});

it('projects declared script fields into the picker and validates only effective argument templates', () => {
  const calc = child('calc', 'script');
  const end = child('end', 'end');
  const path = '$nodes/calc/total';
  calc.config = {
    ...config,
    output_schema: {
      type: 'object',
      properties: { total: { type: 'integer', title: 'Sum' } },
      additionalProperties: false
    }
  };
  end.config = { mapping: { result: path } };
  const graph: Graph = {
    schema_version: 1,
    nodes: [child('start', 'trigger.manual'), calc, end],
    edges: [
      { source: 'start', target: 'calc' },
      { source: 'calc', target: 'end' }
    ],
    sandbox: { nodes: ['calc'], actions: [] }
  };
  expect(validDraft(graph, catalog)).toBe(true);
  expect(describe(calc, catalog).output?.properties?.total.type).toBe('integer');
  expect(pathSchema(graph, catalog, path)?.type).toBe('integer');
  expect(endOutputSchema(graph, catalog)?.properties?.result.type).toBe('integer');
  expect(searchPicker(pickerTree(graph, catalog, 'end'), 'Sum').some(o => o.key === path)).toBe(true);
  expect(bindingIssue(graph, catalog, 'end', path + '/child')).toBe('workflow.bindingFieldMissing');
  expect(bindingIssue(graph, catalog, 'end', '$nodes/calc/removed')).toBe('workflow.bindingFieldMissing');
  delete calc.config.output_schema;
  expect(bindingIssue(graph, catalog, 'end', '$nodes/calc/removed')).toBeUndefined();
  delete calc.config.mapping;
  expect(validDraft(graph, catalog)).toBe(false);
});
