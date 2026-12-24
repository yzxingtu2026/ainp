import assert from 'node:assert/strict';
import { mkdir, mkdtemp, rm, writeFile } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { findStatusTagViolations } from './check-status-tag.mjs';

async function writeVue(root, relative, content) {
  const target = path.join(root, relative);
  await mkdir(path.dirname(target), { recursive: true });
  await writeFile(target, content);
}

test('flags bare NTag status tags and accepts StatusTag / allowlist', async t => {
  const root = await mkdtemp(path.join(os.tmpdir(), 'status-tag-'));
  t.after(() => rm(root, { recursive: true, force: true }));

  await writeVue(root, 'src/views/bad-template/index.vue', '<template><NTag type="success">已启用</NTag></template>');
  await writeVue(
    root,
    'src/views/bad-script/index.vue',
    "<script setup lang=\"ts\">import { NTag } from 'naive-ui';import { h } from 'vue';const render = () => h(NTag, { type: 'success' }, { default: () => ' ok' });</script><template><div /></template>"
  );
  await writeVue(root, 'src/views/good/index.vue', '<template><StatusTag kind="success" label="已启用" /></template>');
  await writeVue(
    root,
    'src/views/import-only/index.vue',
    '<script setup lang="ts">import { NTag } from \'naive-ui\';</script><template><div /></template>'
  );
  await writeVue(root, 'src/views/ai/models/index.vue', '<template><NTag closable>alias</NTag></template>');
  await writeVue(root, 'src/components/common/code-viewer.vue', '<template><NTag size="small">ts</NTag></template>');

  assert.deepEqual(await findStatusTagViolations(root), [
    'src/views/bad-script/index.vue: bare NTag (1) must use StatusTag/renderStatusTag or be allowlisted',
    'src/views/bad-template/index.vue: bare NTag (2) must use StatusTag/renderStatusTag or be allowlisted'
  ]);
});

test('passes on a clean tree', async t => {
  const root = await mkdtemp(path.join(os.tmpdir(), 'status-tag-clean-'));
  t.after(() => rm(root, { recursive: true, force: true }));
  await writeVue(root, 'src/views/good/index.vue', '<template><StatusTag kind="neutral" label="自定义" /></template>');
  assert.deepEqual(await findStatusTagViolations(root), []);
});
