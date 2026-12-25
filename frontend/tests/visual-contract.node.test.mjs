import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdir, mkdtemp, rm, writeFile } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { findVisualContractViolations } from '../scripts/check-visual-contract.mjs';

async function fixture(t, files) {
  const root = await mkdtemp(path.join(os.tmpdir(), 'visual-contract-'));
  t.after(() => rm(root, { recursive: true, force: true }));
  for (const [file, content] of Object.entries(files)) {
    const target = path.join(root, file);
    await mkdir(path.dirname(target), { recursive: true });
    await writeFile(target, content);
  }
  return root;
}

const cli = fileURLToPath(new URL('../scripts/check-visual-contract.mjs', import.meta.url));

test('the CLI reports every violated contract, including downstream files, and exits nonzero', async t => {
  const root = await fixture(t, {
    'src/views/orders.vue': `<script setup lang="ts">
      const cols = [{ render: r => h(NSpace, {}, { default: () => [h(NButton)] }), key: 'actions' }];
    </script>`,
    'examples/orders/src/tags.ts': "import { NTag as Chip } from 'naive-ui'; const cell = row => h(Chip, row.type)",
    'src/layouts/sidebar.vue':
      "<template><NMenu :options=\"[{ type: 'group', label: 'Finance', children: [] }]\" /></template>",
    'examples/orders/src/theme.scss': '.list { --status-tag-warning-text-color: 0 0 0; }',
    'examples/orders/src/colors.vue':
      '<template><n-color-picker v-model:value="themeColors.info" :disabled="false" /></template>'
  });
  const run = spawnSync(process.execPath, [cli, root], { encoding: 'utf8' });
  assert.equal(run.status, 1);
  assert.match(run.stderr, /src\/views\/orders.vue: manual action column/);
  assert.match(run.stderr, /examples\/orders\/src\/tags.ts: bare NTag/);
  assert.match(run.stderr, /src\/layouts\/sidebar.vue: hardcoded menu/);
  assert.match(run.stderr, /theme.scss: overrides frozen/);
  assert.match(run.stderr, /colors.vue: enabled NColorPicker/);
});

test('flags fixed right button cells, render methods, JSX, imports and inline column bindings', async t => {
  const files = {
    'src/a.tsx': "import { NButton as Btn } from 'naive-ui'; const a = { fixed: 'right', render: r => <Btn /> }",
    'src/b.js': "const b = { 'render'() { return h(NButton) }, 'fixed': 'right' }",
    'src/c.vue': '<template><NDataTable :columns="[{ key: \'actions\', render: r => h(NButton) }]" /></template>',
    'src/named.ts': "const renderCell = row => h(NButton); const a = { fixed: 'right', render: renderCell }",
    'src/d.ts': "const col = { key: 'action', render: customRender }",
    'examples/admin/columns.ts': "const col = { fixed: 'right' as const, render: () => h(UI.NButton) }"
  };
  const results = await findVisualContractViolations(await fixture(t, files));
  assert.deepEqual(
    results.map(result => result.split(':')[0]),
    Object.keys(files).sort()
  );
  for (const result of results) assert.match(result, /manual action column/);
});

test('rejects local group names, order tables, zone constants and built-in ID special cases', async t => {
  const files = {
    'src/sidebar.vue': '<template><NMenuItemGroup title="Orders" /></template>',
    'src/a.ts': "const MENU_GROUP_ORDER = ['orders', 'ai', 'system'] as const",
    'src/b.ts': "const overrides = { ...meta, zone: 'business' }",
    'src/c.ts': 'const weights = { business: 1, platform: 2 }',
    'src/d.ts': "const visible = menus.filter(item => item.id !== 'ai.root')",
    'src/e.ts': "const open = menu.zone !== 'demo'",
    'src/utils/menu.ts': 'const meta = { order: 99 }',
    'src/layouts/global-menu/header.ts': "const label = '系统管理'",
    'src/g.ts': "const zone = 'demo'",
    'src/h.ts': "switch (menu.zone) { case 'platform': return 1 }",
    'src/f.ts': "const directory = { type: 'directory', title: 'Stock' }"
  };
  const results = await findVisualContractViolations(await fixture(t, files));
  assert.deepEqual(
    results.map(result => result.split(':')[0]),
    Object.keys(files).sort()
  );
  for (const result of results) assert.match(result, /hardcoded menu/);
});

