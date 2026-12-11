import assert from 'node:assert/strict';
import { test } from 'node:test';
import { draftTopologyValid, sameRunGraph } from '../../src/utils/workflow/draft-run';
import { readyDraft } from './draft-run.fixture';

test('drafts require one root trigger and a connected acyclic execution graph', () => {
  assert.equal(draftTopologyValid(readyDraft), true);
  assert.equal(draftTopologyValid({ ...readyDraft, nodes: [], edges: [] }), false);
  assert.equal(draftTopologyValid({ ...readyDraft, edges: [] }), false);
  assert.equal(
    draftTopologyValid({ ...readyDraft, nodes: [...readyDraft.nodes, { ...readyDraft.nodes[0], id: 'second' }] }),
    false
  );
  assert.equal(
    draftTopologyValid({ ...readyDraft, edges: [...readyDraft.edges, { source: 'step', target: 'start' }] }),
    false
  );
  assert.equal(
    draftTopologyValid({ ...readyDraft, edges: [...readyDraft.edges, { source: 'step', target: 'step' }] }),
    false
  );
});

test('snapshot matching ignores JSON key order and preserves large integer differences', () => {
  const first = {
    ...readyDraft,
    nodes: readyDraft.nodes.map(node => ({ ...node, config: { z: 9007199254740993n, a: 1 } }))
  };
  const reordered = {
    ...readyDraft,
    nodes: readyDraft.nodes.map(node => ({ ...node, config: { a: 1, z: 9007199254740993n } }))
  };
  assert.equal(sameRunGraph(first, reordered), true);
  reordered.nodes[0].config.z = 9007199254740994n;
  assert.equal(sameRunGraph(first, reordered), false);
});
