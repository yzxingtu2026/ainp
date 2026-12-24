import assert from 'node:assert/strict';
import { mkdir, mkdtemp, rm, writeFile } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { findThemeContractViolations } from './check-theme-contract.mjs';

async function writeSource(root, relative, content) {
  const target = path.join(root, relative);
  await mkdir(path.dirname(target), { recursive: true });
  await writeFile(target, content);
}

test('flags semantic color edits and accepts primary-only editing', async t => {
  const root = await mkdtemp(path.join(os.tmpdir(), 'theme-contract-'));
  t.after(() => rm(root, { recursive: true, force: true }));

  await writeSource(
    root,
    'src/views/bad-write/index.vue',
    "<script setup>themeStore.updateThemeColors('success', '#00ff00');</script><template><div /></template>"
  );
  await writeSource(
    root,
    'src/views/bad-variable/index.vue',
    '<script setup>themeStore.updateThemeColors(key, color);</script><template><div /></template>'
  );
  await writeSource(
    root,
    'src/views/bad-picker/index.vue',
    '<template><NColorPicker :value="themeStore.themeColors.success" @update:value="onUpdate" /></template>'
  );
  await writeSource(
    root,
    'src/views/bad-iterate/index.vue',
    '<template><div v-for="(_, key) in themeStore.themeColors"><NColorPicker :value="themeStore.themeColors[key]" /></div></template>'
  );
  await writeSource(
    root,
    'src/components/bad-other-color/index.vue',
    '<script setup>themeStore.otherColor.warning = "#ffcc00";</script><template><div /></template>'
  );
  await writeSource(
    root,
    'src/layouts/bad-assign/index.vue',
    '<script setup>Object.assign(themeStore, { otherColor: { info: "#123456" } });</script><template><div /></template>'
  );
  await writeSource(
    root,
    'src/views/bad-token/index.vue',
    '<style>.x { --status-tag-success-color: 0 255 0; }</style>'
  );
  await writeSource(root, 'src/styles/override.css', '.y { --status-tag-tint-alpha: 0.5; }');

  await writeSource(
    root,
    'src/views/good/index.vue',
    '<template><NColorPicker :value="themeStore.themeColors.primary" @update:value="onPrimary" /></template>'
  );
  await writeSource(
    root,
    'src/views/good-primary-call/index.vue',
    "<script setup>themeStore.updateThemeColors('primary', color);</script><template><div /></template>"
  );
  await writeSource(
    root,
    'src/views/good-locked-info/index.vue',
    '<template><NColorPicker :value="themeStore.themeColors.info" disabled /></template>'
  );
  await writeSource(
    root,
    'src/views/good-swatch/index.vue',
    '<template><div v-for="(color, key) in { primary: preset.themeColor, ...preset.otherColor }" :style="{ backgroundColor: color }" /></template>'
  );
  await writeSource(
    root,
    'src/components/common/status-tag.vue',
    '<style>.tag { --status-tag-base: var(--status-tag-neutral-color); background: rgb(var(--status-tag-base)); }</style>'
  );
  await writeSource(root, 'src/styles/css/status-tag.css', ':root { --status-tag-success-color: 82 196 26; }');
  await writeSource(
    root,
    'src/store/modules/theme/index.ts',
    'function updateThemeColors(key, color) { settings.otherColor[key] = color; }'
  );
  await writeSource(root, 'src/views/good.test.ts', "updateThemeColors('success', '#00ff00');");

  assert.deepEqual(await findThemeContractViolations(root), [
    'src/components/bad-other-color/index.vue: writes otherColor directly; semantic colors are controlled by the theme store',
    'src/layouts/bad-assign/index.vue: writes otherColor directly; semantic colors are controlled by the theme store',
    'src/styles/override.css: overrides frozen --status-tag-* semantic tokens',
    'src/views/bad-iterate/index.vue: color pickers iterated over all themeColors keys (semantic colors must stay locked)',
    'src/views/bad-iterate/index.vue: enabled NColorPicker bound to a semantic color',
    'src/views/bad-picker/index.vue: enabled NColorPicker bound to a semantic color',
    'src/views/bad-token/index.vue: overrides frozen --status-tag-* semantic tokens',
    "src/views/bad-variable/index.vue: updateThemeColors(key) must be called with the literal 'primary'",
    "src/views/bad-write/index.vue: updateThemeColors('success') writes a semantic key"
  ]);
});

test('passes on a clean tree', async t => {
  const root = await mkdtemp(path.join(os.tmpdir(), 'theme-contract-clean-'));
  t.after(() => rm(root, { recursive: true, force: true }));
  await writeSource(
    root,
    'src/views/good/index.vue',
    "<script setup>themeStore.updateThemeColors('primary', '#646cff');</script><template><NColorPicker :value=\"themeStore.themeColors.primary\" /></template>"
  );
  assert.deepEqual(await findThemeContractViolations(root), []);
});
