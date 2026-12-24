import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  normalizeNewlines,
  renderTemplatePreview,
  rewriteTemplateSources,
  templateFields,
  templateParts,
  templateReference,
  templateTextLength
} from '../../src/utils/workflow/template';

test('normalizeNewlines unifies CRLF and CR to LF and keeps blank lines and indentation', () => {
  assert.equal(normalizeNewlines('第一段\r\n\r\n  第二段\r第三段\n'), '第一段\n\n  第二段\n第三段\n');
  assert.equal(normalizeNewlines('无换行'), '无换行');
});

test('templateTextLength counts code points and UTF-8 bytes separately', () => {
  assert.deepEqual(templateTextLength('你好ab'), { chars: 4, bytes: 8 });
  assert.deepEqual(templateTextLength('👍'), { chars: 1, bytes: 4 });
  assert.deepEqual(templateTextLength('a\n\nb'), { chars: 4, bytes: 4 });
});

test('templateParts keeps newlines inside literal segments', () => {
  const parts = templateParts('第一段\n\n${$item/id}\n  ${$index}');
  assert.deepEqual(parts, [
    { text: '第一段\n\n' },
    { text: '${$item/id}', path: '$item/id' },
    { text: '\n  ' },
    { text: '${$index}', path: '$index' }
  ]);
});

test('renderTemplatePreview mirrors execution semantics for string prompts', () => {
  const sample = {
    input: { name: '小明', empty: null, count: 3, ok: true, obj: { a: 1 }, list: [{ id: 'A1' }] },
    nodes: { quote: { total: 42 } },
    item: { id: 42 },
    index: 3
  };
  assert.equal(renderTemplatePreview('固定文本\n\n第二段', sample), '固定文本\n\n第二段');
  assert.equal(
    renderTemplatePreview('你好 ${$input/name}\n\n  单号 ${$nodes/quote/total}-${$input/empty}', sample),
    '你好 小明\n\n  单号 42-'
  );
  assert.equal(renderTemplatePreview('${$input/name}', sample), '小明');
  assert.equal(renderTemplatePreview('第${$index}项 ${$item/id}', sample), '第3项 42');
  assert.equal(renderTemplatePreview('${$input/list/0/id}', sample), 'A1');
  assert.equal(renderTemplatePreview('${$input/count}/${$input/ok}', sample), '3/true');
  assert.equal(renderTemplatePreview('${$input/obj}', sample), undefined);
  assert.equal(renderTemplatePreview('x${$input/obj}', sample), undefined);
  assert.equal(renderTemplatePreview('${$input/missing}', sample), undefined);
  assert.equal(renderTemplatePreview('x${$nodes/gone/total}', sample), undefined);
  assert.equal(renderTemplatePreview('${$input/name}'), undefined);
  assert.equal(renderTemplatePreview('${$item/id}', { nodes: {} }), undefined);
});

test('renderTemplatePreview unescapes JSON pointer segments and keeps big integers', () => {
  const sample = { input: { 'a/b': { '~c': '值' }, big: 9007199254740993n } };
  assert.equal(renderTemplatePreview('${$input/a~1b/~0c}', sample), '值');
  assert.equal(renderTemplatePreview('单号${$input/big}', sample), '单号9007199254740993');
});

test('argument templates cover extension nodes such as web search and web read', () => {
  for (const type of ['ai.web_search', 'ai.web_read', 'action', 'agent']) {
    const config: Record<string, unknown> = {
      arguments: { query: '今日${$nodes/start/topic}', site: '${$input/domain}' },
      mapping: {}
    };
    assert.deepEqual([...templateFields(type, config)], [[config, 'arguments']]);
    rewriteTemplateSources(type, config, path => templateReference(path.replace('$nodes/start/', '$nodes/renamed/')));
    assert.equal((config.arguments as Record<string, string>).query, '今日${$nodes/renamed/topic}');
  }
  // Nodes without an arguments object yield nothing.
  assert.deepEqual([...templateFields('end', { mapping: { out: '$nodes/a/b' } })], []);
});
