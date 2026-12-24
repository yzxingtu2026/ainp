import assert from 'node:assert/strict';
import test from 'node:test';
import { transformMenusToVerticalOptions } from './vertical-menu-options';

function menu(key: string, zone: UnionKey.MenuZone, children?: App.Global.Menu[]): App.Global.Menu {
  return {
    key,
    label: key,
    routeKey: key as App.Global.RouteKey,
    routePath: `/${key}` as App.Global.RoutePath,
    zone,
    children
  };
}

const menus: App.Global.Menu[] = [
  menu('home', 'overview'),
  menu('orders', 'business', [menu('orders_list', 'business')]),
  menu('ai', 'platform', [menu('ai_agents', 'platform'), menu('ai_models', 'platform')]),
  menu('demo', 'demo', [menu('demo_hello', 'demo')])
];

test('expanded top-level nodes with children become always-open groups', () => {
  const options = transformMenusToVerticalOptions(menus, false);
  assert.equal(options.length, 4);
  assert.equal(options[0].key, 'home');
  assert.equal((options[0] as { type?: string }).type, undefined);
  for (const key of ['orders', 'ai']) {
    const option = options.find(item => item.key === key) as { type?: string; children?: unknown[] };
    assert.equal(option.type, 'group', `${key} must render as group`);
    assert.ok(option.children?.length);
  }
});

test('demo zone stays a collapsible submenu instead of a group', () => {
  const options = transformMenusToVerticalOptions(menus, false);
  const demo = options.find(item => item.key === 'demo') as { type?: string; children?: unknown[] };
  assert.notEqual(demo.type, 'group');
  assert.ok(demo.children?.length);
});

test('collapsed mode turns every parent into a submenu with icon for flyout', () => {
  const options = transformMenusToVerticalOptions(menus, true);
  for (const option of options) {
    assert.notEqual((option as { type?: string }).type, 'group');
  }
  const ai = options.find(item => item.key === 'ai') as { children?: unknown[] };
  assert.ok(ai.children?.length);
});

test('nested directories below top level stay submenus, never groups', () => {
  const nested = [menu('ai', 'platform', [menu('ai_runners', 'platform', [menu('ai_runners_detail', 'platform')])])];
  const options = transformMenusToVerticalOptions(nested, false);
  const group = options[0] as { type?: string; children?: { type?: string; children?: unknown[] }[] };
  assert.equal(group.type, 'group');
  const child = group.children![0];
  assert.notEqual(child.type, 'group');
  assert.ok(child.children?.length);
});

test('leaf items keep key and label untouched', () => {
  const options = transformMenusToVerticalOptions([menu('home', 'overview')], false);
  assert.equal(options[0].key, 'home');
  assert.equal(options[0].label, 'home');
});
