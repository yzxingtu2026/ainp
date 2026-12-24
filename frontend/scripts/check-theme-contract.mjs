import { readdir, readFile } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const DEFAULT_ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');

/**
 * Theme contract gate (Issue #394, merged into the #392 contract gate).
 * Semantic colors (info/success/warning/error) are owned by the design system:
 * no free semantic color pickers, no semantic writes through updateThemeColors,
 * no --status-tag-* token overrides outside the frozen palette file,
 * no direct otherColor writes in business code. Only primary is editable.
 */
export const THEME_CONTRACT_ALLOWLIST = new Map([
  ['src/store/modules/theme/index.ts', 'theme store guard implementation'],
  ['src/store/modules/theme/shared.ts', 'theme settings init/migration'],
  ['src/theme/settings.ts', 'framework default theme settings'],
  ['src/theme/semantic.ts', 'controlled semantic palette registry'],
  ['src/theme/preset/packs.ts', 'controlled brand preset packs']
]);

const STATUS_TAG_TOKEN_FILE = 'src/styles/css/status-tag.css';
const BUSINESS_DIRS = ['src/views', 'src/components', 'src/layouts', 'src/hooks'];
const SCAN_EXTENSIONS = new Set(['.vue', '.ts', '.css', '.scss']);

async function collectFiles(directory) {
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
      if (entry.isDirectory()) return collectFiles(target);
      if (entry.name.endsWith('.d.ts') || entry.name.includes('.test.')) return [];
      return SCAN_EXTENSIONS.has(path.extname(entry.name)) ? [target] : [];
    })
  );
  return nested.flat();
}

function stripImports(source) {
  return source.replace(/import\s+[\s\S]*?from\s+['"][^'"]+['"];?/g, '').replace(/import\s+['"][^'"]+['"];?/g, '');
}

function findSemanticUpdateCalls(source) {
  const violations = [];
  const callPattern = /updateThemeColors\(\s*([^,)\s]+)/g;
  for (const match of source.matchAll(callPattern)) {
    const firstArg = match[1];
    if (/^['"](info|success|warning|error)['"]$/.test(firstArg)) {
      violations.push(`updateThemeColors(${firstArg}) writes a semantic key`);
    } else if (firstArg !== "'primary'" && firstArg !== '"primary"') {
      violations.push(`updateThemeColors(${firstArg}) must be called with the literal 'primary'`);
    }
  }
  return violations;
}

function findFreeSemanticPickers(source) {
  const violations = [];
  const pickerPattern = /<(?:NColorPicker|n-color-picker)\b[^>]*>/g;
  for (const match of source.matchAll(pickerPattern)) {
    const tag = match[0];
    if (/\bdisabled\b/.test(tag)) continue;
    if (/otherColor|themeColors\.(info|success|warning|error)|themeColors\[/.test(tag)) {
      violations.push('enabled NColorPicker bound to a semantic color');
    }
  }
  if (/v-for="[^"]*\bin\s+themeStore\.themeColors"/.test(source) && /NColorPicker|n-color-picker/.test(source)) {
    violations.push('color pickers iterated over all themeColors keys (semantic colors must stay locked)');
  }
  return violations;
}

export async function findThemeContractViolations(root = DEFAULT_ROOT) {
  const violations = [];
  for (const file of await collectFiles(path.join(root, 'src'))) {
    const relativePath = path.relative(root, file).split(path.sep).join('/');
    const source = stripImports(await readFile(file, 'utf8'));
    const fileIssues = [];

    const frozenTokenPattern =
      /--status-tag-(?:tint-alpha|(?:success|warning|info|danger|neutral|processing)-(?:text-)?color)\s*:/;
    if (relativePath !== STATUS_TAG_TOKEN_FILE && frozenTokenPattern.test(source)) {
      fileIssues.push('overrides frozen --status-tag-* semantic tokens');
    }

    if (!THEME_CONTRACT_ALLOWLIST.has(relativePath)) {
      fileIssues.push(...findSemanticUpdateCalls(source));
      fileIssues.push(...findFreeSemanticPickers(source));

      if (BUSINESS_DIRS.some(dir => relativePath.startsWith(`${dir}/`))) {
        if (/\botherColor\s*(\.\w+|\[[^\]]*\])?\s*[:=][^=]/.test(source)) {
          fileIssues.push('writes otherColor directly; semantic colors are controlled by the theme store');
        }
      }
    }

    for (const issue of fileIssues) violations.push(`${relativePath}: ${issue}`);
  }
  return violations.sort();
}

if (process.argv[1] && pathToFileURL(path.resolve(process.argv[1])).href === import.meta.url) {
  const violations = await findThemeContractViolations();
  if (violations.length) {
    console.error('Theme contract violated: semantic tokens are design-system owned (Issue #394).');
    for (const violation of violations) console.error(`- ${violation}`);
    process.exitCode = 1;
  } else {
    console.log('Theme contract check passed.');
  }
}
