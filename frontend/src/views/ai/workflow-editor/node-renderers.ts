import type { Component } from 'vue';
import WorkflowNode from './workflow-node.vue';

// Compile-time renderer entries use the node type ID returned by node_catalog.
export const nodeRenderers = new Map<string, Component>([
  ['action', WorkflowNode],
  ['branch', WorkflowNode],
  ['trigger.manual', WorkflowNode],
  ['trigger.action_event', WorkflowNode]
]);
export function rendererFor(kind: string) {
  return nodeRenderers.get(kind) ?? WorkflowNode;
}
