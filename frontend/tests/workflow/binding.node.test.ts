import assert from 'node:assert/strict';
import { test } from 'node:test';
import { bindPlan, edgeDependents, unbindPlan } from '../../src/views/ai/workflow-editor/binding';
import { bindingIssue, validDraft } from '../../src/views/ai/workflow-editor/catalog';
import type { Catalog } from '../../src/service/api/workflows';
import type { Graph } from '../../src/utils/workflow/graph';

const catalog: Catalog = {
  node_types: [
    {
      id: 'trigger.manual',
      title: '手动触发',
      category: 'trigger',
      config_schema: { type: 'object' },
      output_schema: { type: 'object', properties: { data: { type: 'object' } } }
    },
    {
      id: 'action',
      title: '执行动作',
      category: 'action',
      config_schema: { type: 'object' },
      output_schema: { type: 'object' }
    },
    {
      id: 'branch',
      title: '条件分支',
      category: 'control',
      config_schema: { type: 'object', properties: { condition: { type: 'string' } } },
      output_schema: { type: 'object' }
    }
  ],
  actions: [
    {
      action_id: 'demo.echo',
      name: '回声',
      capability: 'demo',
      workflow_candidate: true,
      input_schema: { type: 'object', properties: { note: { type: 'string' } } },
      output_schema: { type: 'object', properties: { ok: { type: 'boolean' } } }
    },
    {
      action_id: 'demo.sink',
      name: '接收',
      capability: 'demo',
      workflow_candidate: true,
      input_schema: { type: 'object', required: ['text'], properties: { text: { type: 'string' } } },
      output_schema: null
    }
  ]
};
const graph: Graph = {
  schema_version: 1,
  nodes: [
    { id: 'start', type: 'trigger.manual', config: {}, position: { x: 0, y: 0 } },
    { id: 'echo', type: 'action', config: { action_id: 'demo.echo' }, position: { x: 200, y: 0 } },
    { id: 'sink', type: 'action', config: { action_id: 'demo.sink' }, position: { x: 400, y: 0 } },
    { id: 'gate', type: 'branch', config: { condition: 'true' }, position: { x: 200, y: 200 } }
  ],
  edges: [{ source: 'start', target: 'echo' }]
};

test('bindPlan compiles a cross-node binding into edge plus mapping and passes validDraft', () => {
  const plan = bindPlan(graph, '$nodes/echo/ok', { nodeId: 'sink', key: 'text' });
  assert.deepEqual(plan, {
    ok: true,
    mapping: { text: '$nodes/echo/ok' },
    edge: { source: 'echo', target: 'sink', source_handle: 'default' }
  });
  assert.ok(plan.ok);
  const next: Graph = {
    ...graph,
    nodes: graph.nodes.map(n => (n.id === 'sink' ? { ...n, config: { ...n.config, mapping: plan.mapping } } : n)),
    edges: plan.edge ? [...graph.edges, plan.edge] : graph.edges
  };
  assert.equal(validDraft(next, catalog), true);
  assert.equal(bindingIssue(next, catalog, 'sink', '$nodes/echo/ok'), undefined);
});

test('bindPlan keeps existing edges untouched and binds $input without edges', () => {
  const linked: Graph = { ...graph, edges: [...graph.edges, { source: 'echo', target: 'sink' }] };
  assert.deepEqual(bindPlan(linked, '$nodes/echo/ok', { nodeId: 'sink', key: 'text' }), {
    ok: true,
    mapping: { text: '$nodes/echo/ok' }
  });
  assert.deepEqual(bindPlan(graph, '$input/data', { nodeId: 'sink', key: 'text' }), {
    ok: true,
    mapping: { text: '$input/data' }
  });
});

test('bindPlan rejects self, trigger, branch ambiguity and missing sources with reason keys', () => {
  assert.deepEqual(bindPlan(graph, '$nodes/echo/ok', { nodeId: 'echo', key: 'note' }), {
    ok: false,
    reason: 'workflow.bindSelf'
  });
  assert.deepEqual(bindPlan(graph, '$nodes/echo/ok', { nodeId: 'start', key: 'text' }), {
    ok: false,
    reason: 'workflow.bindTriggerTarget'
  });
  assert.deepEqual(bindPlan(graph, '$nodes/gate', { nodeId: 'sink', key: 'text' }), {
    ok: false,
    reason: 'workflow.bindBranchAmbiguous'
  });
  assert.deepEqual(bindPlan(graph, '$nodes/ghost/ok', { nodeId: 'sink', key: 'text' }), {
    ok: false,
    reason: 'workflow.bindingNodeMissing'
  });
  assert.deepEqual(bindPlan(graph, '$nodes/echo/ok', { nodeId: 'gate', key: 'text' }), {
    ok: false,
    reason: 'workflow.bindTargetUnsupported'
  });
});

test('bindingIssue detects deleted nodes, edges and fields; unbind and edgeDependents stay consistent', () => {
  const bound: Graph = {
    ...graph,
    nodes: graph.nodes.map(n =>
      n.id === 'sink' ? { ...n, config: { ...n.config, mapping: { text: '$nodes/echo/ok' } } } : n
    ),
    edges: [...graph.edges, { source: 'echo', target: 'sink' }]
  };
  assert.equal(bindingIssue(bound, catalog, 'sink', '$nodes/echo/gone'), 'workflow.bindingFieldMissing');
  assert.equal(bindingIssue(graph, catalog, 'sink', '$nodes/echo/ok'), 'workflow.bindingEdgeMissing');
  assert.equal(bindingIssue(bound, catalog, 'sink', '$nodes/ghost/ok'), 'workflow.bindingNodeMissing');
  assert.deepEqual(edgeDependents(bound, { source: 'echo', target: 'sink' }), [
    { nodeId: 'sink', key: 'text', path: '$nodes/echo/ok' }
  ]);
  assert.deepEqual(unbindPlan({ text: '$nodes/echo/ok', other: '$input' }, 'text'), { other: '$input' });
  const broken: Graph = { ...bound, edges: graph.edges };
  assert.equal(validDraft(broken, catalog), false);
});
