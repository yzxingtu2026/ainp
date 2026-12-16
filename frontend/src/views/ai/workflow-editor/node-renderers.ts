import { defineAsyncComponent } from 'vue';
import type { WorkflowNodeRegistration } from '@/composition/contract';
import SchemaForm from './schema-form.vue';

const builtinPanels: Record<string, ReturnType<typeof defineAsyncComponent>> = {
  agent: defineAsyncComponent(() => import('./agent-panel.vue')),
  aggregate: defineAsyncComponent(() => import('./aggregate-panel.vue')),
  branch: defineAsyncComponent(() => import('./branch-panel.vue')),
  'iteration.set_variable': defineAsyncComponent(() => import('./set-variable-panel.vue')),
  script: defineAsyncComponent(() => import('./script-panel.vue')),
  end: defineAsyncComponent(() => import('./end-panel.vue')),
  'trigger.manual': defineAsyncComponent(() => import('./manual-trigger-panel.vue')),
  'trigger.action_event': defineAsyncComponent(() => import('./action-event-panel.vue'))
};

export function workflowRenderers(nodes: readonly WorkflowNodeRegistration[]) {
  const entries = new Map(
    nodes.map(node => [
      node.id,
      {
        card: node.card && defineAsyncComponent(node.card),
        panel: node.panel && defineAsyncComponent(node.panel)
      }
    ])
  );
  return {
    card: (id: string) => entries.get(id)?.card,
    panel: (id: string) =>
      entries.get(id)?.panel ?? (Object.hasOwn(builtinPanels, id) ? builtinPanels[id] : undefined) ?? SchemaForm
  };
}
