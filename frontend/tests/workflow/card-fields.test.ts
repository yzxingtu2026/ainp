import { describe, expect, it, vi } from 'vitest';
import {
  cardFieldLimit,
  fieldPath,
  nodePath,
  outputRows,
  schemaType,
  valuePreview
} from '@/views/ai/workflow-editor/card-fields';
import { bindingLabel, inputRows } from '@/views/ai/workflow-editor/labels';
import type { Catalog } from '@/service/api/workflows';
import type { Graph } from '@/utils/workflow/graph';

vi.mock('@/locales', () => ({ $t: (key: string) => key }));

const catalog: Catalog = {
  node_types: [
    {
      id: 'trigger.manual',
      title: '手动触发',
      category: 'trigger',
      config_schema: { type: 'object' },
      output_schema: { type: 'object', properties: { data: { title: '数据', type: 'object' } } }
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
      config_schema: { type: 'object', properties: { condition: { type: 'string', title: '条件' } } },
      output_schema: { type: 'object' }
    }
  ],
  actions: [
    {
      action_id: 'demo.echo',
      name: '回声',
      capability: 'demo',
      workflow_candidate: true,
      input_schema: {
        type: 'object',
        required: ['name'],
        properties: {
          name: { type: 'string', title: '联系人' },
          count: { type: 'integer' },
          payload: { type: 'object' },
          options: { type: 'object' },
          tags: { type: 'array' },
          note: { type: 'string' }
        }
      },
      output_schema: {
        type: 'object',
        properties: {
          'a/b': { title: '结果', type: 'integer' },
          ok: { type: 'boolean', description: '是否成功' }
        }
      }
    }
  ]
};
const graph: Graph = {
  schema_version: 1,
  nodes: [
    { id: 'start', type: 'trigger.manual', config: {}, position: { x: 0, y: 0 } },
    {
      id: 'echo',
      type: 'action',
      config: {
        action_id: 'demo.echo',
        arguments: { name: 'Alice', count: 3, options: { deep: true }, tags: [1, 2] },
        mapping: { payload: '$nodes/start/data' }
      },
      position: { x: 0, y: 0 }
    },
    { id: 'gate', type: 'branch', config: { condition: '$nodes/echo/ok' }, position: { x: 0, y: 0 } }
  ],
  edges: [{ source: 'start', target: 'echo' }]
};
const node = (id: string) => graph.nodes.find(n => n.id === id)!;

