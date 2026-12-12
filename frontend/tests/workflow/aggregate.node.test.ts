import assert from 'node:assert/strict';
import { test } from 'node:test';
import { aggregateGroups } from '@/utils/workflow/aggregate';
import { describe, pathSchema, validDraft } from '@/views/ai/workflow-editor/catalog';
import { aggregateCatalog as catalog, aggregateGraph } from './aggregate-fixture';

test('infers group schemas through transitive references and chained aggregates', () => {
  const graph = aggregateGraph();
  const node = graph.nodes[2],
    end = graph.nodes[3];
  graph.nodes.push({
    ...node,
    id: 'second',
    config: { groups: [{ name: 'winner', sources: ['$nodes/merge/list/0/id'] }] }
  });
  graph.edges = [
    ...graph.edges.slice(0, -1),
    { source: 'merge', target: 'second' },
    { source: 'second', target: 'end' }
  ];
  end.config.mapping = { result: '$nodes/second/winner' };
  assert.equal(validDraft(graph, catalog), true);
  assert.equal(describe(node, catalog, graph).output?.properties?.list.items?.properties?.id.type, 'string');
  assert.equal(pathSchema(graph, catalog, '$nodes/second/winner')?.type, 'string');
  end.config.mapping = { result: '$nodes/second/missing' };
  assert.equal(validDraft(graph, catalog), false);
});
test('rejects unreachable, incompatible and malformed groups with the same limits as compile', () => {
  const graph = aggregateGraph(),
    node = graph.nodes[2];
  const [group] = aggregateGroups(node.config);
  for (const groups of [
    [],
    Array(17).fill(group),
    [group, group],
    [{ ...group, name: '名'.repeat(43) }],
    [{ ...group, name: 'token' }],
    [{ ...group, name: 'accountId' }],
    [{ ...group, sources: [] }],
    [{ ...group, sources: Array(9).fill(group.sources[0]) }],
    ...['$input', '$nodes/end', '$nodes/detail/~2', '$nodes/detail/missing', '$nodes/accounts/items'].map(path => [
      { ...group, sources: [group.sources[0], path] }
    ])
  ]) {
    node.config = { groups };
    assert.equal(validDraft(graph, catalog), false, JSON.stringify(groups));
  }
});
