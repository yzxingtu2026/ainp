import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  complexKind,
  convertKind,
  defaultValue,
  entriesValid,
  fromEntries,
  isComplex,
  jsonState,
  kindOf,
  moveItem,
  setKey,
  shapeMatches,
  unsupported
} from '../../src/utils/workflow/schema-value';

test('jsonState distinguishes empty, valid and invalid JSON and keeps big integers', () => {
  assert.deepEqual(jsonState('   '), { status: 'empty' });
  assert.deepEqual(jsonState('{"a":1}'), { status: 'valid', value: { a: 1 } });
  assert.deepEqual(jsonState('{"a":'), { status: 'invalid' });
  assert.deepEqual(jsonState('9007199254740993'), { status: 'valid', value: 9007199254740993n });
  assert.deepEqual(jsonState('null'), { status: 'valid', value: null });
});

test('setKey merges values and deletes undefined keys', () => {
  assert.deepEqual(setKey({ a: 1 }, 'b', 2), { a: 1, b: 2 });
  assert.deepEqual(setKey({ a: 1, b: 2 }, 'b', undefined), { a: 1 });
  assert.deepEqual(setKey({}, 'a', null), { a: null });
});

test('entriesValid rejects empty and duplicate keys; fromEntries keeps order and skips undefined', () => {
  assert.equal(
    entriesValid([
      { key: 'a', value: 1 },
      { key: 'b', value: 2 }
    ]),
    true
  );
  assert.equal(
    entriesValid([
      { key: 'a', value: 1 },
      { key: 'a', value: 2 }
    ]),
    false
  );
  assert.equal(entriesValid([{ key: '', value: 1 }]), false);
  assert.deepEqual(
    fromEntries([
      { key: 'b', value: 1 },
      { key: 'a', value: 2 }
    ]),
    { b: 1, a: 2 }
  );
  assert.deepEqual(
    Object.keys(
      fromEntries([
        { key: 'b', value: 1 },
        { key: 'a', value: 2 }
      ])
    ),
    ['b', 'a']
  );
  assert.deepEqual(fromEntries([{ key: 'a', value: undefined }]), {});
});

test('moveItem reorders within bounds and ignores out-of-range moves', () => {
  assert.deepEqual(moveItem(['a', 'b', 'c'], 1, -1), ['b', 'a', 'c']);
  assert.deepEqual(moveItem(['a', 'b', 'c'], 1, 1), ['a', 'c', 'b']);
  assert.deepEqual(moveItem(['a'], 0, -1), ['a']);
  assert.deepEqual(moveItem(['a'], 0, 1), ['a']);
});

test('defaultValue follows the schema type and enum', () => {
  assert.equal(defaultValue({ type: 'string' }), '');
  assert.equal(defaultValue({ type: 'integer' }), 0);
  assert.equal(defaultValue({ type: 'boolean' }), false);
  assert.deepEqual(defaultValue({ type: 'object' }), {});
  assert.deepEqual(defaultValue({ type: 'array' }), []);
  assert.equal(defaultValue({ enum: ['x', 'y'] }), 'x');
  assert.deepEqual(defaultValue({ properties: {} }), {});
  assert.deepEqual(defaultValue({ items: { type: 'string' } }), []);
  assert.equal(defaultValue(), '');
});

test('kindOf and convertKind infer and convert value kinds', () => {
  assert.equal(kindOf([]), 'array');
  assert.equal(kindOf({}), 'object');
  assert.equal(kindOf(true), 'boolean');
  assert.equal(kindOf(1), 'number');
  assert.equal(kindOf(1n), 'number');
  assert.equal(kindOf('x'), 'string');
  assert.equal(convertKind('7', 'string'), '7');
  assert.equal(convertKind(7, 'string'), '7');
  assert.deepEqual(convertKind('x', 'object'), {});
  assert.deepEqual(convertKind({ a: 1 }, 'object'), { a: 1 });
});

test('complex detection, combinators and shape checks', () => {
  assert.equal(isComplex({ type: 'object' }), true);
  assert.equal(isComplex({ properties: {} }), true);
  assert.equal(isComplex({ items: { type: 'string' } }), true);
  assert.equal(isComplex({ type: 'string' }), false);
  assert.equal(isComplex({ oneOf: [{ type: 'string' }] } as never), true);
  assert.equal(isComplex({ not: { type: 'string' } } as never), true);
  assert.equal(complexKind({ items: { type: 'string' } }), 'array');
  assert.equal(complexKind({ properties: {} }), 'object');
  assert.equal(unsupported({ type: 'object' }), false);
  assert.equal(unsupported({ oneOf: [] } as never), true);
  assert.equal(shapeMatches({ type: 'array' }, undefined), true);
  assert.equal(shapeMatches({ type: 'array' }, []), true);
  assert.equal(shapeMatches({ type: 'array' }, {}), false);
  assert.equal(shapeMatches({ type: 'object' }, []), false);
});
