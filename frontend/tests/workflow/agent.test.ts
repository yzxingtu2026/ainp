import { nextTick } from 'vue';
import { mount } from '@vue/test-utils';
import {
  NAlert,
  NButton,
  NForm,
  NFormItem,
  NInputNumber,
  NModal,
  NPopover,
  NRadioButton,
  NRadioGroup,
  NSpace,
  NTooltip
} from 'naive-ui';
import { describe, expect, it, vi } from 'vitest';
import AppSelect from '@/components/common/app-select.vue';
import type { AgentCatalog, Catalog } from '@/service/api/workflows';
import { duplicateNode, fromCanvas, readJson, toCanvas, writeJson } from '@/utils/workflow/graph';
import type { Graph, Values } from '@/utils/workflow/graph';
import { agentInput, agentIssue, switchAgentMode } from '@/views/ai/workflow-editor/agent';
import AgentPanel from '@/views/ai/workflow-editor/agent-panel.vue';
import AgentOptions from '@/views/ai/workflow-editor/agent-options.vue';
import SchemaForm from '@/views/ai/workflow-editor/schema-form.vue';
import { validDraft } from '@/views/ai/workflow-editor/catalog';

vi.mock('@/locales', () => ({ $t: (key: string) => key }));
vi.mock('@iconify/vue', () => ({ Icon: { render: () => null } }));
const global = {
  components: {
    NAlert,
    NForm,
    NFormItem,
    NButton,
    NInputNumber,
    NModal,
    NPopover,
    NRadioGroup,
    NRadioButton,
    NSpace,
    NTooltip
  }
};
const agent: AgentCatalog = {
  models: [
    { alias: 'plain', display_name: '纯文本', tools: false, max_temperature: 2, max_output_tokens: 512, efforts: {} },
    {
      alias: 'advanced',
      display_name: '推理',
      tools: true,
      max_temperature: 1,
      max_output_tokens: 4096,
      efforts: { off: 1, low: 1025, medium: 2049 }
    }
  ],
  releases: [
    { code: 'helper', name: '助手', version: 3 },
    { code: 'helper', name: '助手', version: 1 }
  ],
  tools: [{ key: 'builtin:test.lookup', title: '查找' }]
};
const args = {
  type: 'object',
  properties: { model_alias: { type: 'string', title: '语言模型' }, message: { type: 'string', title: '用户消息' } }
};
const catalog: Catalog = {
  agent,
  actions: [],
  node_types: [
    {
      id: 'agent',
      title: '智能体',
      category: 'action',
      config_schema: { type: 'object', properties: { arguments: args } },
      output_schema: { type: 'object' }
    }
  ]
};
const custom = {
  mode: 'custom',
  arguments: { model_alias: 'advanced', message: '第一段\n\n${$input}\n' },
  system_prompt: '系统\n  规则\n',
  tools: ['builtin:test.lookup'],
  reasoning_effort: 'off',
  temperature: 0,
  max_output_tokens: 256
};

