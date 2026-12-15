import { test } from 'node:test';
import assert from 'node:assert/strict';
import { duplicateNode, fromCanvas, toCanvas } from '@/utils/workflow/graph';
import {
  bodyOf,
  bodyHeaderHeight,
  containerAt,
  containerSize,
  entryHandle,
  placementIssue,
  withinBody,
  bodyInset
} from '@/utils/workflow/iteration';
import { iterationProgress, iterationRounds } from '@/utils/workflow/iteration-runs';
import { describe, iterationIssue, validDraft } from '@/views/ai/workflow-editor/catalog';
import { catalog, child, example, record } from './iteration-fixture';

test('backend fixture round-trips through the subflow; child IDs and entry edges are canvas-local', () => {
  const graph = example();
  bodyOf(graph.nodes[2].config).nodes[0].position = { x: -200, y: -160 };
  const second = structuredClone(graph.nodes[2]);
  second.id = 'another';
  graph.nodes.push(second);
  const model = toCanvas(graph);
  const children = model.nodes.filter(n => n.parentId);
  assert.equal(children.length, 2);
  assert.notEqual(children[0].id, children[1].id);
  assert.deepEqual(children[0].position, bodyInset);
  assert.equal(children[0].extent, 'parent');
  assert.equal(model.edges.filter(e => e.sourceHandle === entryHandle).length, 2);
  assert.deepEqual(fromCanvas(model.nodes, model.edges), graph);
});
test('validates array inputs, local bindings, output fields, entry reachability and terminal placement', () => {
  const graph = example(),
    loop = graph.nodes[2],
    body = bodyOf(loop.config);
  assert.ok(validDraft(graph, catalog));
  assert.equal(describe(loop, catalog).output?.properties?.details.items?.type, 'string');
  for (const path of ['$input/id', '$nodes/accounts/items/0/id', '$index/0', '$item/absent']) {
    body.nodes[0].config.mapping = { id: path };
    assert.equal(validDraft(graph, catalog), false, path);
  }
  body.nodes[0].config.mapping = { id: '$index' };
  assert.ok(validDraft(graph, catalog));
  loop.config.output = { details: '$nodes/detail/missing' };
  assert.equal(iterationIssue(graph, loop, catalog), 'workflow.iterationOutputInvalid');
  loop.config.output = { details: '$nodes/detail/id' };
  loop.config.input = '$nodes/accounts/items/0/id';
  assert.equal(iterationIssue(graph, loop, catalog), 'workflow.iterationInputInvalid');
  loop.config.input = '$input/accounts';
  body.nodes.push(child('control', 'iteration.continue'));
  assert.equal(iterationIssue(graph, loop, catalog), 'workflow.iterationEntryInvalid');
  body.edges.push({ source: 'detail', target: 'control' });
  assert.ok(validDraft(graph, catalog));
  body.nodes.push(child('after', 'iteration.continue'));
  body.edges = [
    { source: 'detail', target: 'control' },
    { source: 'control', target: 'after' }
  ];
  assert.equal(iterationIssue(graph, loop, catalog), 'workflow.iterationEntryInvalid');
  body.edges = [{ source: 'detail', target: 'control' }];
  body.edges.push({ source: 'control', target: 'detail' });
  assert.equal(validDraft(graph, catalog), false);
  body.edges.pop();
  body.nodes[1].type = 'iteration';
  assert.equal(iterationIssue(graph, loop, catalog), 'workflow.iterationNested');
  assert.equal(validDraft({ ...graph, nodes: [child('stop', 'iteration.break')], edges: [] }, catalog), false);
});
test('copy remaps child IDs, edges, HTTP templates, branch operands and outputs without changing literals', () => {
  const graph = example(),
    loop = graph.nodes[2],
    body = bodyOf(loop.config);
  const http = child('h', 'http'),
    branch = child('b', 'branch');
  http.config.body = { value: 'pre ${$nodes/detail/id}', literal: '$nodes/detail/id' };
  branch.config.rules = [{ left: '$nodes/detail/id', operator: 'eq', right: { path: '$nodes/h' } }];
  body.nodes.push(http, branch);
  body.edges.push({ source: 'detail', target: 'h' }, { source: 'h', target: 'b' });
  const source = toCanvas(graph).nodes.find(n => n.id === loop.id)!;
  const copy = duplicateNode(source, 'Accounts', ' copy').data.config,
    cloned = bodyOf(copy);
  const [a, b, c] = cloned.nodes;
  assert.equal(copy.input, '');
  assert.deepEqual(copy.output, { details: '$nodes/' + a.id + '/id' });
  assert.deepEqual(cloned.edges, [
    { source: a.id, target: b.id },
    { source: b.id, target: c.id }
  ]);
  assert.deepEqual(b.config.body, { value: 'pre ${$nodes/' + a.id + '/id}', literal: '$nodes/detail/id' });
  assert.deepEqual(c.config.rules, [
    { left: '$nodes/' + a.id + '/id', operator: 'eq', right: { path: '$nodes/' + b.id } }
  ]);
  assert.deepEqual(a.config.mapping, { id: '$item/id' });
  assert.equal(body.nodes[0].id, 'detail');
});
test('drag hit testing and placement agree with the child bounds and permitted scope', () => {
  const nodes = toCanvas(example()).nodes,
    loop = nodes.find(n => n.id === 'loop')!;
  assert.equal(containerAt(nodes, { x: loop.position.x + 350, y: 200 })?.id, 'loop');
  assert.equal(containerAt(nodes, { x: -200, y: -200 }), undefined);
  assert.deepEqual(withinBody({ x: -10, y: 0 }), bodyInset);
  assert.deepEqual(containerSize([]), { width: 360, height: 220 });
  assert.equal(bodyInset.y, bodyHeaderHeight);
  for (const kind of ['iteration', 'trigger.manual', 'end']) assert.ok(placementIssue(kind, true));
  for (const kind of ['iteration.continue', 'iteration.break']) assert.ok(placementIssue(kind, false));
  assert.equal(placementIssue('action', true), undefined);
});
test('round outcomes respect control precedence, skip reasons and real null outputs', () => {
  const loop = example().nodes[2],
    body = bodyOf(loop.config);
  body.nodes.push(child('stop', 'iteration.break'), child('next', 'iteration.continue'));
  const parent = record('loop', {
    input_json: { input_length: 9, executed: 4, skip_errors: [{ index: 1, reason: 'invalid item' }] }
  });
  const rows = ['detail', 'detail', 'next', 'next', 'stop'].map((id, i) =>
    record(id, { parent_run_id: parent.id, item_index: Math.min(3, i) })
  );
  rows.push(record('stop', { parent_run_id: 'other-loop', item_index: 0 }));
  const rounds = iterationRounds(parent, rows, body);
  assert.deepEqual(
    rounds.map(r => r.status),
    ['completed', 'skipped', 'continued', 'broken']
  );
  assert.deepEqual(
    rounds.map(r => r.placeholder),
    [false, true, true, true]
  );
  assert.equal(rounds[1].reason, 'invalid item');
  assert.equal(iterationProgress(parent, rows, loop, {}, null), '4/9');
});

