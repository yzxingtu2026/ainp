import { describe, expect, it, vi } from 'vitest';
import { bindPlan, edgeDependents, unbindPlan } from '@/views/ai/workflow-editor/binding';
import {
  bindingDisplay,
  pickerLabel,
  pickerTree,
  resolveTypedPath,
  searchPicker
} from '@/views/ai/workflow-editor/labels';
import { bindingIssue, validDraft } from '@/views/ai/workflow-editor/catalog';
import type { Catalog } from '@/service/api/workflows';
import type { Graph } from '@/utils/workflow/graph';

vi.mock('@/locales', () => ({
  $t: (key: string, params?: Record<string, unknown>) => (key === 'workflow.arrayItem' ? `第 ${params?.index} 项` : key)
}));

const catalog: Catalog = {
  node_types: [
    {
      id: 'trigger.manual',
      title: '手动触发',
      category: 'trigger',
      config_schema: { type: 'object' },
      output_schema: {
        type: 'object',
        properties: { data: { type: 'object', properties: { name: { type: 'string' } } } }
      }
    },
    {
      id: 'action',
      title: '执行动作',
      category: 'action',
      config_schema: { type: 'object' },
      output_schema: { type: 'object' }
    },
    {
      id: 'branch',
      title: '条件分支',
      category: 'control',
      config_schema: { type: 'object', properties: { condition: { type: 'string' } } },
      output_schema: { type: 'object' }
    },
    {
      id: 'end',
      title: '结束输出',
      category: 'control',
      config_schema: { type: 'object' },
      output_schema: { type: 'object' }
    }
  ],
  actions: [
    {
      action_id: 'demo.echo',
      name: '回声',
      capability: 'demo',
      workflow_candidate: true,
      input_schema: { type: 'object', properties: { note: { type: 'string' } } },
      output_schema: { type: 'object', properties: { ok: { type: 'boolean' }, 'a/b': { type: 'integer' } } }
    },
    {
      action_id: 'demo.sink',
      name: '接收',
      capability: 'demo',
      workflow_candidate: true,
      input_schema: { type: 'object', required: ['text'], properties: { text: { type: 'string' } } },
      output_schema: null
    }
  ]
};
const graph: Graph = {
  schema_version: 1,
  nodes: [
    { id: 'start', type: 'trigger.manual', config: {}, position: { x: 0, y: 0 } },
    { id: 'echo', type: 'action', config: { action_id: 'demo.echo' }, position: { x: 200, y: 0 } },
    { id: 'sink', type: 'action', config: { action_id: 'demo.sink' }, position: { x: 400, y: 0 } },
    { id: 'gate', type: 'branch', config: { condition: '$input/ok' }, position: { x: 200, y: 200 } },
    { id: 'fin', type: 'end', config: {}, position: { x: 600, y: 0 } }
  ],
  edges: [
    { source: 'start', target: 'echo' },
    { source: 'sink', target: 'fin' }
  ]
};
function apply(plan: Extract<ReturnType<typeof bindPlan>, { ok: true; mapping: unknown }>, target: string): Graph {
  return {
    ...graph,
    nodes: graph.nodes.map(n => (n.id === target ? { ...n, config: { ...n.config, mapping: plan.mapping } } : n)),
    edges: plan.edge ? [...graph.edges, plan.edge] : graph.edges
  };
}

