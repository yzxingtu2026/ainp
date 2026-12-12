import type { NodeRun } from '@/service/api/workflows';

export type PanelState = 'hidden' | 'collapsed' | 'expanded';
export type PanelSource = 'debug' | 'draft' | 'published' | '';

const terminalStatuses = new Set(['succeeded', 'failed', 'cancelled']);

/** Three panel states: no run renders nothing, a run collapses to the badge bar, expansion is user-driven. */
export function panelState(options: {
  record?: NodeRun | null;
  skipped?: boolean;
  expanded?: boolean;
  input?: boolean;
  pending?: boolean;
}): PanelState {
  if (options.input) return 'expanded';
  if (!options.record && !options.skipped && !options.pending) return 'hidden';
  return options.expanded ? 'expanded' : 'collapsed';
}

/** Failed runs expand by default so the reason is visible; success/skip stay collapsed. */
export function defaultExpanded(status?: string): boolean {
  return status === 'failed';
}

/** Accordion: expanding one panel collapses the rest; toggling the open one collapses it. */
export function accordion(current: string, id: string): string {
  return current === id ? '' : id;
}

/** Expansion change when a node record reaches a terminal status; null keeps the user's choice. */
export function expansionTransition(
  previous: NodeRun | null | undefined,
  next: NodeRun | null | undefined
): 'expand' | 'collapse' | null {
  if (!next || !terminalStatuses.has(next.status)) return null;
  if (previous && previous.id === next.id && previous.status === next.status) return null;
  return next.status === 'failed' ? 'expand' : 'collapse';
}

/** Semantic source tag for the collapsed badge bar. */
export function panelSource(source?: string): PanelSource {
  if (source === 'node_debug') return 'debug';
  if (source === 'draft_debug') return 'draft';
  return source ? 'published' : '';
}