describe('workflow agent mode and capability projection', () => {
  it('keeps a portable custom config through reload and independent copies', () => {
    const graph: Graph = {
      schema_version: 1,
      nodes: [{ id: 'a', type: 'agent', position: { x: 1, y: 2 }, config: custom }],
      edges: []
    };
    const { nodes, edges } = toCanvas(readJson(writeJson(graph)) as Graph);
    const copy = duplicateNode(nodes[0], '智能体', ' 副本');
    const reloaded = fromCanvas([...nodes, copy], edges);
    expect(reloaded.nodes.map(n => n.config)).toEqual([custom, custom]);
    expect(validDraft(reloaded, catalog)).toBe(true);
    expect(copy.data.config.tools).not.toBe(nodes[0].data.config.tools);
    const reference = switchAgentMode(
      { ...custom, mapping: { message: '$input', model_alias: '$input/model' } },
      'reference'
    );
    expect(reference).toEqual({
      mode: 'reference',
      arguments: { message: custom.arguments.message },
      mapping: { message: '$input' }
    });
    expect(
      switchAgentMode(
        { ...reference, agent_code: 'helper', agent_version: 1, reference_tools: [], message_template: '{{message}}' },
        'custom'
      )
    ).toEqual({ ...reference, mode: 'custom' });
  });
  it('keeps old releases fixed and separates instructions from variable editing', async () => {
    const value = {
      agent_code: 'helper',
      agent_version: 1,
      message_template: '任务 {{message}}',
      arguments: { message: 'input' }
    };
    const panel = mount(AgentPanel, { global, props: { value, catalog } });
    expect(panel.getComponent(AppSelect).props('value')).toBe(1);
    expect(panel.text()).toContain('workflow.agentLegacyTimeout');
    expect(panel.findAll('.smart-insert')).toHaveLength(0);
    expect(panel.findAll('.smart-expand')).toHaveLength(2);
    panel.getComponent(AppSelect).vm.$emit('update:value', 0);
    expect(panel.emitted('change')?.at(-1)).toEqual([{ ...value, agent_version: 3 }]);
    panel.getComponent(NRadioGroup).vm.$emit('update:value', 'custom');
    expect(panel.emitted('change')?.at(-1)).toEqual([{ mode: 'custom', arguments: value.arguments }]);
    await panel.setProps({ value: custom });
    const editor = panel.get('.template-editor').element;
    editor.textContent = 'A\n\nB\n';
    await panel.get('.template-editor').trigger('input');
    expect(panel.emitted('change')?.at(-1)).toEqual([{ ...custom, system_prompt: 'A\n\nB\n' }]);
    const form = mount(SchemaForm, {
      global,
      props: {
        schema: agentInput(custom, args, agent),
        value: custom.arguments,
        sources: [{ key: '$input', label: '输入' }]
      }
    });
    await nextTick();
    expect(form.getComponent(AppSelect).props('value')).toBe(1);
    expect(form.get('.template-editor.multiline').text()).toContain('第一段');
    expect(form.find('.smart-insert').exists()).toBe(true);
    expect(form.find('.template-chip').exists()).toBe(true);
  });
  it('supports disabling tools, changing alias and checking dynamic values as one combination', () => {
    const panel = mount(AgentOptions, { global, props: { value: custom, catalog: agent } });
    const tools = panel.findAllComponents(AppSelect).at(-1)!;
    expect(tools.props('value')).toEqual(custom.tools);
    tools.vm.$emit('update:value', []);
    const cleared = panel.emitted('change')?.at(-1)?.[0] as Values;
    expect(cleared.tools).toBeUndefined();
    expect(cleared.temperature).toBe(0);
    const dynamic = { ...custom, mapping: { model_alias: '$input/model' } };
    expect(agentInput(dynamic, args, agent).properties?.model_alias.generation?.dynamic).toBe(true);
    expect(agentIssue(dynamic, agent)).toBeUndefined();
    expect(agentIssue({ ...dynamic, temperature: 1.5 }, agent)).toBe('workflow.agentInvalidOptions');
    expect(agentIssue({ ...custom, arguments: { model_alias: 'plain' } }, agent)).toBe('workflow.agentInvalidTools');
    expect(agentIssue({ ...custom, top_p: 0 }, agent)).toBe('workflow.agentInvalidOptions');
    expect(agentIssue({ ...custom, tools: ['unknown'] }, agent)).toBe('workflow.agentInvalidTools');
    expect(agentIssue({ ...custom, reasoning_effort: 'low' }, agent)).toBe('workflow.agentInvalidOptions');
    expect(agentIssue({ ...custom, system_prompt: '${$input}' }, agent)).toBe('workflow.agentFixed');
    expect(agentIssue({ ...custom, agent_code: 'helper' }, agent)).toBe('workflow.agentMismatch');
    expect(agentIssue({ agent_code: 'helper', agent_version: 2 }, agent)).toBe('workflow.agentMissing');
    expect(agentIssue({ ...custom, arguments: { model_alias: 'removed' } }, agent)).toBe('workflow.agentModelRequired');
  });
});
