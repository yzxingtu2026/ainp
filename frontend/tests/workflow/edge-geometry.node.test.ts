import assert from 'node:assert/strict';
import { test } from 'node:test';
import { arrowTarget, edgeArrowGap } from '../../src/utils/workflow/edge-geometry';
import type { Position } from '@xyflow/vue';

test('arrow target retracts along the incoming direction for every handle position', () => {
  assert.deepEqual(arrowTarget(100, 40, 'left' as Position), { x: 100 - edgeArrowGap, y: 40 });
  assert.deepEqual(arrowTarget(100, 40, 'right' as Position), { x: 100 + edgeArrowGap, y: 40 });
  assert.deepEqual(arrowTarget(100, 40, 'top' as Position), { x: 100, y: 40 - edgeArrowGap });
  assert.deepEqual(arrowTarget(100, 40, 'bottom' as Position), { x: 100, y: 40 + edgeArrowGap });
});

test('arrow target falls back to a left-entering edge and honors a custom gap', () => {
  assert.deepEqual(arrowTarget(100, 40), { x: 100 - edgeArrowGap, y: 40 });
  assert.deepEqual(arrowTarget(100, 40, 'left' as Position, 6), { x: 94, y: 40 });
  assert.ok(edgeArrowGap > 7, 'gap clears the 14px handle radius so the arrow never covers the dot');
});
