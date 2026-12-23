import assert from 'node:assert/strict';
import { test } from 'node:test';
import { bindPlan, edgeDependents, unbindPlan } from '../../src/views/ai/workflow-editor/binding';
import { bindingIssue, upstream, validDraft } from '../../src/views/ai/workflow-editor/catalog';
import { portable } from '../../src/utils/workflow/graph';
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
    { id: 'gate', type: 'branch', config: { condition: '$input/ok' }, position: { x: 200, y: 200 } }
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
  assert.ok(plan.ok && 'mapping' in plan);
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

test('bindPlan accepts action-bound extension nodes only when the catalog projects their input schema', () => {
  const read = { id: 'read', type: 'ai.web_read', config: {}, position: { x: 600, y: 0 } };
  const fixture: Graph = {
    ...graph,
    nodes: [...graph.nodes, read],
    edges: [...graph.edges, { source: 'start', target: 'read' }]
  };
  const extended: Catalog = {
    ...catalog,
    node_types: [
      ...catalog.node_types,
      {
        id: 'ai.web_read',
        title: '阅读网页',
        category: 'action',
        config_schema: { type: 'object', properties: { arguments: { type: 'object' }, mapping: { type: 'object' } } },
        input_schema: { type: 'object', required: ['url'], properties: { url: { type: 'string', title: '网页地址' } } },
        output_schema: { type: 'object', properties: { markdown: { type: 'string' } } }
      }
    ]
  };
  assert.deepEqual(bindPlan(fixture, '$nodes/echo/ok', { nodeId: 'read', key: 'url' }), {
    ok: false,
    reason: 'workflow.bindTargetUnsupported'
  });
  assert.deepEqual(bindPlan(fixture, '$nodes/echo/ok', { nodeId: 'read', key: 'url' }, extended), {
    ok: true,
    mapping: { url: '$nodes/echo/ok' },
    edge: { source: 'echo', target: 'read', source_handle: 'default' }
  });
  assert.deepEqual(bindPlan(fixture, '$input/data', { nodeId: 'read', key: 'url' }, extended), {
    ok: true,
    mapping: { url: '$input/data' }
  });
});

