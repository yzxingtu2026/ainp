import type { Catalog } from '@/service/api/workflows';
import type { GraphNode } from '@/utils/workflow/graph';
import { $t } from '@/locales';
import { describe } from './catalog';

export function nodeTitle(node: GraphNode, catalog: Catalog) {
  return node.type === 'end' ? $t('workflow.endTitle') : describe(node, catalog).title;
}
