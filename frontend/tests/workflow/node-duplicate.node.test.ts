import assert from 'node:assert/strict';
import { test } from 'node:test';
import { duplicateNode } from '../../src/utils/workflow/graph';
import type { CanvasNode } from '../../src/utils/workflow/graph';

test('copies literal arguments losslessly and clears only cross-node bindings', () => {
  const config = {
    action_id: 'demo.echo',
    arguments: { amount: 9007199254740993n, note: '$nodes/up/literal' },
    mapping: { input: '$input/name', value: '$nodes/up/value' }
  };
  const source: CanvasNode = {
    id: 'step',
    type: 'workflow',
    position: { x: 7, y: -15 },
    data: { kind: 'action', config, description: 'Description' }
  };
  const copy = duplicateNode(source, '名'.repeat(80), ' 副本');
  assert.notEqual(copy.id, source.id);
  assert.deepEqual(copy.position, { x: 39, y: 17 });
  assert.equal(copy.selected, true);
  assert.equal(copy.data.name, '名'.repeat(77) + ' 副本');
  assert.equal(copy.data.description, source.data.description);
  assert.deepEqual(copy.data.config, { ...config, mapping: { input: '$input/name' } });
  assert.notEqual(copy.data.config.arguments, config.arguments);
  assert.equal(config.mapping.value, '$nodes/up/value');
});

test('detaches branch paths and HTTP interpolations while preserving literal text and input references', () => {
  const source: CanvasNode = {
    id: 'http',
    type: 'workflow',
    position: { x: 0, y: 0 },
    data: { kind: 'http', config: { body: ['prefix-${$nodes/step/value}-${$input/name}', '$nodes/literal'] } }
  };
  assert.deepEqual(duplicateNode(source, 'HTTP', ' copy').data.config.body, [
    'prefix--${$input/name}',
    '$nodes/literal'
  ]);
  source.data = { kind: 'branch', config: { condition: '$nodes/step/ok' } };
  assert.deepEqual(duplicateNode(source, 'Branch', ' copy').data.config, {});
});
