import assert from 'node:assert/strict';
import test from 'node:test';
import { h } from 'vue';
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

test('showIcons=false strips submenu icons but keeps top-level icons', () => {
  const withIcons = menus.map(item => ({
    ...item,
    icon: () => h('i'),
    children: item.children?.map(child => ({ ...child, icon: () => h('i') }))
  }));
  const options = transformMenusToVerticalOptions(withIcons, false, { showIcons: false });
  assert.ok(options[0].icon, 'top-level leaf keeps its icon');
  const ai = options.find(item => item.key === 'ai') as { children?: { icon?: unknown }[] };
  for (const child of ai.children!) assert.equal(child.icon, undefined);
  const demo = options.find(item => item.key === 'demo') as { icon?: unknown; children?: { icon?: unknown }[] };
  assert.ok(demo.icon, 'top-level demo parent keeps its icon');
  for (const child of demo.children!) assert.equal(child.icon, undefined);
});

test('collapsed mode keeps every icon even when showIcons=false', () => {
  const withIcons = menus.map(item => ({
    ...item,
    icon: () => h('i'),
    children: item.children?.map(child => ({ ...child, icon: () => h('i') }))
  }));
  const options = transformMenusToVerticalOptions(withIcons, true, { showIcons: false });
  const ai = options.find(item => item.key === 'ai') as { icon?: unknown; children?: { icon?: unknown }[] };
  assert.ok(ai.icon);
  for (const child of ai.children!) assert.ok(child.icon);
});

test('rootIsSubmenu subjects root icons to showIcons as well', () => {
  const withIcons = menus.map(item => ({ ...item, icon: () => h('i') }));
  const options = transformMenusToVerticalOptions(withIcons, false, { showIcons: false, rootIsSubmenu: true });
  for (const option of options) assert.equal(option.icon, undefined);
  const shown = transformMenusToVerticalOptions(withIcons, false, { showIcons: true, rootIsSubmenu: true });
  for (const option of shown) assert.ok(option.icon);
});

test('group titles render an icon only while showGroupIcons is on', () => {
  const withIcons = menus.map(item => ({ ...item, icon: () => h('i') }));
  const shown = transformMenusToVerticalOptions(withIcons, false, { showGroupIcons: true });
  const ai = shown.find(item => item.key === 'ai') as { label: unknown };
  assert.equal(typeof ai.label, 'function');
  const hidden = transformMenusToVerticalOptions(withIcons, false, { showGroupIcons: false });
  const aiHidden = hidden.find(item => item.key === 'ai') as { label: unknown };
  assert.equal(aiHidden.label, 'ai');
});

test('collapsibleGroups turns always-open groups into collapsible submenus', () => {
  const options = transformMenusToVerticalOptions(menus, false, { collapsibleGroups: true });
  const ai = options.find(item => item.key === 'ai') as { type?: string; children?: unknown[] };
  assert.notEqual(ai.type, 'group');
  assert.ok(ai.children?.length);
  const demo = options.find(item => item.key === 'demo') as { type?: string };
  assert.notEqual(demo.type, 'group');
});
