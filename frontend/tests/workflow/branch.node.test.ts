import assert from 'node:assert/strict';
import { test } from 'node:test';
import type { Graph } from '../../src/utils/workflow/graph';
import { duplicateNode, fromCanvas, toCanvas } from '../../src/utils/workflow/graph';
import { editableRules, summarizeRule, validBranch } from '../../src/utils/workflow/branch';
import { sameRunGraph } from '../../src/utils/workflow/draft-run';
import { branchDraftIssue } from '../../src/views/ai/workflow-editor/catalog';
import { bindPlan } from '../../src/views/ai/workflow-editor/binding';

const graph: Graph = {
  schema_version: 1,
  nodes: [
    { id: 'order', type: 'trigger.manual', config: {}, position: { x: 0, y: 0 } },
    { id: 'gate', type: 'branch', config: { condition: '$nodes/order/ok' }, position: { x: 1, y: 0 } }
  ],
  edges: [{ source: 'order', target: 'gate' }]
};

test('opening a legacy graph and saving a draft migrates the rule and preserves run history', () => {
  const canvas = toCanvas(graph);
  const saved = fromCanvas(canvas.nodes, canvas.edges);
  assert.deepEqual(saved.nodes[1].config, { match: 'all', rules: [{ left: '$nodes/order/ok', operator: 'is_true' }] });
  assert.deepEqual(graph.nodes[1].config, { condition: '$nodes/order/ok' });
  assert.ok(sameRunGraph(graph, saved));
});
test('rule summary uses variable and operator labels and preserves literal types', () => {
  const label = (p: string) => (p === '$input/value' ? '订单金额' : '预期金额');
  assert.equal(
    summarizeRule({ left: '$input/value', operator: 'eq', right: { path: '$input/expected' } }, label, () => '等于'),
    '订单金额 等于 预期金额'
  );
  assert.equal(
    summarizeRule({ left: '$input/value', operator: 'gt', right: 123n }, label, () => '大于'),
    '订单金额 大于 123'
  );
  assert.equal(
    summarizeRule(
      editableRules(graph.nodes[1].config)[0],
      () => '支付成功',
      () => '为真'
    ),
    '支付成功 为真'
  );
  assert.equal(
    summarizeRule({ left: '$input/status', operator: 'eq', right: 'active' }, label, () => '等于'),
    '预期金额 等于 active'
  );
});
test('checks both reference edges, bounds, operator arity and explicit null', () => {
  const rule = { left: '$input', operator: 'eq', right: null };
  const valid = (config: Record<string, unknown>) => validBranch(config, p => typeof p === 'string' && p === '$input');
  assert.ok(valid({ rules: Array(16).fill(rule) }));
  for (const config of [
    { rules: [] },
    { rules: Array(17).fill(rule) },
    { match: 'none', rules: [rule] },
    { condition: '$input', rules: [rule] },
    { rules: [{ ...rule, right: [] }] },
    { rules: [{ ...rule, right: {} }] },
    { rules: [{ ...rule, operator: 'is_true' }] },
    { rules: [{ left: '$input', operator: 'eq' }] },
    { rules: [{ ...rule, operator: 'unknown' }] }
  ])
    assert.equal(valid(config), false);
  for (const field of ['left', 'right']) {
    const node = {
      ...graph.nodes[1],
      config: { rules: [{ ...rule, [field]: field === 'left' ? '$nodes/order' : { path: '$nodes/order' } }] }
    };
    assert.equal(branchDraftIssue(graph, node), undefined);
    assert.equal(branchDraftIssue({ ...graph, edges: [] }, node), 'workflow.branchInvalid');
  }
});
test('dragging a variable into a condition plans its edge and duplication clears only upstream references', () => {
  const plan = bindPlan({ ...graph, edges: [] }, '$nodes/order/amount', { nodeId: 'gate', key: 'left:0' });
  assert.deepEqual(plan, {
    ok: true,
    edge: { source: 'order', target: 'gate', source_handle: 'default' },
    config: { match: 'all', rules: [{ left: '$nodes/order/amount', operator: 'is_true' }] }
  });
  const source = toCanvas(graph).nodes[1];
  source.data.config = {
    match: 'any',
    rules: [
      { left: '$nodes/order/a', operator: 'eq', right: { path: '$nodes/order/b' } },
      { left: '$input/a', operator: 'eq', right: '$nodes/literal' }
    ]
  };
  assert.deepEqual(duplicateNode(source, '条件', '副本').data.config, {
    match: 'any',
    rules: [
      { left: '', operator: 'eq', right: { path: '' } },
      { left: '$input/a', operator: 'eq', right: '$nodes/literal' }
    ]
  });
});