test('rejects enabled native and render pickers, direct writes and CSS token mutations', async t => {
  const files = {
    'src/colors.vue': '<template><input type="color" v-model="colors.error" /></template>',
    'src/controls.ts': 'const render = () => h(NColorPicker, { value: theme.themeColors.warning })',
    'src/changes.ts': 'theme.themeColors.info = color',
    'src/dom.ts': "el.style.setProperty('--status-tag-success-color', rgb)",
    'src/overrides.css': ':root { --warning-color: 12 34 56 }'
  };
  const results = await findVisualContractViolations(await fixture(t, files));
  assert.deepEqual(
    results.map(result => result.split(':')[0]),
    Object.keys(files).sort()
  );
});

test('a chip exception does not allow a second bare status tag or unrelated violations', async t => {
  const root = await fixture(t, {
    'src/views/ai/models/index.vue': '<template><NTag closable>alias</NTag><n-tag>{{ row.status }}</n-tag></template>',
    'src/components/common/code-viewer.vue': '<template><NTag type="warning">Pending</NTag></template>',
    'src/hooks/common/table-actions.ts': "const action = { key: 'actions', render }; h(NTag)",
    'src/utils/menu-zone.ts': "const palette = { successColor: '#000' }",
    'examples/admin/src/colors.ts': "settings.otherColor.warning = '#ff0'"
  });
  const results = await findVisualContractViolations(root);
  assert.equal(results.length, 5);
  assert.equal(results.filter(item => item.includes('bare NTag')).length, 3);
  assert.ok(results.some(item => item.includes('overrides semantic')));
  assert.ok(results.some(item => item.includes('writes otherColor')));
});

test('allows framework projections, toolbar buttons, normal fixed columns, literal text and primary editing', async t => {
  const root = await fixture(t, {
    'src/hooks/common/table-actions.ts': "const column = { key: 'actions', fixed: 'right', render }",
    'src/utils/menu-zone.ts': 'const MENU_ZONE_RANK = { overview: 0, business: 1, platform: 2, demo: 3 }',
    'src/router/elegant/routes.ts': "const home = { name: 'home', meta: { order: 1, zone: 'overview' } }",
    'src/components/common/code-viewer.vue': '<template><NTag>{{ language }}</NTag></template>',
    'src/views/ai/models/index.vue': '<template><NTag closable>alias</NTag></template>',
    'src/views/form.ts': "const fields = [{ key: 'input', label: t('fields'), children: childFields }]",
    'src/layouts/menu.ts':
      'const options = menus.map(m => ({ type: "group", key: m.id, label: m.title, children: m.children, zone: normalizeMenuZone(m.zone), order: m.order }))',
    'examples/admin/src/list.vue': `<script setup lang="ts">
      // h(NTag); const fake = { key: 'actions', render: () => h(NButton) };
      const actions = useTableActions(items);
      const columns = [{ fixed: 'right', render: renderStatusTag(kind, label) }, actions.column];
      const toolbar = () => h(NButton);
      theme.updateThemeColors('primary', color);
    </script>
    <template><NButton>Create</NButton><StatusTag kind="neutral" /><NColorPicker :value="themeColors.info" disabled /></template>`,
    'src/views/list.test.ts': "const invalidFixture = { key: 'actions', render };",
    'src/typings/components.d.ts': 'declare const NTag: unknown;'
  });
  const run = spawnSync(process.execPath, [cli, root], { encoding: 'utf8' });
  assert.equal(run.status, 0, run.stderr);
  assert.match(run.stdout, /passed/);
});

test('flags resurrected removed layout modes but allows the AdminLayout direction', async t => {
  const root = await fixture(t, {
    'src/layouts/modules/theme-drawer/modules/layout/modules/layout-mode.vue':
      '<template><div data-mode="vertical-mix" /></template>',
    'src/layouts/modules/global-menu/index.vue':
      "<script setup lang=\"ts\">const map = { horizontal: HorizontalMenu };</script>",
    'src/constants/app.ts': "const record = { 'top-hybrid-sidebar-first': 'x' };",
    'src/layouts/base-layout/index.vue':
      "<script setup lang=\"ts\">const horizontal = 'horizontal'; const mode = vertical ? vertical : horizontal;</script>"
  });
  const run = spawnSync(process.execPath, [cli, root], { encoding: 'utf8' });
  assert.equal(run.status, 1);
  assert.match(run.stderr, /layout-mode.vue: removed layout mode 'vertical-mix'/);
  assert.match(run.stderr, /global-menu\/index.vue: removed layout mode 'horizontal'/);
  assert.match(run.stderr, /constants\/app.ts: removed layout mode 'top-hybrid-sidebar-first'/);
  assert.doesNotMatch(run.stderr, /base-layout/);
});
