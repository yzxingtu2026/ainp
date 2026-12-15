import { readFileSync } from 'node:fs';
import { mount } from '@vue/test-utils';
import { NAlert, NButton, NFormItem, NInput, NInputNumber, NRadioButton, NRadioGroup } from 'naive-ui';
import { describe, expect, it, vi } from 'vitest';
import AppSelect from '@/components/common/app-select.vue';
import { fromCanvas, matches, readJson, toCanvas, writeJson } from '@/utils/workflow/graph';
import type { Graph, Values } from '@/utils/workflow/graph';
import { inferAgentOutput, outputDefinition } from '@/views/ai/workflow-editor/agent-output';
import { agentIssue, switchAgentMode } from '@/views/ai/workflow-editor/agent';
import AgentOutput from '@/views/ai/workflow-editor/agent-output.vue';
import SourceCascade from '@/views/ai/workflow-editor/source-cascade.vue';
import OutputSchemaTree from '@/views/ai/workflow-editor/output-schema-tree.vue';
import {
  bindingIssue,
  describe as describeNode,
  endOutputSchema,
  pathSchema,
  scopedBody
} from '@/views/ai/workflow-editor/catalog';
import { pickerTree, searchPicker } from '@/views/ai/workflow-editor/labels';
import { catalog as base } from './iteration-fixture';

vi.mock('@/locales', () => ({ $t: (key: string) => key }));
vi.mock('@iconify/vue', () => ({ Icon: { render: () => null } }));
const global = { components: { NAlert, NButton, NFormItem, NInput, NInputNumber, NRadioButton, NRadioGroup } };
const scenes = readFileSync('../platform/tests/testdata/workflow/agent-scenes.json', 'utf8');
function graph() {
  return readJson(readFileSync('../platform/tests/testdata/workflow/agent-storyboard.json', 'utf8')) as Graph;
}
const catalog = {
  ...base,
  node_types: [
    ...base.node_types,
    {
      id: 'agent',
      title: '智能体',
      category: 'action',
      config_schema: {},
      output_schema: {
        type: 'object',
        properties: {
          text: { type: 'string', title: '末轮文本' },
          structured: { title: '结构化结果' },
          usage: { type: 'object', title: '用量' },
          agent_run_id: { type: 'string', title: '智能体运行标识' }
        }
      }
    }
  ]
};
const path = '$nodes/director/structured/scenes';

