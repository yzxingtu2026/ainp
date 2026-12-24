import path from 'node:path';
import { pathToFileURL } from 'node:url';
import ts from 'typescript';
import { FRONTEND_ROOT, componentNames, parseVisualSource, visualSources } from './visual-sources.mjs';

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

function stripImports(source) {
  return source.replace(/import\s+[\s\S]*?from\s+['"][^'"]+['"];?/g, '').replace(/import\s+['"][^'"]+['"];?/g, '');
}

function findSemanticUpdateCalls(source) {
  const violations = [];
  const callPattern = /updateThemeColors\s*\(\s*([^,)\s]+)/g;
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

function findFreeSemanticPickers(file, source) {
  const violations = [];
  if (!/NColorPicker|n-color-picker|type\s*=\s*['"]color/.test(source)) return violations;
  const { scripts, tags } = parseVisualSource(file, source);
  const names = componentNames(scripts, 'NColorPicker');
  names.add('n-color-picker');
  const semantic =
    /\botherColor\b|\bthemeColors\s*\[(?!\s*['"]primary['"]\s*\])|\b(?:info|success|warning|error)(?:Color)?\b/;
  for (const tag of tags) {
    const native =
      tag.tag === 'input' && tag.props.some(prop => prop.name === 'type' && prop.value?.content === 'color');
    if (!native && !names.has(tag.tag)) continue;
    const disabled = tag.props.some(
      prop =>
        prop.name === 'disabled' ||
        (prop.name === 'bind' && prop.arg?.content === 'disabled' && prop.exp?.content === 'true')
    );
    if (!disabled && tag.props.some(prop => semantic.test(prop.exp?.content || ''))) {
      violations.push('enabled NColorPicker bound to a semantic color');
    }
  }
  function visit(node) {
    if (ts.isCallExpression(node) && names.has(node.arguments[0]?.text)) {
      const props = node.arguments[1]?.getText() || '';
      if (semantic.test(props) && !/\bdisabled:\s*true\b/.test(props)) {
        violations.push('enabled NColorPicker bound to a semantic color');
      }
    }
    ts.forEachChild(node, visit);
  }
  scripts.forEach(visit);
  if (
    tags.some(tag =>
      tag.props.some(prop => prop.name === 'for' && /\b(?:in|of)\s+(?:\w+\.)?themeColors\b/.test(prop.exp?.content))
    )
  ) {
    violations.push('color pickers iterated over all themeColors keys (semantic colors must stay locked)');
  }
  return violations;
}

export async function findThemeContractViolations(root = FRONTEND_ROOT) {
  const violations = [];
  for await (const { file: relativePath, source: raw } of visualSources(root, true)) {
    const source = stripImports(raw.replace(/<!--[\s\S]*?-->|\/\*[\s\S]*?\*\/|^\s*\/\/.*$/gm, ''));
    const fileIssues = [];

    const frozenTokenPattern =
      /--status-tag-(?:tint-alpha|(?:success|warning|info|danger|neutral|processing)-(?:text-)?color)(?:['"]?\s*:|['"]\s*,)/;
    if (relativePath !== STATUS_TAG_TOKEN_FILE && frozenTokenPattern.test(source)) {
      fileIssues.push('overrides frozen --status-tag-* semantic tokens');
    }

    if (!THEME_CONTRACT_ALLOWLIST.has(relativePath)) {
      fileIssues.push(...findSemanticUpdateCalls(source));
      fileIssues.push(...findFreeSemanticPickers(relativePath, raw));

      if (
        /--(?:success|warning|error|info)-color(?:-\d+)?(?:['"]?\s*:|['"]\s*,)|\b(?:success|warning|error|info)Color['"]?\s*:/.test(
          source
        )
      ) {
        fileIssues.push('overrides semantic theme colors');
      }
      if (/\bthemeColors\s*(?:\.(?:success|warning|error|info)|\[[^\]]+\])\s*=(?!=)/.test(source)) {
        fileIssues.push('writes themeColors directly');
      }
      if (/\botherColor['"]?\s*(\.\w+|\[[^\]]*\])?\s*[:=][^=]/.test(source)) {
        fileIssues.push('writes otherColor directly; semantic colors are controlled by the theme store');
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
