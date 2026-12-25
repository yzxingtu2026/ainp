import path from 'node:path';
import { pathToFileURL } from 'node:url';
import ts from 'typescript';
import { findStatusTagViolations } from './check-status-tag.mjs';
import { findThemeContractViolations } from './check-theme-contract.mjs';
import { FRONTEND_ROOT, componentNames, parseVisualSource, visualSources } from './visual-sources.mjs';

const ACTION_FACTORY = 'src/hooks/common/table-actions.ts';
const ZONE_RANK = 'src/utils/menu-zone.ts';
const VERTICAL_OPTIONS = 'src/layouts/modules/global-menu/modules/vertical-menu-options.ts';
const HOME_ROUTES = 'src/router/elegant/routes.ts';

function value(node) {
  if (!node) return undefined;
  if (ts.isAsExpression(node) || ts.isParenthesizedExpression(node)) return value(node.expression);
  if (ts.isPrefixUnaryExpression(node) && ts.isNumericLiteral(node.operand)) return node.getText();
  return ts.isStringLiteralLike(node) || ts.isNumericLiteral(node) ? node.text : undefined;
}

function properties(node) {
  const fields = new Map();
  for (const prop of node.properties) {
    if (!prop.name) continue;
    const key = ts.isComputedPropertyName(prop.name) ? value(prop.name.expression) : prop.name.text;
    fields.set(key, prop.initializer ?? prop);
  }
  return fields;
}

function containsButton(node, names) {
  if (ts.isIdentifier(node) && names.has(node.text)) return true;
  return ts.forEachChild(node, child => containsButton(child, names));
}

// A right-fixed data column is legal. Check just its renderer, including named local renderers.
function buttonRenderers(scripts, buttons) {
  const renderers = new Set();
  function visit(node) {
    const fn = ts.isFunctionDeclaration(node) ? node : ts.isVariableDeclaration(node) && node.initializer;
    if (fn && node.name && ts.isFunctionLike(fn) && containsButton(fn, buttons)) renderers.add(node.name.text);
    ts.forEachChild(node, visit);
  }
  scripts.forEach(visit);
  return renderers;
}

function isManualColumn(fields, buttons, renderers) {
  const render = fields.get('render');
  if (!render) return false;
  if (/^actions?$/i.test(value(fields.get('key')))) return true;
  if (value(fields.get('fixed')) !== 'right') return false;
  if (containsButton(render, buttons)) return true;
  const ref = ts.isShorthandPropertyAssignment(render) ? render.name : render;
  return ts.isIdentifier(ref) && renderers.has(ref.text);
}

const MENU_FILE = /(?:^|\/)(?:[^/]*menu[^/]*|router|route|global-sider|sidebar)(?:\/|\.|$)/i;
const ZONES = ['overview', 'business', 'platform', 'demo'];
const GROUP_ID = /^(?:ai|operations|system|demo)\.root$/;
const GROUP_TITLE = /^(AI\s*中心|运维管理|运维|系统管理|系统|演示)$/;
const REMOVED_LAYOUT_MODES = ['vertical-mix', 'vertical-hybrid-header-first', 'top-hybrid-sidebar-first'];
// 'horizontal' survives only as the AdminLayout direction in base-layout; mode-selection surfaces must not use it.
const MODE_SELECTION_FILE = /(?:theme-drawer|global-menu|constants\/app|store\/modules\/(?:theme|app))/;

function isRemovedLayoutMode(text, file) {
  if (REMOVED_LAYOUT_MODES.includes(text)) return true;
  return text === 'horizontal' && MODE_SELECTION_FILE.test(file);
}

function isMenuObject(node, file) {
  const fields = properties(node);
  const type = value(fields.get('type'));
  const zone = value(fields.get('zone'));
  // The static home route owns the one overview declaration. Hidden generated routes are not sidebar groups.
  const parent = node.parent.parent;
  const home =
    file === HOME_ROUTES &&
    zone === 'overview' &&
    ts.isObjectLiteralExpression(parent) &&
    value(properties(parent).get('name')) === 'home';
  if (zone !== undefined && !home && (ZONES.includes(zone) || MENU_FILE.test(file))) return true;
  if (file !== ZONE_RANK && ZONES.filter(key => fields.has(key)).length >= 2) return true;
  if (MENU_FILE.test(file) && !home && value(fields.get('order')) !== undefined) return true;

  const tree = fields.has('children') && (MENU_FILE.test(file) || fields.has('routeKey') || fields.has('path'));
  if (['group', 'directory', 'menu'].includes(type) || (tree && file !== HOME_ROUTES)) {
    return ['label', 'title', 'name', 'order', 'key', 'parent_id'].some(key => value(fields.get(key)) !== undefined);
  }
  return false;
}

