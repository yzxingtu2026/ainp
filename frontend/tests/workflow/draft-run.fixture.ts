import type { Graph } from '../../src/utils/workflow/graph';

export const readyDraft: Graph = {
  schema_version: 1,
  nodes: [
    { id: 'start', type: 'trigger.manual', config: {}, position: { x: 0, y: 0 } },
    { id: 'step', type: 'action', config: { action_id: 'demo.step' }, position: { x: 200, y: 0 } }
  ],
  edges: [{ source: 'start', target: 'step' }]
};
