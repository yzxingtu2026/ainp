import type { WorkflowNodeRegistration } from '../../src/composition/contract';

export const workflowNodes: readonly WorkflowNodeRegistration[] = [
  {
    owner: 'demo',
    id: 'demo.echo_transform',
    card: () => import('./echo-card.vue'),
    panel: () => import('./echo-panel.vue')
  }
];