describe('binding plan', () => {
  it('compiles a drag into one edge plus mapping that passes draft validation', () => {
    const plan = bindPlan(graph, '$nodes/echo/ok', { nodeId: 'sink', key: 'text' });
    expect(plan).toEqual({
      ok: true,
      mapping: { text: '$nodes/echo/ok' },
      edge: { source: 'echo', target: 'sink', source_handle: 'default' }
    });
    if (!plan.ok || !('mapping' in plan)) return;
    const next = apply(plan, 'sink');
    expect(validDraft(next, catalog)).toBe(true);
    expect(bindingIssue(next, catalog, 'sink', '$nodes/echo/ok')).toBeUndefined();
  });
  it('only writes mapping when an edge already exists, including branch handles', () => {
    const linked: Graph = {
      ...graph,
      edges: [...graph.edges, { source: 'gate', target: 'sink', source_handle: 'true' }]
    };
    const plan = bindPlan(linked, '$nodes/gate', { nodeId: 'sink', key: 'text' });
    expect(plan).toMatchObject({ ok: true, mapping: { text: '$nodes/gate' } });
    expect(plan.ok && plan.edge).toBeUndefined();
    const existing: Graph = { ...graph, edges: [...graph.edges, { source: 'echo', target: 'sink' }] };
    expect(bindPlan(existing, '$nodes/echo/a~1b', { nodeId: 'sink', key: 'text' })).toEqual({
      ok: true,
      mapping: { text: '$nodes/echo/a~1b' }
    });
  });
  it('binds $input without creating edges and keeps existing mappings', () => {
    const bound: Graph = {
      ...graph,
      nodes: graph.nodes.map(n =>
        n.id === 'sink' ? { ...n, config: { ...n.config, mapping: { other: '$input' } } } : n
      )
    };
    expect(bindPlan(bound, '$input/data/name', { nodeId: 'sink', key: 'text' })).toEqual({
      ok: true,
      mapping: { other: '$input', text: '$input/data/name' }
    });
  });
  it('rejects illegal targets with Chinese reason keys and never mutates the graph', () => {
    const cases: [string, { nodeId: string; key: string }, string][] = [
      ['$nodes/echo/ok', { nodeId: 'echo', key: 'note' }, 'workflow.bindSelf'],
      ['$nodes/echo/ok', { nodeId: 'start', key: 'text' }, 'workflow.bindTriggerTarget'],
      ['$nodes/echo/ok', { nodeId: 'gate', key: 'text' }, 'workflow.bindTargetUnsupported'],
      ['$nodes/gate/ok', { nodeId: 'sink', key: 'text' }, 'workflow.bindBranchAmbiguous'],
      ['$nodes/fin/ok', { nodeId: 'sink', key: 'text' }, 'workflow.bindEndSource'],
      ['$nodes/ghost/ok', { nodeId: 'sink', key: 'text' }, 'workflow.bindingNodeMissing'],
      ['nonsense', { nodeId: 'sink', key: 'text' }, 'workflow.bindingPathInvalid']
    ];
    for (const [path, target, reason] of cases) {
      expect(bindPlan(graph, path, target)).toEqual({ ok: false, reason });
    }
    expect(graph.edges).toHaveLength(2);
  });
  it('unbind removes only the target key', () => {
    expect(unbindPlan({ text: '$nodes/echo/ok', other: '$input' }, 'text')).toEqual({ other: '$input' });
  });
});

describe('binding issue detection', () => {
  const bound: Graph = {
    ...graph,
    nodes: graph.nodes.map(n =>
      n.id === 'sink' ? { ...n, config: { ...n.config, mapping: { text: '$nodes/echo/ok' } } } : n
    ),
    edges: [...graph.edges, { source: 'echo', target: 'sink' }]
  };
  it('accepts valid paths including escaped segments and unknown output schemas', () => {
    expect(bindingIssue(bound, catalog, 'sink', '$nodes/echo/ok')).toBeUndefined();
    expect(bindingIssue(bound, catalog, 'sink', '$nodes/echo/a~1b')).toBeUndefined();
    expect(bindingIssue(bound, catalog, 'sink', '$input/anything')).toBeUndefined();
    expect(bindingIssue(bound, catalog, 'echo', '$nodes/start/data/name')).toBeUndefined();
    expect(bindingIssue(bound, catalog, 'sink', '$nodes/echo/ok/anything')).toBeUndefined();
    expect(bindingIssue(bound, catalog, 'echo', '$nodes/start/data/free')).toBe('workflow.bindingFieldMissing');
  });
  it('flags deleted nodes, deleted edges and missing fields, blocking draft save', () => {
    expect(bindingIssue(bound, catalog, 'sink', '$nodes/ghost/ok')).toBe('workflow.bindingNodeMissing');
    expect(bindingIssue(graph, catalog, 'sink', '$nodes/echo/ok')).toBe('workflow.bindingEdgeMissing');
    expect(bindingIssue(bound, catalog, 'sink', '$nodes/echo/gone')).toBe('workflow.bindingFieldMissing');
    expect(validDraft(bound, catalog)).toBe(true);
    const brokenField: Graph = {
      ...bound,
      nodes: bound.nodes.map(n =>
        n.id === 'sink' ? { ...n, config: { ...n.config, mapping: { text: '$nodes/echo/gone' } } } : n
      )
    };
    expect(validDraft(brokenField, catalog)).toBe(false);
    const brokenEdge: Graph = { ...bound, edges: graph.edges };
    expect(validDraft(brokenEdge, catalog)).toBe(false);
    const brokenNode: Graph = {
      ...bound,
      nodes: bound.nodes.filter(n => n.id !== 'echo'),
      edges: graph.edges.filter(e => e.source !== 'echo' && e.target !== 'echo')
    };
    expect(validDraft(brokenNode, catalog)).toBe(false);
  });
  it('lists downstream mappings that depend on a removed edge', () => {
    expect(edgeDependents(bound, graph.edges)).toEqual([{ nodeId: 'sink', key: 'text', path: '$nodes/echo/ok' }]);
    expect(
      edgeDependents(
        bound,
        bound.edges.filter(edge => edge.source !== 'start')
      )
    ).toEqual([]);
  });
});