function isMenuConfig(node, file) {
  if (!node.initializer || file === ZONE_RANK) return false;
  const name = node.name.getText().replace(/[_'"]/g, '').toLowerCase();
  const config =
    /^(?:sidebar|sider|nav|menu|route)(?:menu)?(?:groups?|order|zones?|grouporder|groupnames?|groupmap|grouptitles?)$/;
  const ranking = /^(?:group(?:order|names|rank)|(?:menu)?zone(?:rank|order)s?)$/;
  const local =
    MENU_FILE.test(file) &&
    /^(groups?|rank|labels|titles|zones|menus|order)$/.test(name) &&
    ts.isVariableDeclaration(node);
  if (ts.isVariableDeclaration(node) && name === 'zone' && ZONES.includes(value(node.initializer))) return true;
  if (!config.test(name) && !ranking.test(name) && !local) return false;
  let init = node.initializer;
  while (ts.isAsExpression(init) || ts.isSatisfiesExpression(init) || ts.isParenthesizedExpression(init))
    init = init.expression;
  if (ts.isCallExpression(init) && init.expression.getText() === 'Object.freeze') init = init.arguments[0];
  if (!init) return false;
  if (ts.isArrayLiteralExpression(init))
    return init.elements.some(
      item =>
        value(item) !== undefined ||
        (ts.isObjectLiteralExpression(item) &&
          [...properties(item).values()].some(field => value(field) !== undefined && value(field) !== 'group'))
    );
  if (ts.isObjectLiteralExpression(init)) return [...properties(init).values()].some(item => value(item) !== undefined);
  return value(init) !== undefined;
}

function isHardcodedMenu(node, file) {
  if (ts.isObjectLiteralExpression(node)) return isMenuObject(node, file);
  if (ts.isVariableDeclaration(node) || ts.isPropertyAssignment(node)) return isMenuConfig(node, file);
  if (!ts.isStringLiteralLike(node)) return false;
  if (GROUP_ID.test(node.text)) return true;
  if (MENU_FILE.test(file) && GROUP_TITLE.test(node.text)) return true;
  if (ts.isArrayLiteralExpression(node.parent) && GROUP_TITLE.test(node.text) && node.parent.elements.length > 1)
    return true;
  if (
    ts.isCaseClause(node.parent) &&
    ZONES.includes(node.text) &&
    /zone/i.test(node.parent.parent.parent.expression.getText())
  )
    return true;
  if (!ts.isBinaryExpression(node.parent)) return false;
  const expr = node.parent.getText();
  if (ZONES.includes(node.text) && file !== ZONE_RANK && /\bzone\b|menuZone/i.test(expr)) {
    return !(file === VERTICAL_OPTIONS && node.text === 'demo');
  }
  return (
    (MENU_FILE.test(file) || /menu/i.test(expr)) &&
    /^(ai|operations|system|demo)$/.test(node.text) &&
    /\.(key|name|id|label|title)\b/.test(expr)
  );
}

async function findColumnAndMenuViolations(root) {
  const violations = [];
  for await (const { file, source } of visualSources(root)) {
    const { scripts, tags } = parseVisualSource(file, source);
    const buttons = componentNames(scripts, 'NButton');
    const renderers = source.includes('NButton') ? buttonRenderers(scripts, buttons) : new Set();
    const found = new Set();
    function visit(node) {
      if (
        file !== ACTION_FACTORY &&
        ts.isObjectLiteralExpression(node) &&
        isManualColumn(properties(node), buttons, renderers)
      ) {
        found.add('manual action column: use the column returned by useTableActions');
      }
      if (isHardcodedMenu(node, file)) found.add('hardcoded menu group/order/zone: use Menu Registry metadata');
      ts.forEachChild(node, visit);
    }
    scripts.forEach(visit);
    for (const tag of tags) {
      if (
        /^(NMenuItemGroup|n-menu-item-group)$/.test(tag.tag) &&
        tag.props.some(p => p.name === 'title' || p.name === 'label')
      ) {
        found.add('hardcoded menu group/order/zone: use Menu Registry metadata');
      }
    }
    for (const issue of found) violations.push(`${file}: ${issue}`);
  }
  return violations;
}

async function findRemovedLayoutModeViolations(root) {
  const violations = [];
  for await (const { file, source } of visualSources(root)) {
    const { scripts, tags } = parseVisualSource(file, source);
    const found = new Set();
    function visit(node) {
      if (ts.isStringLiteralLike(node) && isRemovedLayoutMode(node.text, file)) found.add(node.text);
      if (ts.isPropertyAssignment(node) && ts.isIdentifier(node.name) && isRemovedLayoutMode(node.name.text, file))
        found.add(node.name.text);
      ts.forEachChild(node, visit);
    }
    scripts.forEach(visit);
    for (const tag of tags) {
      for (const prop of tag.props) {
        if (prop.value && isRemovedLayoutMode(prop.value.content, file)) found.add(prop.value.content);
      }
    }
    for (const mode of found) violations.push(`${file}: removed layout mode '${mode}' must not be resurrected`);
  }
  return violations;
}

export async function findVisualContractViolations(root = FRONTEND_ROOT) {
  const results = await Promise.all([
    findColumnAndMenuViolations(root),
    findStatusTagViolations(root),
    findThemeContractViolations(root),
    findRemovedLayoutModeViolations(root)
  ]);
  return results.flat().sort();
}

if (process.argv[1] && pathToFileURL(path.resolve(process.argv[1])).href === import.meta.url) {
  const violations = await findVisualContractViolations(process.argv[2]);
  if (violations.length) {
    console.error(violations.join('\n'));
    process.exitCode = 1;
  } else {
    console.log('Admin visual contract check passed.');
  }
}