describe('agent output', () => {
  it('derives a closed reusable contract without retaining example data', () => {
    const schema = inferAgentOutput(scenes);
    expect(schema).toEqual(graph().nodes[1].config.output_schema);
    expect(writeJson(schema)).not.toContain('咖啡杯');
    expect(matches(schema, readJson(scenes))).toBe(true);
    expect(matches(schema, { title: '另一个标题', total_duration: 0, scenes: [] })).toBe(true);
    expect(matches(schema, { title: 'x', total_duration: 0, scenes: [], unexpected: true })).toBe(false);
    expect(
      inferAgentOutput('{"x":[{"nested":{"ratio":1}},{"nested":{"ratio":0.5}}]}').properties?.x.items?.properties
        ?.nested.properties?.ratio.type
    ).toBe('number');
    const reference = {
      ...switchAgentMode(graph().nodes[1].config, 'reference'),
      agent_code: 'director',
      agent_version: 1
    };
    expect(agentIssue(reference)).toBeUndefined();
    expect(reference).toMatchObject({ output_schema: schema });
    expect(agentIssue({ ...reference, output_schema: { ...schema, required: [] } })).toBe(
      'workflow.agentInvalidOutput'
    );
    expect(agentIssue({ ...reference, output_mode: 'text' })).toBe('workflow.agentInvalidOutput');
  });
  it.each([
    ['{"scenes":[]}', '$.scenes', 'agentEmpty'],
    ['{"x":[{"y":null}]}', '$.x[0].y', 'agentNull'],
    ['{"x":[true,1]}', '$.x[1]', 'agentMixed'],
    ['{"x":[{"y":1},{"z":1}]}', '$.x[1].y', 'agentMixed'],
    ['{"a":{"b":1,"\\u0062":1}}', '$.a.b', 'agentDuplicate'],
    ['{"x":1,}', '1:', 'agentJSON'],
    ['{"x":/*no*/1}', '1:', 'agentJSON'],
    ['{}', '$', 'agentObject']
  ])('reports example problem at %s', (sample, location, reason) => {
    expect(() => inferAgentOutput(sample)).toThrow(location);
    expect(() => inferAgentOutput(sample)).toThrow(reason);
  });
  it('applies and edits the field type, reopens, then clears stale fields in text mode', async () => {
    const panel = mount(AgentOutput, { global, props: { value: { output_mode: 'structured' } } });
    await panel.get('textarea').setValue('{"scenes":[]}');
    await panel.getComponent(NButton).trigger('click');
    expect(panel.text()).toContain('$.scenes');
    expect(panel.emitted('change')).toBeUndefined();
    await panel.get('textarea').setValue(scenes);
    await panel.getComponent(NButton).trigger('click');
    const last = () => panel.emitted('change')!.at(-1)![0] as Values;
    await panel.setProps({ value: last() });
    const row = panel.findAll('.output-field').find(r => r.text().includes('scenes[].duration'))!;
    row.getComponent(AppSelect).vm.$emit('update:value', 'number');
    const reopened = readJson(writeJson(last())) as Values;
    expect(outputDefinition(reopened)?.properties?.scenes.items?.properties?.duration.type).toBe('number');
    await panel.setProps({ value: reopened });
    panel.getComponent(NRadioGroup).vm.$emit('update:value', 'text');
    expect(last()).toEqual({ output_mode: 'text' });
  });
  it('projects the persisted definition before execution into both cascades, end mapping and output tree', async () => {
    const canvas = toCanvas(graph());
    const g = fromCanvas(canvas.nodes, canvas.edges);
    const [, director, loop, end] = g.nodes;
    const sources = pickerTree(g, catalog, loop.id);
    expect(searchPicker(sources, 'scenes').some(o => o.key === path)).toBe(true);
    const picker = mount(SourceCascade, { global, props: { options: sources } });
    await picker.get('[aria-label="智能体"]').trigger('click');
    await picker.get('[aria-label="结构化结果"]').trigger('click');
    await picker
      .findAll('.cascade-label')
      .find(b => b.text() === '分镜列表')!
      .trigger('click');
    expect(picker.emitted('select')?.[0]).toEqual([path]);
    const body = scopedBody(g, loop, catalog);
    const item = mount(SourceCascade, { global, props: { options: pickerTree(body, catalog, 'draw') } });
    await item.get('.cascade-expand').trigger('click');
    for (const [name, key] of [
      ['画面提示词', 'image_prompt'],
      ['运镜提示词', 'video_prompt'],
      ['时长', 'duration']
    ]) {
      await item
        .findAll('.cascade-label')
        .find(b => b.text() === name)!
        .trigger('click');
      expect(item.emitted('select')?.at(-1)).toEqual(['$item/' + key]);
    }
    expect(pathSchema(g, catalog, path + '/2/duration')?.type).toBe('integer');
    expect(bindingIssue(body, catalog, 'draw', '$item/gone')).toBe('workflow.bindingFieldMissing');
    expect(bindingIssue(body, catalog, 'draw', path)).toBeTruthy();
    expect(bindingIssue(g, catalog, loop.id, '$item/duration')).toBeTruthy();
    end.config.mapping = { second: path + '/1/duration', all: path };
    expect(endOutputSchema(g, catalog)?.properties?.second.type).toBe('integer');
    const tree = mount(OutputSchemaTree, {
      props: { nodeId: director.id, schema: describeNode(director, catalog, g).output }
    });
    for (let i = 0; i < 3; i++) await tree.findAll('.tree-toggle')[i].trigger('click');
    await tree
      .findAll('.tree-label')
      .find(el => el.attributes('title') === path + '/0/duration')!
      .trigger('click');
    expect(tree.emitted('copy')?.[0]).toEqual([path + '/0/duration']);
    director.config.output_schema = inferAgentOutput('{"scenes":[{"other":true}]}');
    expect(bindingIssue(scopedBody(g, loop, catalog), catalog, 'clip', '$item/duration')).toBe(
      'workflow.bindingFieldMissing'
    );
    director.config = { output_mode: 'text' };
    expect(bindingIssue(g, catalog, loop.id, path)).toBe('workflow.bindingFieldMissing');
    director.config = {};
    expect(bindingIssue(g, catalog, loop.id, path)).toBeUndefined();
  });
});