describe('binding picker tree', () => {
  it('builds run-input plus upstream output trees with user-language labels only', () => {
    const tree = pickerTree(graph, catalog, 'sink');
    expect(tree.map(item => item.key)).toEqual(['$input']);
    expect(tree[0].label).toBe('workflow.runInput');
    const linkedTree = pickerTree(
      { ...graph, edges: [...graph.edges, { source: 'echo', target: 'sink' }] },
      catalog,
      'sink'
    );
    expect(linkedTree.map(item => item.label)).toEqual(['workflow.runInput', '手动触发', '回声']);
    expect(linkedTree[2].children?.map(item => item.key)).toEqual(['$nodes/echo/ok', '$nodes/echo/a~1b']);
    const deep = pickerTree(graph, catalog, 'echo');
    const data = deep
      .find(item => item.key === '$nodes/start')
      ?.children?.find(item => item.key === '$nodes/start/data');
    expect(data?.children?.map(item => item.key)).toEqual(['$nodes/start/data/name']);
    const labels: string[] = [];
    const walk = (items: ReturnType<typeof pickerTree>) => {
      for (const item of items) {
        labels.push(item.label);
        if (item.children) walk(item.children);
      }
    };
    walk(deep);
    expect(labels.join('\n')).not.toMatch(/\$nodes|\$input|n-\d|start|echo/);
  });
  it('deduplicates branch handles and searches nodes or fields without exposing raw paths', () => {
    const linked: Graph = {
      ...graph,
      edges: [
        ...graph.edges,
        { source: 'echo', target: 'sink' },
        { source: 'echo', target: 'sink', source_handle: 'retry' }
      ]
    };
    const tree = pickerTree(linked, catalog, 'sink');
    expect(tree.map(item => item.key)).toEqual(['$input', '$nodes/start', '$nodes/echo']);
    expect(searchPicker(tree, '回声').map(item => item.key)).toEqual([
      '$nodes/echo',
      '$nodes/echo/ok',
      '$nodes/echo/a~1b'
    ]);
    expect(searchPicker(tree, 'ok').map(item => item.label)).toEqual(['回声 · ok']);
    expect(searchPicker(tree, '不存在')).toEqual([]);
    expect(searchPicker(tree, '  ')).toEqual([]);
    expect(pickerLabel(tree, '$nodes/echo/a~1b')).toBe('回声 · a/b');
    expect(pickerLabel(tree, '$input')).toBe('workflow.runInput');
    expect(pickerLabel(tree, '$nodes/ghost')).toBeUndefined();
  });
  it('surfaces type mismatch as a display issue without blocking the draft', () => {
    const linked: Graph = {
      ...graph,
      nodes: graph.nodes.map(n =>
        n.id === 'sink' ? { ...n, config: { ...n.config, mapping: { text: '$nodes/echo' } } } : n
      ),
      edges: [...graph.edges, { source: 'echo', target: 'sink' }]
    };
    const display = bindingDisplay(linked, catalog, 'sink', '$nodes/echo', { type: 'string' });
    expect(display).toEqual({
      label: '回声',
      path: '$nodes/echo',
      type: 'object',
      issue: 'workflow.bindingTypeMismatch'
    });
    expect(validDraft(linked, catalog)).toBe(true);
    const ok = bindingDisplay(linked, catalog, 'sink', '$nodes/echo/ok', { type: 'boolean' });
    expect(ok.issue).toBeUndefined();
    expect(ok.type).toBe('boolean');
    const missing = bindingDisplay(graph, catalog, 'sink', '$nodes/echo/ok', { type: 'string' });
    expect(missing.issue).toBe('workflow.bindingEdgeMissing');
    expect(missing.label).toBe('回声 · ok');
  });
});

