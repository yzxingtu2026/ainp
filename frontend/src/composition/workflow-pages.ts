import { platformPage as page } from './page';

export const workflowPages = [
  page('ai_workflows', () => import('@/views/ai/workflows/index.vue')),
  page('ai_workflow-editor', () => import('@/views/ai/workflow-editor/index.vue'))
] as const;
