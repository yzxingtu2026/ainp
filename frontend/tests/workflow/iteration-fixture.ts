import { readFileSync } from 'node:fs';
import type { Catalog, NodeRun } from '@/service/api/workflows';
import { readJson } from '@/utils/workflow/graph';
import type { Graph, GraphNode } from '@/utils/workflow/graph';

export const catalog: Catalog = {
  node_types: [
    'action',
    'trigger.manual',
    'end',
    'iteration',
    'iteration.continue',
    'iteration.break',
    'branch',
    'http'
  ].map(id => ({ id, category: 'control', title: id, config_schema: { type: 'object' }, output_schema: {} })),
  actions: [
    {
      action_id: 'system.account_list',
      name: 'Accounts',
      capability: 'system',
      workflow_candidate: true,
      input_schema: {},
      output_schema: {
        type: 'object',
        properties: {
          items: {
            title: 'Accounts',
            type: 'array',
            items: { type: 'object', properties: { id: { type: 'string', title: 'Account ID' } } }
          }
        }
      }
    },
    {
      action_id: 'system.account_get',
      name: 'Account details',
      capability: 'system',
      workflow_candidate: true,
      input_schema: { properties: { id: { type: 'string' } } },
      output_schema: { type: 'object', properties: { id: { type: 'string', title: 'Account ID' } } }
    }
  ]
};
export function example() {
  return readJson(
    readFileSync('../platform/tests/testdata/workflow/iteration.json', 'utf8')
  ) as Graph;
}
export function child(id: string, type: string): GraphNode {
  return { id, type, position: { x: 16, y: 32 }, config: {} };
}
export function record(node_id: string, extra: Partial<NodeRun> = {}): NodeRun {
  return {
    id: 'run-' + node_id,
    node_id,
    status: 'succeeded',
    started_at: '2026-12-12T09:00:00Z',
    input_json: {},
    output_json: {},
    ...extra
  };
}
