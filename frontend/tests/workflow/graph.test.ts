import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';
import {
  byNode,
  fields,
  fromCanvas,
  history,
  matches,
  portable,
  readJson,
  toCanvas,
  urlArgumentAcceptable,
  validConnection,
  writeJson
} from '@/utils/workflow/graph';
import type { Graph, GraphEdge, Schema } from '@/utils/workflow/graph';
import { describe as describeNode, upstream, validDraft } from '@/views/ai/workflow-editor/catalog';
import type { Catalog } from '@/service/api/workflows';
const fixture = readFileSync(resolve('../platform/tests/testdata/workflow/v1.json'), 'utf8');
const graph = readJson(fixture) as Graph;
const schema: Schema = {
  type: 'object',
  required: ['name'],
  properties: {
    name: { type: 'string', title: '收件人' },
    count: { type: 'integer', description: 'Item count' },
    on: { type: 'boolean' },
    tags: { type: 'array', items: { type: 'string' } },
    options: { type: 'object' },
    mode: { enum: ['a', 'b'] }
  }
};
const catalog: Catalog = {
  node_types: graph.nodes.map(n => ({
    id: n.type,
    title: n.type,
    category: 'test',
    config_schema: { type: 'object' },
    output_schema: { type: 'object', properties: { 'a/b': { title: '结果' } } }
  })),
  actions: [
    {
      action_id: 'demo.hello',
      name: 'Hello',
      capability: 'demo',
      workflow_candidate: true,
      input_schema: schema,
      output_schema: null
    }
  ]
};
describe('workflow editor', () => {
  it('preserves the backend fixture including exact integers and strips canvas-only state', () => {
    const { nodes, edges } = toCanvas(graph);
    nodes[0].selected = true;
    const wire = writeJson(fromCanvas(nodes, edges));
    expect(wire).toContain('9007199254740993');
    expect(readJson(wire)).toEqual(graph);
    expect(() => toCanvas({ ...graph, schema_version: 2 })).toThrow();
  });
  it('round-trips optional node metadata and falls back to action and type descriptions on old graphs', () => {
    const node = graph.nodes[1];
    const metadata = { ...catalog, actions: [{ ...catalog.actions[0], description: 'Action help' }] };
    expect(describeNode(node, catalog)).toMatchObject({ title: 'Hello', description: '' });
    expect(describeNode(node, metadata).description).toBe('Action help');
    const named = { ...node, name: 'Greet', description: 'Welcome the customer' };
    expect(describeNode(named, metadata)).toMatchObject({ title: named.name, description: named.description });
    const model = toCanvas({ ...graph, nodes: [named] });
    expect(fromCanvas(model.nodes, model.edges).nodes).toEqual([named]);
    const types = { ...metadata, node_types: [{ ...catalog.node_types[0], description: 'Trigger help' }] };
    expect(describeNode(graph.nodes[0], types).description).toBe('Trigger help');
  });
  it('preserves explicit sandbox grants on save and drops grants for deleted nodes', () => {
    const sandbox = { nodes: ['hello'], actions: ['system.role_list'] };
    const model = toCanvas({ ...graph, sandbox });
    expect(fromCanvas(model.nodes, model.edges, model.sandbox).sandbox).toEqual(sandbox);
    expect(
      fromCanvas(
        model.nodes.filter(n => n.id !== 'hello'),
        [],
        model.sandbox
      ).sandbox
    ).toBeUndefined();
  });
  it('rejects credentials, physical keys and URLs recursively before saving', () => {
    for (const config of [
      { items: [{ tenantId: '5' }] },
      { nested: { apiKey: 'x' } },
      { credential_name: '123' },
      { url: 'https://example.org' },
      { value: 'dd81ca63-e48a-4127-b0d1-802286214e36' }
    ]) {
      expect(portable(config)).toBe(false);
      expect(validDraft({ ...graph, nodes: [{ ...graph.nodes[0], config }] }, catalog)).toBe(false);
    }
    expect(portable({ action_id: 'demo.hello', credential_name: 'mail', max_tokens: 100 })).toBe(true);
  });
  it('exempts binding references inside mapping but keeps literal key rejection elsewhere', () => {
    expect(portable({ mapping: { id: '$nodes/n-list/data_items/0/id', token: '$input/token' } })).toBe(true);
    expect(portable({ mapping: { credential_name: '$nodes/n-list/name', user_id: '$input/uid' } })).toBe(true);
    for (const config of [
      { mapping: { id: 'literal-id' } },
      { mapping: { id: 5 } },
      { mapping: { token: 'dd81ca63-e48a-4127-b0d1-802286214e36' } },
      { arguments: { id: '$nodes/n-list/data_items/0/id' } },
      { arguments: { id: 'literal-id' } }
    ])
      expect(portable(config)).toBe(false);
  });
  it('probes literal page URLs for action-bound arguments like the backend does', () => {
    expect(urlArgumentAcceptable('https://example.com/docs')).toBe(true);
    expect(urlArgumentAcceptable('')).toBe(true);
    expect(urlArgumentAcceptable('${$input/url}')).toBe(true);
    expect(urlArgumentAcceptable('https://example.com/${$nodes/a/url}')).toBe(true);
    for (const bad of ['ftp://example.com', 'https://user:pass@example.com', 'https://example.com/#f', 'not a url'])
      expect(urlArgumentAcceptable(bad)).toBe(false);
  });
  it('matches default and branch ports, rejects self, missing, duplicate and incoming trigger edges', () => {
    const nodes = [...graph.nodes, { ...graph.nodes[1], id: 'b', type: 'branch' }];
    expect(validConnection(nodes, [], graph.edges[0])).toBe(true);
    expect(validConnection(nodes, [], { source: 'b', target: 'hello', source_handle: 'true' })).toBe(true);
    for (const edge of [
      { source: 'b', target: 'hello' },
      { source: 'start', target: 'hello', source_handle: 'true' },
      { source: 'b', target: 'start', source_handle: 'true' },
      { source: 'hello', target: 'hello' },
      { source: 'missing', target: 'hello' }
    ])
      expect(validConnection(nodes, [], edge)).toBe(false);
    expect(validConnection(nodes, graph.edges, graph.edges[0])).toBe(false);
    expect(validConnection(nodes, [], graph.edges[0], 'unknown')).toBe(false);
  });
  it('keeps stored edges on revalidation while prospective duplicates stay rejected', () => {
    const nodes = [...graph.nodes, { ...graph.nodes[1], id: 'b', type: 'branch' }, { ...graph.nodes[1], id: 'x' }];
    const edges: GraphEdge[] = [
      ...graph.edges,
      { source: 'b', target: 'hello', source_handle: 'true' },
      { source: 'b', target: 'x', source_handle: 'false' }
    ];
    for (const edge of edges) expect(validConnection(nodes, edges, edge, null, true)).toBe(true);
    expect(validConnection(nodes, edges, graph.edges[0])).toBe(false);
    expect(validConnection(nodes, edges, { source: 'b', target: 'hello', source_handle: 'true' })).toBe(false);
    expect(validConnection(nodes, [...edges, graph.edges[0]], graph.edges[0], null, true)).toBe(false);
    expect(validConnection(nodes, edges, { source: 'b', target: 'x', source_handle: 'true' }, null, true)).toBe(false);
    expect(validConnection(nodes, edges, { source: 'b', target: 'hello', source_handle: 'false' }, null, true)).toBe(
      false
    );
  });
  it('keeps every persisted edge when revalidating a loaded canvas graph', () => {
    const model = toCanvas(graph);
    const persisted = fromCanvas(model.nodes, model.edges);
    for (const edge of model.edges) {
      expect(
        validConnection(
          persisted.nodes,
          persisted.edges,
          { source: edge.source, target: edge.target, source_handle: edge.sourceHandle ?? undefined },
          edge.targetHandle,
          true
        )
      ).toBe(true);
    }
  });
  it('projects form titles, descriptions and required typed values', () => {
    const [name, count] = fields(schema);
    expect(name).toMatchObject({ label: '收件人', required: true });
    expect(count).toMatchObject({ label: 'count', help: 'Item count', required: false });
    expect(matches(schema, { name: 'A', count: 1, on: true, tags: ['a'], mode: 'a', options: {} })).toBe(true);
    for (const bad of [
      {},
      { name: 2 },
      { name: 'A', count: 1.2 },
      { name: 'A', on: 'false' },
      { name: 'A', tags: [42] },
      { name: 'A', mode: 'z' },
      { name: 'A', options: [] }
    ])
      expect(matches(schema, bad)).toBe(false);
  });
  it('accepts a required action argument supplied by a direct upstream mapping', () => {
    expect(validDraft(graph, catalog)).toBe(false);
    const mapped = { ...graph.nodes[1], config: { action_id: 'demo.hello', mapping: { name: '$nodes/start/a~1b' } } };
    expect(validDraft({ ...graph, nodes: [graph.nodes[0], mapped] }, catalog)).toBe(true);
    expect(upstream(graph, 'hello', catalog).map(x => x.value)).toContain('$nodes/start/a~1b');
  });
  it('expands array item paths in upstream options and accepts mapping.id references in drafts', () => {
    const listOutput = {
      type: 'object',
      properties: {
        data_items: {
          type: 'array',
          title: '数据项',
          items: { type: 'object', properties: { id: { type: 'string' }, name: { type: 'string' } } }
        }
      }
    };
    const types = {
      ...catalog,
      node_types: catalog.node_types.map(t => (t.id === 'trigger.manual' ? { ...t, output_schema: listOutput } : t))
    };
    const values = upstream(graph, 'hello', types).map(x => x.value);
    expect(values).toContain('$nodes/start/data_items');
    expect(values).toContain('$nodes/start/data_items/0');
    expect(values).toContain('$nodes/start/data_items/0/id');
    const detailSchema = { type: 'object', required: ['id'], properties: { id: { type: 'string' } } };
    const actions = {
      ...types,
      actions: [{ ...catalog.actions[0], input_schema: detailSchema }]
    };
    const mapped = {
      ...graph.nodes[1],
      config: { action_id: 'demo.hello', mapping: { id: '$nodes/start/data_items/0/id' } }
    };
    expect(validDraft({ ...graph, nodes: [graph.nodes[0], mapped] }, actions)).toBe(true);
    const broken = {
      ...graph.nodes[1],
      config: { action_id: 'demo.hello', mapping: { id: '$nodes/start/data_items/first/id' } }
    };
    expect(validDraft({ ...graph, nodes: [graph.nodes[0], broken] }, actions)).toBe(false);
  });
  it('validates explicit output connections and paths without requiring all leaves to join', () => {
    const start = graph.nodes[0];
    const end = {
      ...start,
      id: 'result',
      type: 'end',
      config: { mapping: { order: '$input/order', total: '$nodes/start/a~1b' } }
    };
    const other = { ...graph.nodes[1], config: { action_id: 'demo.hello', arguments: { name: 'Alice' } } };
    const model = {
      ...graph,
      nodes: [start, end, other],
      edges: [...graph.edges, { source: start.id, target: end.id }]
    };
    const types = { ...catalog, node_types: [...catalog.node_types, { ...catalog.node_types[0], id: 'end' }] };
    expect(validDraft(model, types)).toBe(true);
    expect(
      validDraft(
        { ...model, nodes: [start, { ...end, config: { mapping: { user_id: '$input/order' } } }, other] },
        types
      )
    ).toBe(true);
    expect(validConnection(model.nodes, [], model.edges[1])).toBe(true);
    const outgoing = { source: end.id, target: other.id };
    expect(validConnection(model.nodes, [], outgoing)).toBe(false);
    expect(validDraft({ ...model, edges: [...model.edges, outgoing] }, types)).toBe(false);
    expect(validDraft({ ...model, nodes: [...model.nodes, { ...end, id: 'another' }] }, types)).toBe(false);
    expect(validDraft({ ...model, edges: graph.edges }, types)).toBe(false);
    for (const path of ['$nodes/hello', '$nodes/deleted/value', '']) {
      expect(
        validDraft({ ...model, nodes: [start, { ...end, config: { mapping: { total: path } } }, other] }, types)
      ).toBe(false);
    }
  });
  it('truncates redo after new edits and ignores identical snapshots', () => {
    const h = history('a');
    h.record('b');
    h.record('b');
    expect(h.undo()).toBe('a');
    expect(h.canUndo).toBe(false);
    expect(h.redo()).toBe('b');
    h.undo();
    h.record('c');
    expect(h.canRedo).toBe(false);
  });
  it('keys only the selected run records by canvas node ID', () => {
    expect(
      byNode([
        { node_id: 'n1', status: 'succeeded' },
        { node_id: 'n2', status: 'failed' }
      ]).n2.status
    ).toBe('failed');
    expect(byNode([])).toEqual({});
  });
});
