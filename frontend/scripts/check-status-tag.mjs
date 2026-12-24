import { readdir, readFile } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const DEFAULT_ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');

/**
 * Whitelist of legitimate non-status/type NTag usages (Issue #393 / #392 gate).
 * Status/type/enum/health/risk tags must render through StatusTag / renderStatusTag / CodeTag.
 * Entries below are interactive chips, code meta info, count badges or error-message bodies.
 * Adding an entry requires review; do not use it to bypass the StatusTag contract.
 */
export const STATUS_TAG_ALLOWLIST = new Map([
  ['src/components/common/code-viewer.vue', 'code language meta tag'],
  ['src/views/ai/models/index.vue', 'closable alias chips (interactive)'],
  ['src/views/notification/list/index.vue', 'unread count badge'],
  ['src/views/operations/notification-deliveries/index.vue', 'error message body block'],
  ['src/views/system/profile/index.vue', 'role name entity chips']
]);

async function collectVueFiles(directory) {
  let entries;
  try {
    entries = await readdir(directory, { withFileTypes: true });
  } catch (error) {
    if (error.code === 'ENOENT') return [];
    throw error;
  }
  const nested = await Promise.all(
    entries.map(entry => {
      const target = path.join(directory, entry.name);
      return entry.isDirectory() ? collectVueFiles(target) : path.extname(entry.name) === '.vue' ? [target] : [];
    })
  );
  return nested.flat();
}

function stripImports(source) {
  return source.replace(/import\s+[\s\S]*?from\s+['"][^'"]+['"];?/g, '').replace(/import\s+['"][^'"]+['"];?/g, '');
}

export async function findStatusTagViolations(root = DEFAULT_ROOT) {
  const violations = [];
  for (const sub of ['src/views', 'src/components']) {
    for (const file of await collectVueFiles(path.join(root, sub))) {
      const relativePath = path.relative(root, file).split(path.sep).join('/');
      if (STATUS_TAG_ALLOWLIST.has(relativePath)) continue;
      const source = await readFile(file, 'utf8');
      const usages = stripImports(source).match(/\bNTag\b|\bn-tag\b/g);
      if (usages) {
        violations.push(
          `${relativePath}: bare NTag (${usages.length}) must use StatusTag/renderStatusTag or be allowlisted`
        );
      }
    }
  }
  return violations.sort();
}

if (process.argv[1] && pathToFileURL(path.resolve(process.argv[1])).href === import.meta.url) {
  const violations = await findStatusTagViolations();
  if (violations.length) {
    console.error('Status/type tags must render through StatusTag (Issue #393).');
    for (const violation of violations) console.error(`- ${violation}`);
    process.exitCode = 1;
  } else {
    console.log('Status tag contract check passed.');
  }
}
