import type { NodeRun } from '@/service/api/workflows';
import type { Graph, GraphNode } from './graph';
import { isObject } from './graph';
import { runTimeline } from './run-timeline';

export const roundLabels = {
  skipped: 'workflow.iterationSkipped',
  failed: 'workflow.statusFailed',
  continued: 'workflow.iterationContinued',
  broken: 'workflow.iterationBroken',
  running: 'workflow.statusRunning',
  cancelled: 'workflow.statusCancelled',
  pending: 'workflow.iterationPending',
  completed: 'workflow.iterationCompleted'
} as const;

export function iterationRounds(parent: NodeRun, records: NodeRun[], body: Graph) {
  const summary = isObject(parent.input_json) ? parent.input_json : {};
  const errors = new Map<number, string>();
  for (const error of Array.isArray(summary.skip_errors) ? summary.skip_errors : [])
    if (isObject(error) && typeof error.index === 'number') errors.set(error.index, String(error.reason ?? ''));
  const groups = new Map<number, NodeRun[]>();
  for (const row of runTimeline(records.filter(r => r.parent_run_id === parent.id))) {
    if (row.item_index == null) continue;
    const group = groups.get(row.item_index) ?? [];
    group.push(row);
    groups.set(row.item_index, group);
  }
  const kinds = new Map(body.nodes.map(n => [n.id, n.type]));
  const count = Math.max(0, Number(summary.executed) || 0, ...Array.from(groups.keys(), i => i + 1));
  return Array.from({ length: count }, (_, index) => {
    const rows = groups.get(index) ?? [];
    const controls = rows.filter(r => r.status === 'succeeded').map(r => kinds.get(r.node_id));
    const status = errors.has(index)
      ? 'skipped'
      : rows.some(r => r.status === 'failed')
        ? 'failed'
        : controls.includes('iteration.break')
          ? 'broken'
          : controls.includes('iteration.continue')
            ? 'continued'
            : rows.some(r => r.status === 'cancelled')
              ? 'cancelled'
              : parent.status === 'failed' && index === count - 1
                ? 'failed'
                : parent.status === 'running' && index === count - 1
                  ? 'running'
                  : rows.length === 0
                    ? 'pending'
                    : 'completed';
    return {
      index,
      rows,
      status: status as typeof status,
      reason: errors.get(index),
      placeholder: ['skipped', 'continued', 'broken'].includes(status)
    };
  });
}

export function iterationProgress(
  parent: NodeRun,
  rows: NodeRun[],
  node: GraphNode,
  roots: Record<string, NodeRun>,
  input: unknown
) {
  const summary = isObject(parent.input_json) ? parent.input_json : {};
  const executed =
    typeof summary.executed === 'number'
      ? summary.executed
      : rows.reduce(
          (count, row) => (row.parent_run_id === parent.id ? Math.max(count, (row.item_index ?? -1) + 1) : count),
          0
        );
  const [root, ...parts] = String(node.config.input).split('/');
  let value = input;
  if (root === '$nodes') {
    const id = parts.shift()?.replaceAll('~1', '/').replaceAll('~0', '~') ?? '';
    value = roots[id]?.output_json;
  }
  for (const part of parts) {
    const key = part.replaceAll('~1', '/').replaceAll('~0', '~');
    value = Array.isArray(value) ? value[Number(key)] : isObject(value) ? value[key] : undefined;
  }
  const total = summary.input_length ?? (Array.isArray(value) ? value.length : null);
  return total == null ? String(executed) : executed + '/' + total;
}
