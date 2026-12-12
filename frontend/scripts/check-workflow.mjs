import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';

const contracts = [
  ['src/composition/workflow-pages.ts', ['ai_workflows', 'ai_workflow-editor', '@/views/ai/workflows/index.vue']],
  ['src/router/elegant/routes.ts', ['/ai/workflows/:code/edit', 'view.ai_workflow-editor', 'view.ai_workflows']],
  [
    '../platform/modules/workflow/studio/register.go',
    [
      'ID: "ai.workflows"',
      'Permission: "workflow.list"',
      'ID: "ai.workflow_editor"',
      'Permission: "workflow.get"',
      'HideInMenu: true, Immersive: true'
    ]
  ],
  [
    'src/service/api/workflows.ts',
    ["'/api/v1/workflows/'", "'node_catalog'", "'node_run_list'", "'publish'", "'run_cancel'", 'CatalogGroup']
  ],
  [
    'src/views/ai/workflow-editor/index.vue',
    [
      'workflows.catalog()',
      'workflows.connectors(',
      'workflows.preview(',
      'projectCapability(',
      'workflow.node_catalog',
      'workflow.update',
      'workflow.publish',
      'v-model:nodes',
      'v-model:edges',
      'SchemaForm',
      'RunPanel',
      'workflows.update',
      'catalog.value.groups',
      'PaletteGroups',
      'quickConnectEdge',
      'connect-on-click',
      'NodeResultPanel',
      'AttachmentPreview',
      'expansionTransition'
    ]
  ],
  [
    'src/views/ai/workflow-editor/palette-groups.vue',
    ['toggleGroup', 'expandedGroups', 'palette-group', 'data-entry-id']
  ],
  ['src/views/ai/workflow-editor/workflow-edge.vue', ['marker-end', 'arrowTarget', 'wf-arrow-flow']],
  ['src/views/ai/workflow-editor/workflow-node.vue', ['handle-plus', 'quickAdd', 'handleQuickAdd', 'node-panel-slot']],
  [
    'src/views/ai/workflow-editor/node-result-panel.vue',
    ['panelState', 'workflows.nodeLatest', 'NodeSnapshot', 'NodeDebug', 'result-panel-history', 'max-height: 320px']
  ],
  [
    'src/views/ai/workflow-editor/snapshot-tree.vue',
    ['tree-thumb', 'mediaPreviewSource', 'tree-copy', 'loading="lazy"']
  ],
  [
    'src/views/ai/workflow-editor/run-panel.vue',
    ['workflow.run', 'workflows.status', 'workflows.cancel', 'workflows.nodes', 'NodeSnapshot']
  ],
  ['src/views/ai/workflows/index.vue', ['workflow.get', 'workflow.create', 'workflow.run_list', 'connectors']]
];
for (const [file, markers] of contracts) {
  const source = await readFile(new URL('../' + file, import.meta.url), 'utf8');
  for (const marker of markers) assert.ok(source.replace(/\s+\./g, '.').includes(marker), file + ' missing ' + marker);
}
