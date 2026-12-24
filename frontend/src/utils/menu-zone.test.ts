import assert from 'node:assert/strict';
import test from 'node:test';
import { compareByZoneOrder, compareRoutesByZoneOrder, menuZoneRank, normalizeMenuZone } from './menu-zone';

test('zone rank follows overview → business → platform → demo', () => {
  assert.deepEqual(
    ['demo', 'platform', 'business', 'overview'].sort((a, b) => menuZoneRank(a) - menuZoneRank(b)),
    ['overview', 'business', 'platform', 'demo']
  );
});

test('missing or unknown zone falls back to business', () => {
  assert.equal(normalizeMenuZone(undefined), 'business');
  assert.equal(normalizeMenuZone(null), 'business');
  assert.equal(normalizeMenuZone('custom'), 'business');
  assert.equal(menuZoneRank(undefined), menuZoneRank('business'));
});

test('downstream business menu sorts above platform even with larger order', () => {
  const items = [
    { id: 'system', zone: 'platform', order: 1 },
    { id: 'orders', order: 99 },
    { id: 'home', zone: 'overview', order: 99 },
    { id: 'demo', zone: 'demo', order: 1 }
  ];
  const sorted = [...items].sort(compareByZoneOrder).map(item => item.id);
  assert.deepEqual(sorted, ['home', 'orders', 'system', 'demo']);
});

test('same zone sorts by order', () => {
  const items = [
    { id: 'system', zone: 'platform', order: 30 },
    { id: 'ai', zone: 'platform', order: 10 },
    { id: 'operations', zone: 'platform', order: 20 }
  ];
  assert.deepEqual(
    [...items].sort(compareByZoneOrder).map(item => item.id),
    ['ai', 'operations', 'system']
  );
});

test('route comparator reads meta zone and order', () => {
  const routes = [
    { name: 'system', meta: { zone: 'platform' as const, order: 1 } },
    { name: 'orders', meta: { order: 50 } },
    { name: 'home', meta: { zone: 'overview' as const, order: 1 } }
  ];
  assert.deepEqual(
    [...routes].sort(compareRoutesByZoneOrder).map(route => route.name),
    ['home', 'orders', 'system']
  );
});
