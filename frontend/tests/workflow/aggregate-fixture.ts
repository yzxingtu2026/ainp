import type { Graph } from '@/utils/workflow/graph';
import { catalog, child } from './iteration-fixture';

export const aggregateCatalog = {
  ...catalog,
  node_types: [
    ...catalog.node_types,
    { id: 'aggregate', category: 'control', title: 'Aggregate', config_schema: {}, output_schema: {} }
  ]
};

export function aggregateGraph(): Graph {
  const accounts = child('accounts', 'action'),
    detail = child('detail', 'action'),
    merge = child('merge', 'aggregate');
  accounts.config = { action_id: 'system.account_list' };
  detail.config = { action_id: 'system.account_get', mapping: { id: '$nodes/accounts/items/0/id' } };
  merge.config = {
    groups: [
      { name: 'username', sources: ['$nodes/detail/id', '$nodes/accounts/items/0/id'] },
      { name: 'list', sources: ['$nodes/accounts/items'] }
    ]
  };
  return {
    schema_version: 1,
    nodes: [accounts, detail, merge, child('end', 'end')],
    edges: [
      { source: 'accounts', target: 'detail' },
      { source: 'detail', target: 'merge' },
      { source: 'merge', target: 'end' }
    ]
  };
}
