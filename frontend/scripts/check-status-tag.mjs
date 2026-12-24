import path from 'node:path';
import { pathToFileURL } from 'node:url';
import ts from 'typescript';
import { FRONTEND_ROOT, componentNames, parseVisualSource, visualSources } from './visual-sources.mjs';

/**
 * Whitelist of legitimate non-status/type NTag usages (Issue #393 / #392 gate).
 * Status/type/enum/health/risk tags must render through StatusTag / renderStatusTag / CodeTag.
 * Entries below are interactive chips, code meta info, count badges or error-message bodies.
 * Adding an entry requires review; do not use it to bypass the StatusTag contract.
 */
// Match the reviewed use as well as its path. A second status tag must still fail in the same file.
export const STATUS_TAG_ALLOWLIST = new Map([
  [
    'src/components/common/code-viewer.vue',
    /{{\s*language\s*}}|>(?:ts|js|json|go|python|sql|yaml|html|css|sh|bash)<\//i
  ], // code language
  ['src/views/ai/models/index.vue', /\bclosable\b/], // interactive alias chip
  ['src/views/notification/list/index.vue', /\bunreadCount\b/], // unread count
  ['src/views/operations/notification-deliveries/index.vue', /\bdetail\.last_error\b/], // error body
  ['src/views/system/profile/index.vue', /\brole\.name\b/] // role entity
]);

export async function findStatusTagViolations(root = FRONTEND_ROOT) {
  const violations = [];
  for await (const { file, source } of visualSources(root)) {
    if (!/\bNTag\b|\bn-tag\b/.test(source)) continue;
    const { scripts, tags } = parseVisualSource(file, source);
    const names = componentNames(scripts, 'NTag');
    names.add('n-tag');
    const allowed = STATUS_TAG_ALLOWLIST.get(file);
    let usages = 0;
    for (const tag of tags) {
      const dynamic =
        tag.tag === 'component' &&
        tag.props.some(
          prop =>
            (prop.name === 'is' && names.has(prop.value?.content)) ||
            (prop.arg?.content === 'is' && names.has(prop.exp?.content?.replace(/['"]/g, '')))
        );
      if ((!dynamic && !names.has(tag.tag)) || allowed?.test(tag.loc.source)) continue;
      usages += tag.isSelfClosing ? 1 : 2;
    }
    function visit(node) {
      if (ts.isImportDeclaration(node)) return;
      if (ts.isIdentifier(node) && names.has(node.text) && !allowed?.test(node.parent.getText())) usages++;
      ts.forEachChild(node, visit);
    }
    scripts.forEach(visit);
    if (usages) violations.push(`${file}: bare NTag (${usages}) must use StatusTag/renderStatusTag or be allowlisted`);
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
