import { mediaNodeKind } from '@/utils/workflow/media';
import type { Catalog, NodeRun } from '@/service/api/workflows';
import { $t } from '@/locales';
import { isObject } from '@/utils/workflow/graph';
import type { Graph } from '@/utils/workflow/graph';
import { bodyCanvasId, bodyOf } from '@/utils/workflow/iteration';
import { nodeTitle } from './node-title';

export function mediaFailures(rows: NodeRun[], graph: Graph | undefined, catalog: Catalog) {
  const roots = new Map(rows.filter(row => !row.parent_run_id).map(row => [row.id, row]));
  return rows.flatMap(record => {
    if (record.status !== 'failed') return [];
    const parent = record.parent_run_id ? roots.get(record.parent_run_id) : undefined;
    const container = parent && graph?.nodes.find(node => node.id === parent.node_id && node.type === 'iteration');
    const nodes = container ? bodyOf(container.config).nodes : record.parent_run_id ? [] : graph?.nodes;
    const node = nodes?.find(item => item.id === record.node_id);
    if (
      !record.media_failure &&
      (record.output_json ||
        record.video ||
        !mediaNodeKind(node?.type, catalog.node_types.find(t => t.id === node?.type)))
    )
      return [];
    const summary = isObject(parent?.input_json) ? parent.input_json : {};
    const total =
      typeof summary.input_length === 'number' && summary.input_length > (record.item_index ?? 0)
        ? '/' + summary.input_length
        : '';
    const title = [
      container && nodeTitle(container, catalog),
      record.item_index != null && $t('workflow.mediaRound', { index: String(record.item_index + 1) + total }),
      node ? nodeTitle(node, catalog) : $t('workflow.mediaMissingNode')
    ]
      .filter(Boolean)
      .join(' · ');
    const target = node && (container ? bodyCanvasId(container.id, node.id) : node.id);
    return [{ record, title, target }];
  });
}
