import { readdir, readFile } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { parse } from '@vue/compiler-sfc';
import { NodeTypes } from '@vue/compiler-dom';
import ts from 'typescript';

export const FRONTEND_ROOT = fileURLToPath(new URL('../', import.meta.url));

async function* walk(root, directory) {
  for (const entry of await readdir(path.join(root, directory), { withFileTypes: true })) {
    const file = `${directory}/${entry.name}`;
    if (entry.isDirectory()) {
      if (!['node_modules', 'dist', 'tests', '__tests__'].includes(entry.name)) yield* walk(root, file);
    } else if (entry.isFile() && !/\.(?:test|spec|d)\.[^.]+$/.test(entry.name)) {
      yield file;
    }
  }
}

export async function* visualSources(root, includeStyles = false) {
  const directories = await readdir(root);
  if (!directories.includes('src') && !directories.includes('examples'))
    throw new Error(`No src or examples in ${root}`);
  for (const dir of ['src', 'examples']) {
    if (!directories.includes(dir)) continue;
    for await (const file of walk(root, dir)) {
      if (!/\.(?:vue|[cm]?[jt]sx?)$/.test(file) && !(includeStyles && /\.(?:s?css|less|sass)$/.test(file))) continue;
      yield { file, source: await readFile(path.join(root, file), 'utf8') };
    }
  }
}

function* elements(node) {
  if (node.type === NodeTypes.ELEMENT) yield node;
  for (const child of node.children || []) yield* elements(child);
}

/** Keep scripts, template bindings and styles separate. Comments and text are not render code. */
export function parseVisualSource(file, source) {
  const scripts = [];
  const tags = [];
  function addScript(text, jsx) {
    scripts.push(
      ts.createSourceFile(file, text, ts.ScriptTarget.Latest, true, jsx ? ts.ScriptKind.TSX : ts.ScriptKind.TS)
    );
  }
  if (file.endsWith('.vue')) {
    const { descriptor, errors } = parse(source, { filename: file });
    if (errors.length) throw new Error(`${file}: ${errors.join('\n')}`);
    for (const block of [descriptor.script, descriptor.scriptSetup]) {
      if (block) addScript(block.content, block.lang?.endsWith('x'));
    }
    if (descriptor.template?.ast) {
      for (const tag of elements(descriptor.template.ast)) {
        tags.push(tag);
        for (const prop of tag.props) {
          if (['bind', 'if', 'else-if', 'on'].includes(prop.name) && prop.exp && !/^[\w$.]+$/.test(prop.exp.content))
            addScript(`(${prop.exp.content})`, false);
        }
      }
    }
  } else {
    addScript(source, file.endsWith('x'));
  }
  return { scripts, tags };
}

export function componentNames(scripts, name) {
  const names = new Set([name]);
  for (const script of scripts) {
    for (const stmt of script.statements) {
      if (!ts.isImportDeclaration(stmt) || stmt.moduleSpecifier.text !== 'naive-ui') continue;
      const imports = stmt.importClause?.namedBindings;
      if (!imports || !ts.isNamedImports(imports)) continue;
      for (const entry of imports.elements) {
        if (entry.propertyName?.text === name) names.add(entry.name.text);
      }
    }
  }
  return names;
}
