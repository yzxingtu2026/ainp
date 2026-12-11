import assert from 'node:assert/strict';
import type { Catalog } from '../../src/service/api/workflows';
import type { Graph } from '../../src/utils/workflow/graph';
import { describe, paletteActions, validDraft } from '../../src/views/ai/workflow-editor/catalog';

export function candidateFixture() {
  const schema = { type: 'object', properties: { name: { type: 'string', title: '名称' } } };
  const catalog: Catalog = {
    node_types: [
      { id: 'action', title: '动作', category: 'action', config_schema: { type: 'object' }, output_schema: {} }
    ],
    actions: [
      {
        action_id: 'ai.agent_get',
        name: '智能体详情',
        capability: 'ai',
        workflow_candidate: true,
        input_schema: schema,
        output_schema: schema
      },
      {
        action_id: 'ai.agent_update',
        name: '更新智能体',
        capability: 'ai',
        workflow_candidate: false,
        input_schema: schema,
        output_schema: schema
      },
      {
        action_id: 'ai.agent_run_cancel',
        name: '取消 Agent Run',
        capability: 'ai',
        workflow_candidate: false,
        input_schema: schema,
        output_schema: schema
      }
    ]
  };
  const graph: Graph = {
    schema_version: 1,
    nodes: catalog.actions.map((action, i) => ({
      id: 'n' + i,
      type: 'action',
      config: { action_id: action.action_id, arguments: { name: '原值' } },
      position: { x: i * 100, y: 0 }
    })),
    edges: []
  };
  return { catalog, graph };
}

export function checkCandidateCompatibility() {
  const { catalog, graph } = candidateFixture();
  const before = structuredClone(catalog);
  assert.deepEqual(
    paletteActions(catalog).map(action => action.action_id),
    ['ai.agent_get']
  );
  assert.equal(validDraft(graph, catalog), true);
  for (const [index, node] of graph.nodes.entries()) {
    const spec = describe(node, catalog);
    assert.equal(spec.title, catalog.actions[index].name);
    assert.deepEqual(spec.input, catalog.actions[index].input_schema);
    assert.deepEqual(spec.output, catalog.actions[index].output_schema);
    assert.equal(spec.recommendation, index === 0 ? undefined : 'workflow.actionNotRecommended');
  }
  graph.nodes[2].config.arguments = { name: '已修改' };
  assert.equal(validDraft(graph, catalog), true);
  assert.deepEqual(catalog, before);
}
