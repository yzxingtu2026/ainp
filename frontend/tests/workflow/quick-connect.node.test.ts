import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  offscreenCenter,
  quickConnectEdge,
  quickConnectPoint,
  quickNodeOffset
} from '../../src/utils/workflow/quick-connect';
import type { Graph } from '../../src/utils/workflow/graph';

const graph: Graph = {
  schema_version: 1,
  nodes: [
    { id: 'start', type: 'trigger.manual', config: {}, position: { x: 0, y: 0 } },
    { id: 'gate', type: 'branch', config: {}, position: { x: 240, y: 0 } },
    { id: 'sink', type: 'action', config: { action_id: 'demo.sink' }, position: { x: 480, y: 0 } }
  ],
  edges: [
    { source: 'start', target: 'gate' },
    { source: 'gate', target: 'sink', source_handle: 'true' }
  ]
};

test('source handle click keeps the clicked branch handle and filters occupied or illegal targets', () => {
  const handle = { nodeId: 'gate', handle: 'false', type: 'source' as const };
  assert.deepEqual(quickConnectEdge(graph, handle, 'action', 'fresh'), {
    source: 'gate',
    target: 'fresh',
    source_handle: 'false'
  });
  assert.equal(quickConnectEdge(graph, handle, 'trigger.manual', 'fresh'), null);
  assert.equal(quickConnectEdge(graph, { ...handle, handle: 'true' }, 'action', 'fresh'), null);
  assert.equal(quickConnectEdge(graph, { ...handle, handle: 'default' }, 'action', 'fresh'), null);
  assert.equal(quickConnectEdge(graph, handle, 'action', 'gate'), null);
});

test('default source handle connects downstream and rejects a second end node', () => {
  const handle = { nodeId: 'start', handle: 'default', type: 'source' as const };
  assert.deepEqual(quickConnectEdge(graph, handle, 'end', 'fresh'), {
    source: 'start',
    target: 'fresh',
    source_handle: 'default'
  });
  const withEnd: Graph = {
    ...graph,
    nodes: [...graph.nodes, { id: 'done', type: 'end', config: {}, position: { x: 720, y: 0 } }]
  };
  assert.equal(quickConnectEdge(withEnd, handle, 'end', 'fresh'), null);
  assert.equal(quickConnectEdge(graph, handle, 'action', 'fresh')?.source_handle, 'default');
});

test('a freshly appended end node does not reject its own quick-connect edge', () => {
  const handle = { nodeId: 'start', handle: 'default', type: 'source' as const };
  const appended: Graph = {
    ...graph,
    nodes: [...graph.nodes, { id: 'fresh', type: 'end', config: {}, position: { x: 720, y: 0 } }]
  };
  assert.deepEqual(quickConnectEdge(appended, handle, 'end', 'fresh'), {
    source: 'start',
    target: 'fresh',
    source_handle: 'default'
  });
  const second: Graph = {
    ...appended,
    nodes: [...appended.nodes, { id: 'done', type: 'end', config: {}, position: { x: 960, y: 0 } }]
  };
  assert.equal(quickConnectEdge(second, handle, 'end', 'fresh'), null);
});

test('target handle click builds an upstream edge, rejects end sources and defaults branch to true', () => {
  const handle = { nodeId: 'gate', handle: 'input', type: 'target' as const };
  assert.deepEqual(quickConnectEdge(graph, handle, 'action', 'fresh'), { source: 'fresh', target: 'gate' });
  assert.deepEqual(quickConnectEdge(graph, handle, 'branch', 'fresh'), {
    source: 'fresh',
    target: 'gate',
    source_handle: 'true'
  });
  assert.equal(quickConnectEdge(graph, handle, 'end', 'fresh'), null);
  assert.deepEqual(quickConnectEdge(graph, handle, 'trigger.manual', 'fresh'), { source: 'fresh', target: 'gate' });
});

test('quick connect validates against a node already appended to the graph', () => {
  const appended: Graph = {
    ...graph,
    nodes: [...graph.nodes, { id: 'fresh', type: 'action', config: {}, position: { x: 480, y: 200 } }]
  };
  const handle = { nodeId: 'gate', handle: 'false', type: 'source' as const };
  assert.deepEqual(quickConnectEdge(appended, handle, 'action', 'fresh'), {
    source: 'gate',
    target: 'fresh',
    source_handle: 'false'
  });
});

test('quick connect point offsets downstream to the right and upstream to the left on the same row', () => {
  assert.deepEqual(quickConnectPoint({ x: 240, y: 40 }, 'source'), { x: 240 + quickNodeOffset, y: 40 });
  assert.deepEqual(quickConnectPoint({ x: 240, y: 40 }, 'target'), { x: 240 - quickNodeOffset, y: 40 });
});

test('offscreen center only pans when the node leaves the viewport and keeps the node center', () => {
  const viewport = { x: 0, y: 0, zoom: 1 };
  const size = { width: 800, height: 600 };
  const rect = { x: 100, y: 100, width: 200, height: 80 };
  assert.equal(offscreenCenter(rect, viewport, size), null);
  assert.deepEqual(offscreenCenter({ ...rect, x: 700 }, viewport, size), { x: 800, y: 140 });
  assert.deepEqual(offscreenCenter({ ...rect, x: -40 }, viewport, size), { x: 60, y: 140 });
  assert.deepEqual(offscreenCenter({ ...rect, x: 300, y: 300 }, { x: -300, y: -300, zoom: 0.5 }, size), {
    x: 400,
    y: 340
  });
});

test('body entry quick connect scopes placement to the loop body and respects the occupied entry', () => {
  const loopGraph: Graph = {
    schema_version: 1,
    nodes: [
      { id: 'start', type: 'trigger.manual', config: {}, position: { x: 0, y: 0 } },
      {
        id: 'loop',
        type: 'iteration',
        config: { input: '', output: {}, graph: { nodes: [], edges: [] } },
        position: { x: 240, y: 0 }
      }
    ],
    edges: [{ source: 'start', target: 'loop' }]
  };
  const handle = { nodeId: 'loop', handle: 'body-entry', type: 'source' as const };
  assert.deepEqual(quickConnectEdge(loopGraph, handle, 'action', 'fresh'), {
    source: 'loop',
    target: 'fresh',
    source_handle: 'body-entry'
  });
  assert.equal(quickConnectEdge(loopGraph, handle, 'iteration.break', 'fresh')?.source_handle, 'body-entry');
  assert.equal(quickConnectEdge(loopGraph, handle, 'iteration.continue', 'fresh')?.source_handle, 'body-entry');
  for (const kind of ['trigger.manual', 'end', 'iteration'])
    assert.equal(quickConnectEdge(loopGraph, handle, kind, 'fresh'), null);
  assert.equal(quickConnectEdge(loopGraph, handle, 'action', 'fresh', true), null);
  assert.equal(quickConnectEdge(loopGraph, { ...handle, type: 'target' }, 'action', 'fresh'), null);
  assert.equal(quickConnectEdge(loopGraph, { ...handle, nodeId: 'start' }, 'action', 'fresh'), null);
  const occupied = structuredClone(loopGraph);
  occupied.nodes[1].config.graph = {
    nodes: [{ id: 'fresh', type: 'action', config: {}, position: { x: 0, y: 0 } }],
    edges: []
  };
  assert.equal(quickConnectEdge(occupied, handle, 'action', 'fresh'), null);
});