describe('card input rows', () => {
  it('previews scalars, folds complex values into badges and resolves binding chips', () => {
    const rows = inputRows(node('echo'), catalog, graph);
    expect(rows.map(row => row.key)).toEqual(['name', 'count', 'payload', 'options', 'tags', 'note']);
    expect(rows[0]).toMatchObject({ label: '联系人', required: true, preview: 'Alice' });
    expect(rows[1]).toMatchObject({ preview: '3' });
    expect(rows[2].binding).toEqual({ path: '$nodes/start/data', label: '手动触发 · 数据', type: 'object' });
    expect(rows[2].preview).toBeUndefined();
    expect(rows[3].badge).toBe('{…}');
    expect(rows[4].badge).toBe('[…]');
    expect(rows[5].preview).toBeUndefined();
    expect(rows[5].badge).toBeUndefined();
    expect(rows[5].binding).toBeUndefined();
  });
  it('renders a named rule summary for branches and keeps fieldless nodes empty', () => {
    const branch = inputRows(node('gate'), catalog, graph);
    expect(branch).toEqual([{ key: 'left:0', label: '回声 · ok workflow.branchOps.is_true', required: false }]);
    expect(inputRows(node('start'), catalog, graph)).toEqual([]);
  });
  it('projects the iteration input as one bindable row with the smart binding chip', () => {
    const loopCatalog: Catalog = {
      node_types: [
        ...catalog.node_types.map(type =>
          type.id === 'trigger.manual'
            ? {
                ...type,
                output_schema: {
                  type: 'object',
                  properties: {
                    items: { title: '列表', type: 'array', items: { type: 'string' } },
                    data: { title: '数据', type: 'object' }
                  }
                }
              }
            : type
        ),
        {
          id: 'iteration',
          title: '迭代',
          category: 'control',
          config_schema: {
            type: 'object',
            required: ['input'],
            properties: { input: { type: 'string', title: '输入列表' } }
          },
          output_schema: {}
        }
      ],
      actions: catalog.actions
    };
    const fixture: Graph = {
      schema_version: 1,
      nodes: [
        { id: 'start', type: 'trigger.manual', config: {}, position: { x: 0, y: 0 } },
        {
          id: 'loop',
          type: 'iteration',
          config: { input: '$nodes/start/items', output: {} },
          position: { x: 240, y: 0 }
        }
      ],
      edges: [{ source: 'start', target: 'loop' }]
    };
    const loop = fixture.nodes[1];
    const rows = inputRows(loop, loopCatalog, fixture);
    expect(rows).toHaveLength(1);
    expect(rows[0]).toMatchObject({ key: 'input', label: '输入列表', required: true, bindable: true });
    expect(rows[0].binding).toMatchObject({
      path: '$nodes/start/items',
      label: '手动触发 · 列表',
      type: 'array'
    });
    expect(rows[0].binding?.issue).toBeUndefined();
    const mismatch = inputRows(
      { ...loop, config: { ...loop.config, input: '$nodes/start/data' } },
      loopCatalog,
      fixture
    );
    expect(mismatch[0].binding?.issue).toBe('workflow.bindingTypeMismatch');
    const unset = inputRows({ ...loop, config: { ...loop.config, input: '' } }, loopCatalog, fixture);
    expect(unset[0].binding).toBeUndefined();
    expect(unset[0].bindable).toBe(true);
    const fallback = inputRows(loop, catalog, fixture);
    expect(fallback[0].label).toBe('workflow.iterationInput');
  });
  it('truncates long scalar previews and keeps the field limit at five', () => {
    expect(valuePreview('x'.repeat(40)).preview).toBe('x'.repeat(24) + '…');
    expect(valuePreview(null).preview).toBe('null');
    expect(valuePreview(9007199254740993n).preview).toBe('9007199254740993');
    expect(cardFieldLimit).toBe(5);
  });
});

describe('binding labels and paths', () => {
  it('labels references in user language without raw paths or ids', () => {
    expect(bindingLabel(graph, catalog, '$input')).toBe('workflow.runInput');
    expect(bindingLabel(graph, catalog, '$input/order/no')).toBe('workflow.runInput · order.no');
    expect(bindingLabel(graph, catalog, '$nodes/missing/data')).toBe('workflow.bindingNodeMissing');
    expect(bindingLabel(graph, catalog, 'nonsense')).toBe('workflow.bindingPathInvalid');
    expect(bindingLabel(graph, catalog, '$nodes/start')).toBe('手动触发');
  });
  it('escapes and decodes node ids and field keys in value paths', () => {
    expect(nodePath('a/b~c')).toBe('$nodes/a~1b~0c');
    expect(fieldPath('a/b~c', 'x/y')).toBe('$nodes/a~1b~0c/x~1y');
    const escaped: Graph = {
      ...graph,
      nodes: [...graph.nodes, { id: 'a/b~c', type: 'trigger.manual', config: {}, position: { x: 0, y: 0 } }]
    };
    expect(bindingLabel(escaped, catalog, '$nodes/a~1b~0c/data')).toBe('手动触发 · 数据');
  });
});

describe('card output rows', () => {
  it('lists top-level output fields with normalized types and escaped paths', () => {
    const rows = outputRows(node('echo'), catalog);
    expect(rows).toEqual([
      {
        key: 'a/b',
        label: '结果',
        type: 'number',
        path: '$nodes/echo/a~1b',
        help: '结果 · number'
      },
      {
        key: 'ok',
        label: 'ok',
        type: 'boolean',
        path: '$nodes/echo/ok',
        help: 'ok · 是否成功 · boolean'
      }
    ]);
  });
  it('falls back to a generic output row without a schema and infers types', () => {
    const rows = outputRows(node('gate'), catalog);
    expect(rows).toEqual([{ key: '', label: '', type: 'any', path: '$nodes/gate' }]);
    expect(schemaType({ properties: {} })).toBe('object');
    expect(schemaType({ items: { type: 'string' } })).toBe('array');
    expect(schemaType({ enum: ['a'] })).toBe('any');
    expect(schemaType(null)).toBe('any');
  });
});
