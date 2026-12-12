import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  activeEdgeIds,
  followAfterMove,
  followCenter,
  motionDuration,
  nodeMotion,
  runActive,
  runProgress,
  skippedNodeIds
} from '../../src/utils/workflow/run-motion';
import type { NodeRun, Run } from '../../src/service/api/workflows';

const record = (node: string, status: string, started = '2026-12-12T00:00:00Z'): NodeRun => ({
  id: 'nr-' + node,
  node_id: node,
  status,
  started_at: started,
  input_json: {},
  output_json: null
});
const run = (status: string): Run => ({
  id: 'r',
  version_id: 'v',
  trigger_source: 'manual',
  status,
  started_at: '2026-12-12T00:00:00Z',
  input_json: {},
  output_json: null
});

test('maps node run status to motion states and marks branch-skipped nodes only on succeeded runs', () => {
  for (const status of ['queued', 'running', 'succeeded', 'failed', 'cancelled']) {
    assert.equal(nodeMotion(record('a', status), false), status);
  }
  assert.equal(nodeMotion(undefined, true), 'skipped');
  assert.equal(nodeMotion(undefined, false), undefined);
  assert.equal(nodeMotion(record('a', 'unknown'), false), undefined);
  const records = { a: record('a', 'succeeded') };
  assert.deepEqual([...skippedNodeIds(['a', 'b'], records, run('succeeded'))], ['b']);
  assert.equal(skippedNodeIds(['a', 'b'], records, run('failed')).size, 0);
  assert.equal(skippedNodeIds(['a', 'b'], {}, run('succeeded')).size, 0);
});

test('activates only edges from succeeded sources into running or queued targets during a live run', () => {
  const edges = [
    { id: 'e1', source: 'a', target: 'b' },
    { id: 'e2', source: 'b', target: 'c' },
    { id: 'e3', source: 'a', target: 'c' }
  ];
  const records = { a: record('a', 'succeeded'), b: record('b', 'running'), c: record('c', 'queued') };
  assert.deepEqual([...activeEdgeIds(edges, records, run('running'))], ['e1', 'e3']);
  assert.equal(activeEdgeIds(edges, records, run('succeeded')).size, 0);
  assert.equal(activeEdgeIds(edges, records, null).size, 0);
  assert.equal(runActive(run('queued')), true);
  assert.equal(runActive(run('failed')), false);
});

test('progress counts terminal nodes and durations render readably', () => {
  const records = { a: record('a', 'succeeded'), b: record('b', 'failed'), c: record('c', 'running') };
  assert.deepEqual(runProgress(records, 4), { done: 2, total: 4, percent: 50 });
  assert.deepEqual(runProgress({}, 0), { done: 0, total: 0, percent: 0 });
  assert.equal(motionDuration(null), '');
  assert.equal(motionDuration(850), '850 ms');
  assert.equal(motionDuration(1234), '1.2 s');
});

test('follow camera pauses on user moves and pans only to off-screen running nodes', () => {
  assert.equal(followAfterMove(true, new Event('wheel')), false);
  assert.equal(followAfterMove(true, { viewport: { x: 0, y: 0, zoom: 1 } }), true);
  assert.equal(followAfterMove(true, null), true);
  assert.equal(followAfterMove(false, null), false);
  const records = {
    a: record('a', 'running', '2026-12-12T00:00:01Z'),
    b: record('b', 'running', '2026-12-12T00:00:05Z')
  };
  const nodes = [
    { id: 'a', position: { x: 0, y: 0 }, measured: { width: 200, height: 80 } },
    { id: 'b', position: { x: 1000, y: 500 }, measured: { width: 200, height: 80 } }
  ];
  const base = {
    follow: true,
    run: run('running'),
    records,
    nodes,
    viewport: { x: 0, y: 0, zoom: 1 },
    size: { width: 800, height: 600 }
  };
  assert.deepEqual(followCenter(base), { x: 1100, y: 540 });
  assert.equal(followCenter({ ...base, follow: false }), null);
  assert.equal(followCenter({ ...base, run: run('succeeded') }), null);
  assert.equal(followCenter({ ...base, viewport: { x: -900, y: -400, zoom: 1 } }), null);
  assert.equal(followCenter({ ...base, records: {} }), null);
});