test('bindPlan writes the iteration input path and connects its single upstream', () => {
  const loop = {
    id: 'loop',
    type: 'iteration',
    config: { input: '', output: {}, graph: { nodes: [], edges: [] } },
    position: { x: 400, y: 200 }
  };
  const fixture: Graph = { ...graph, nodes: [...graph.nodes, loop] };
  assert.deepEqual(bindPlan(fixture, '$nodes/echo/ok', { nodeId: 'loop', key: 'input' }), {
    ok: true,
    config: { ...loop.config, input: '$nodes/echo/ok' },
    edge: { source: 'echo', target: 'loop', source_handle: 'default' }
  });
  assert.deepEqual(bindPlan(fixture, '$input/data', { nodeId: 'loop', key: 'input' }), {
    ok: true,
    config: { ...loop.config, input: '$input/data' }
  });
  assert.deepEqual(bindPlan(fixture, '$nodes/echo/ok', { nodeId: 'loop', key: 'output' }), {
    ok: false,
    reason: 'workflow.bindTargetUnsupported'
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
  assert.deepEqual(edgeDependents(bound, graph.edges), [{ nodeId: 'sink', key: 'text', path: '$nodes/echo/ok' }]);
  assert.deepEqual(unbindPlan({ text: '$nodes/echo/ok', other: '$input' }, 'text'), { other: '$input' });
  const broken: Graph = { ...bound, edges: graph.edges };
  assert.equal(validDraft(broken, catalog), false);
});

test('portable exempts mapping references but keeps literal id and credential rejection', () => {
  assert.equal(portable({ mapping: { id: '$nodes/n-list/data_items/0/id', token: '$input/token' } }), true);
  assert.equal(portable({ mapping: { credential_name: '$nodes/n-list/name' } }), true);
  assert.equal(portable({ mapping: { id: 'literal-id' } }), false);
  assert.equal(portable({ mapping: { id: 5 } }), false);
  assert.equal(portable({ arguments: { id: '$nodes/n-list/data_items/0/id' } }), false);
  assert.equal(portable({ nested: { apiKey: 'x' } }), false);
});

test('bindingIssue validates array indexes and items fields for array element bindings', () => {
  const arrayCatalog: Catalog = {
    ...catalog,
    actions: [
      ...catalog.actions,
      {
        action_id: 'account.list',
        name: '账号列表',
        capability: 'account',
        workflow_candidate: true,
        input_schema: { type: 'object', properties: { keyword: { type: 'string' } } },
        output_schema: {
          type: 'object',
          properties: {
            data_items: {
              type: 'array',
              items: { type: 'object', properties: { id: { type: 'string' } } }
            }
          }
        }
      }
    ]
  };
  const arrayGraph: Graph = {
    schema_version: 1,
    nodes: [
      { id: 'list', type: 'action', config: { action_id: 'account.list' }, position: { x: 0, y: 0 } },
      {
        id: 'detail',
        type: 'action',
        config: { action_id: 'demo.sink', mapping: { text: '$nodes/list/data_items/0/id' } },
        position: { x: 200, y: 0 }
      }
    ],
    edges: [{ source: 'list', target: 'detail' }]
  };
  assert.equal(bindingIssue(arrayGraph, arrayCatalog, 'detail', '$nodes/list/data_items/0/id'), undefined);
  assert.equal(bindingIssue(arrayGraph, arrayCatalog, 'detail', '$nodes/list/data_items/7/id'), undefined);
  assert.equal(bindingIssue(arrayGraph, arrayCatalog, 'detail', '$nodes/list/data_items/0'), undefined);
  assert.equal(
    bindingIssue(arrayGraph, arrayCatalog, 'detail', '$nodes/list/data_items/-1/id'),
    'workflow.bindingPathInvalid'
  );
  assert.equal(
    bindingIssue(arrayGraph, arrayCatalog, 'detail', '$nodes/list/data_items/x/id'),
    'workflow.bindingPathInvalid'
  );
  assert.equal(
    bindingIssue(arrayGraph, arrayCatalog, 'detail', '$nodes/list/data_items/0/gone'),
    'workflow.bindingFieldMissing'
  );
  assert.equal(validDraft(arrayGraph, arrayCatalog), true);
  const broken: Graph = {
    ...arrayGraph,
    nodes: arrayGraph.nodes.map(n =>
      n.id === 'detail' ? { ...n, config: { ...n.config, mapping: { text: '$nodes/list/data_items/x/id' } } } : n
    )
  };
  assert.equal(validDraft(broken, arrayCatalog), false);
});

test('a branch preserves ancestor outputs and bindings across alternate paths', () => {
  const indirect = {
    ...graph,
    edges: [
      ...graph.edges,
      { source: 'echo', target: 'gate' },
      { source: 'gate', target: 'sink', source_handle: 'true' }
    ]
  };
  const path = '$nodes/echo/ok';
  assert.ok(upstream(indirect, 'sink', catalog).some(option => option.value === path));
  const target = { nodeId: 'sink', key: 'text' };
  assert.deepEqual(bindPlan(indirect, path, target), { ok: true, mapping: { text: path } });
  assert.equal(bindingIssue(indirect, catalog, 'sink', path), undefined);
  const bound = {
    ...indirect,
    nodes: indirect.nodes.map(n => (n.id === 'sink' ? { ...n, config: { ...n.config, mapping: { text: path } } } : n))
  };
  const direct = { source: 'echo', target: 'sink' };
  assert.deepEqual(edgeDependents({ ...bound, edges: [...bound.edges, direct] }, bound.edges), []);
  assert.deepEqual(
    edgeDependents(
      bound,
      bound.edges.filter(edge => edge.source !== 'echo')
    ),
    [{ ...target, path }]
  );
});
