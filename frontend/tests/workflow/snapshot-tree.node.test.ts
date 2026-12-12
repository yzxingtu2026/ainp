import assert from 'node:assert/strict';
import { test } from 'node:test';
import { snapshotRows } from '../../src/views/ai/workflow-editor/snapshot-tree';
import { runTimeline } from '../../src/utils/workflow/run-timeline';
import type { Schema } from '../../src/utils/workflow/graph';

const schema: Schema = {
  type: 'object',
  properties: {
    user: { type: 'object', title: '用户', properties: { name: { type: 'string', title: '姓名' } } },
    tags: { type: 'array', title: '标签', items: { type: 'string' } }
  }
};
const value = { user: { name: 'Alice' }, tags: ['a', 'b'] };

test('snapshot rows use schema titles and types and keep nested values collapsed by default', () => {
  const collapsed = snapshotRows(value, schema, new Set());
  assert.deepEqual(
    collapsed.map(row => [row.label, row.type, row.depth, row.expandable]),
    [
      ['用户', 'object', 0, true],
      ['标签', 'array', 0, true]
    ]
  );
  assert.equal(collapsed[0].badge, '{…}');
  assert.equal(collapsed[1].badge, '[…]');
  const expanded = snapshotRows(value, schema, new Set(['/user', '/tags']));
  assert.deepEqual(
    expanded.map(row => row.label),
    ['用户', '姓名', '标签', '[0]', '[1]']
  );
  assert.equal(expanded[1].preview, 'Alice');
  assert.equal(expanded[1].depth, 1);
  assert.equal(expanded[3].preview, 'a');
  assert.equal(expanded[3].type, 'string');
});

test('snapshot rows fall back to value keys and inferred types without a schema', () => {
  const rows = snapshotRows({ count: 1, ok: true, big: 9007199254740993n }, null, new Set());
  assert.deepEqual(
    rows.map(row => [row.label, row.type, row.preview]),
    [
      ['count', 'number', '1'],
      ['ok', 'boolean', 'true'],
      ['big', 'number', '9007199254740993']
    ]
  );
});

test('snapshot rows render scalar and empty roots as a single row', () => {
  const scalar = snapshotRows(42, { type: 'integer', title: '数量' }, new Set());
  assert.deepEqual(
    scalar.map(row => [row.label, row.type, row.preview]),
    [['数量', 'number', '42']]
  );
  const empty = snapshotRows({}, null, new Set());
  assert.equal(empty.length, 1);
  assert.equal(empty[0].badge, '{…}');
  assert.equal(empty[0].expandable, false);
});

test('run timeline sorts by start time, keeps undated records last and never mutates the input', () => {
  const rows = [
    { id: 'b', started_at: '2026-12-11T00:00:01Z' },
    { id: 'a', started_at: '2026-12-11T00:00:00Z' },
    { id: 'z' },
    { id: 'c', started_at: '2026-12-11T00:00:01Z' }
  ];
  assert.deepEqual(
    runTimeline(rows).map(row => row.id),
    ['a', 'b', 'c', 'z']
  );
  assert.deepEqual(
    rows.map(row => row.id),
    ['b', 'a', 'z', 'c']
  );
});