test('cancelled and unexecuted rounds stay factual and unknown denominators show only the executed count', () => {
  const loop = example().nodes[2],
    body = bodyOf(loop.config);
  const parent = record('loop', {
    status: 'cancelled',
    input_json: { input_length: 9, executed: 3 }
  });
  const rows = [
    record('detail', { parent_run_id: parent.id, item_index: 0 }),
    record('detail', { parent_run_id: parent.id, item_index: 1, status: 'cancelled' })
  ];
  const rounds = iterationRounds(parent, rows, body);
  assert.deepEqual(
    rounds.map(r => r.status),
    ['completed', 'cancelled', 'pending']
  );
  assert.equal(iterationProgress(parent, rows, loop, {}, null), '3/9');
  const unknown = record('loop', { input_json: { executed: 4 } });
  assert.equal(iterationProgress(unknown, [], loop, {}, null), '4');
  const failed = record('loop', { status: 'failed', input_json: { executed: 2 } });
  const failedRounds = iterationRounds(failed, [record('detail', { parent_run_id: failed.id, item_index: 0 })], body);
  assert.deepEqual(
    failedRounds.map(r => r.status),
    ['completed', 'failed']
  );
});

test('template scopes survive serialization and block invalid nested draft references', () => {
  const graph = example();
  const body = bodyOf(graph.nodes[2].config);
  const detail = body.nodes[0];
  const args = { nested: [{ note: '测试${$item/id}/${$index}' }] };
  detail.config.arguments = args;
  assert.ok(validDraft(graph, catalog));
  const canvas = toCanvas(graph);
  assert.deepEqual(fromCanvas(canvas.nodes, canvas.edges), graph);
  for (const path of ['$input/name', '$item/missing', '$nodes/accounts/items']) {
    args.nested[0].note = '测试${' + path + '}';
    assert.equal(validDraft(graph, catalog), false, path);
  }
});

test('iteration copies update embedded paths only in declared template fields', () => {
  const graph = example();
  const body = bodyOf(graph.nodes[2].config);
  const action = child('a', 'action');
  const branch = child('b', 'branch');
  const script = child('s', 'script');
  const text = 'a${$nodes/detail/id}${$index}';
  action.config.arguments = { nested: [text] };
  branch.config.rules = [{ left: '$index', operator: 'eq', right: text }];
  script.config.source = text;
  body.nodes.push(action, branch, script);
  const source = toCanvas(graph).nodes.find(n => n.id === graph.nodes[2].id)!;
  const [first, copiedAction, copiedBranch, copiedScript] = bodyOf(duplicateNode(source, 'Copy', '').data.config).nodes;
  const changed = text.replace('detail', first.id);
  assert.deepEqual(copiedAction.config.arguments, { nested: [changed] });
  assert.deepEqual(copiedBranch.config.rules, [{ left: '$index', operator: 'eq', right: changed }]);
  assert.equal(copiedScript.config.source, text);
});
