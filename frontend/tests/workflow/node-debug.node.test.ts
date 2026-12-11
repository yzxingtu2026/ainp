import assert from 'node:assert/strict';
import { test } from 'node:test';
import { debugDuration, debugParents, debugPrefill } from '../../src/utils/workflow/node-debug';
import type { NodeRunLatest } from '../../src/service/api/workflows';
import { readyDraft } from './draft-run.fixture';

test('prefill selects direct predecessors, handles absent history and preserves large integers', () => {
  const ids = debugParents(readyDraft, 'step').map(node => node.id);
  assert.deepEqual(ids, ['start']);
  const row = {
    status: 'succeeded',
    run_input: { amount: 9007199254740993n },
    output_json: { title: 'old' }
  } as NodeRunLatest;
  const filled = debugPrefill(null, [row], ids);
  assert.deepEqual(filled.input, row.run_input);
  assert.deepEqual(filled.upstream, { start: { title: 'old' } });
  filled.upstream = { start: { title: 'manual' } };
  assert.deepEqual(row.output_json, { title: 'old' });
  assert.equal(filled.found, true);
  assert.deepEqual(debugPrefill(null, [null], ids), { input: {}, upstream: {}, found: false });
  assert.deepEqual(debugPrefill(null, [{ ...row, status: 'failed' }], ids).upstream, {});
});
test('duration requires valid terminal timestamps', () => {
  assert.equal(debugDuration('2026-12-11T00:00:00Z', '2026-12-11T00:00:00.125Z'), 125);
  assert.equal(debugDuration('bad', 'bad'), null);
  assert.equal(debugDuration('2026-12-11T00:00:00Z'), null);
});
