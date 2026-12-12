import type { Catalog } from '@/service/api/workflows';
import type { GraphNode } from '@/utils/workflow/graph';
import { $t } from '@/locales';
import { describe } from './catalog';

export function nodeTitle(node: GraphNode, catalog: Catalog) {
  const info = describe(node, catalog);
  return node.type === 'end' && !node.name?.trim() && !info.type?.title ? $t('workflow.endTitle') : info.title;
}