describe('array element bindings', () => {
  const arrayCatalog: Catalog = {
    node_types: [
      {
        id: 'trigger.manual',
        title: '手动触发',
        category: 'trigger',
        config_schema: { type: 'object' },
        output_schema: { type: 'object' }
      },
      {
        id: 'action',
        title: '执行动作',
        category: 'action',
        config_schema: { type: 'object' },
        output_schema: { type: 'object' }
      }
    ],
    actions: [
      {
        action_id: 'account.list',
        name: '账号列表',
        capability: 'account',
        workflow_candidate: true,
        input_schema: { type: 'object', properties: { keyword: { type: 'string' } } },
        output_schema: {
          type: 'object',
          properties: {
            data_items: {
              type: 'array',
              title: '数据项',
              items: {
                type: 'object',
                properties: { id: { type: 'string', title: 'ID' }, name: { type: 'string', title: '名称' } }
              }
            },
            total: { type: 'integer', title: '总数' }
          }
        }
      },
      {
        action_id: 'account.detail',
        name: '账号详情',
        capability: 'account',
        workflow_candidate: true,
        input_schema: { type: 'object', required: ['id'], properties: { id: { type: 'string', title: 'ID' } } },
        output_schema: null
      }
    ]
  };
  const arrayGraph: Graph = {
    schema_version: 1,
    nodes: [
      { id: 'start', type: 'trigger.manual', config: {}, position: { x: 0, y: 0 } },
      {
        id: 'n-list',
        type: 'action',
        config: { action_id: 'account.list', arguments: { keyword: 'admin' } },
        position: { x: 200, y: 0 }
      },
      { id: 'n-detail', type: 'action', config: { action_id: 'account.detail' }, position: { x: 400, y: 0 } }
    ],
    edges: [
      { source: 'start', target: 'n-list' },
      { source: 'n-list', target: 'n-detail' }
    ]
  };
  const bound: Graph = {
    ...arrayGraph,
    nodes: arrayGraph.nodes.map(n =>
      n.id === 'n-detail' ? { ...n, config: { ...n.config, mapping: { id: '$nodes/n-list/data_items/0/id' } } } : n
    )
  };
  it('validates non-negative integer indexes and items fields in bindingIssue', () => {
    expect(bindingIssue(bound, arrayCatalog, 'n-detail', '$nodes/n-list/data_items/0/id')).toBeUndefined();
    expect(bindingIssue(bound, arrayCatalog, 'n-detail', '$nodes/n-list/data_items/12/name')).toBeUndefined();
    expect(bindingIssue(bound, arrayCatalog, 'n-detail', '$nodes/n-list/data_items/0')).toBeUndefined();
    for (const segment of ['-1', 'first', '0.5', ''])
      expect(bindingIssue(bound, arrayCatalog, 'n-detail', `$nodes/n-list/data_items/${segment}/id`)).toBe(
        'workflow.bindingPathInvalid'
      );
    expect(bindingIssue(bound, arrayCatalog, 'n-detail', '$nodes/n-list/data_items/0/gone')).toBe(
      'workflow.bindingFieldMissing'
    );
    expect(validDraft(bound, arrayCatalog)).toBe(true);
    const broken: Graph = {
      ...bound,
      nodes: bound.nodes.map(n =>
        n.id === 'n-detail' ? { ...n, config: { ...n.config, mapping: { id: '$nodes/n-list/data_items/x/id' } } } : n
      )
    };
    expect(validDraft(broken, arrayCatalog)).toBe(false);
  });
  it('expands array elements in the picker tree with user-language item labels', () => {
    const tree = pickerTree(arrayGraph, arrayCatalog, 'n-detail');
    const list = tree.find(option => option.key === '$nodes/n-list');
    const items = list?.children?.find(option => option.key === '$nodes/n-list/data_items');
    expect(items?.type).toBe('array');
    const element = items?.children?.[0];
    expect(element).toMatchObject({
      key: '$nodes/n-list/data_items/0',
      label: '第 1 项',
      type: 'object',
      arrayBase: '$nodes/n-list/data_items'
    });
    expect(element?.children?.map(child => child.key)).toEqual([
      '$nodes/n-list/data_items/0/id',
      '$nodes/n-list/data_items/0/name'
    ]);
    expect(searchPicker(tree, 'ID').map(option => option.label)).toContain('账号列表 · 数据项 · 第 1 项 · ID');
    expect(pickerLabel(tree, '$nodes/n-list/data_items/0/id')).toBe('账号列表 · 数据项 · 第 1 项 · ID');
  });
  it('labels array element bindings in user language and keeps the raw path for tooltips', () => {
    const display = bindingDisplay(bound, arrayCatalog, 'n-detail', '$nodes/n-list/data_items/0/id', {
      type: 'string'
    });
    expect(display).toEqual({
      label: '账号列表 · 数据项.第 1 项.ID',
      path: '$nodes/n-list/data_items/0/id',
      type: 'string',
      issue: undefined
    });
    const second = bindingDisplay(bound, arrayCatalog, 'n-detail', '$nodes/n-list/data_items/2/id', {
      type: 'string'
    });
    expect(second.label).toBe('账号列表 · 数据项.第 3 项.ID');
    expect(second.issue).toBeUndefined();
  });
  it('resolves typed display-name and id paths, rejecting duplicates and unknown fields', () => {
    const tree = pickerTree(arrayGraph, arrayCatalog, 'n-detail');
    expect(resolveTypedPath(tree, '$nodes/账号列表/data_items/0/id')).toBe('$nodes/n-list/data_items/0/id');
    expect(resolveTypedPath(tree, '$nodes/n-list/data_items/2/id')).toBe('$nodes/n-list/data_items/2/id');
    expect(resolveTypedPath(tree, '$nodes/账号列表/data_items/2/名称')).toBe('$nodes/n-list/data_items/2/name');
    expect(resolveTypedPath(tree, '$nodes/账号列表')).toBe('$nodes/n-list');
    expect(resolveTypedPath(tree, '$input')).toBe('$input');
    expect(resolveTypedPath(tree, '$input/keyword')).toBe('$input/keyword');
    for (const text of [
      '$nodes/不存在/data_items/0/id',
      '$nodes/账号列表/data_items/0/gone',
      '$nodes/账号列表/data_items/-1/id',
      '$nodes/n-detail/data_items/0/id',
      '普通字面值'
    ])
      expect(resolveTypedPath(tree, text)).toBeUndefined();
    const duplicated: Graph = {
      ...arrayGraph,
      nodes: [
        ...arrayGraph.nodes,
        { id: 'n-other', type: 'action', config: { action_id: 'account.list' }, position: { x: 200, y: 200 } }
      ],
      edges: [...arrayGraph.edges, { source: 'n-other', target: 'n-detail' }]
    };
    const ambiguous = pickerTree(duplicated, arrayCatalog, 'n-detail');
    expect(resolveTypedPath(ambiguous, '$nodes/账号列表/data_items/0/id')).toBeUndefined();
    expect(resolveTypedPath(ambiguous, '$nodes/n-list/data_items/0/id')).toBe('$nodes/n-list/data_items/0/id');
  });
});
