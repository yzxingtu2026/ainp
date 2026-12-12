import type { NodeRun, Run } from '@/service/api/workflows';

export type NodeMotion = 'running' | 'queued' | 'succeeded' | 'failed' | 'skipped' | 'cancelled';

const nodeMotions: Record<string, NodeMotion> = {
  queued: 'queued',
  running: 'running',
  succeeded: 'succeeded',
  failed: 'failed',
  cancelled: 'cancelled'
};

export function runActive(run?: Run | null): boolean {
  return run?.status === 'queued' || run?.status === 'running';
}

/** Map a node run record to its motion state; untouched nodes of a succeeded run are branch-skipped. */
export function nodeMotion(record: NodeRun | undefined, skipped: boolean): NodeMotion | undefined {
  if (record) return nodeMotions[record.status];
  return skipped ? 'skipped' : undefined;
}

export function skippedNodeIds(ids: string[], records: Record<string, NodeRun>, run?: Run | null): Set<string> {
  if (run?.status !== 'succeeded' || !Object.keys(records).length) return new Set();
  return new Set(ids.filter(id => !records[id]));
}

/** An edge is active while its source succeeded and its target is running or queued in the live run. */
export function activeEdgeIds(
  edges: { id: string; source: string; target: string }[],
  records: Record<string, NodeRun>,
  run?: Run | null
): Set<string> {
  if (!runActive(run)) return new Set();
  return new Set(
    edges
      .filter(
        edge =>
          records[edge.source]?.status === 'succeeded' &&
          ['running', 'queued'].includes(records[edge.target]?.status ?? '')
      )
      .map(edge => edge.id)
  );
}

export function runProgress(records: Record<string, NodeRun>, total: number) {
  const done = Object.values(records).filter(record =>
    ['succeeded', 'failed', 'cancelled'].includes(record.status)
  ).length;
  return { done, total, percent: total > 0 ? Math.min(100, Math.round((done / total) * 100)) : 0 };
}

/** The most recently started running node drives the follow-run camera. */
export function followTarget(records: Record<string, NodeRun>): string | undefined {
  let target: NodeRun | undefined;
  let latest = Number.NEGATIVE_INFINITY;
  for (const record of Object.values(records)) {
    if (record.status !== 'running') continue;
    const started = Date.parse(record.started_at ?? '');
    if (!target || (Number.isFinite(started) && started >= latest)) {
      target = record;
      latest = Number.isFinite(started) ? started : latest;
    }
  }
  return target?.node_id;
}

export interface FollowNode {
  id: string;
  position: { x: number; y: number };
  measured?: { width?: number; height?: number };
}

/** Center of the running node when the camera should pan; null when paused, idle or already in view. */
export function followCenter(options: {
  follow: boolean;
  run?: Run | null;
  records: Record<string, NodeRun>;
  nodes: FollowNode[];
  viewport: { x: number; y: number; zoom: number };
  size: { width: number; height: number };
  margin?: number;
}): { x: number; y: number } | null {
  if (!options.follow || !runActive(options.run)) return null;
  const target = followTarget(options.records);
  const node = options.nodes.find(candidate => candidate.id === target);
  if (!node) return null;
  const center = {
    x: node.position.x + (node.measured?.width ?? 200) / 2,
    y: node.position.y + (node.measured?.height ?? 80) / 2
  };
  const screen = {
    x: center.x * options.viewport.zoom + options.viewport.x,
    y: center.y * options.viewport.zoom + options.viewport.y
  };
  const margin = options.margin ?? 48;
  if (
    screen.x >= margin &&
    screen.x <= options.size.width - margin &&
    screen.y >= margin &&
    screen.y <= options.size.height - margin
  )
    return null;
  return center;
}

/** User-driven camera moves pause follow-run; programmatic pans carry no native event and keep it on. */
export function followAfterMove(follow: boolean, event: unknown): boolean {
  const nativeEvent =
    (typeof Event !== 'undefined' && event instanceof Event) ||
    (typeof event === 'object' && event !== null && typeof (event as { type?: unknown }).type === 'string');
  return nativeEvent ? false : follow;
}

export function motionDuration(ms: number | null): string {
  if (ms === null) return '';
  return ms < 1000 ? `${ms} ms` : `${(ms / 1000).toFixed(1)} s`;
}
