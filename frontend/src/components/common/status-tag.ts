import type { TagProps } from 'naive-ui';

/** Semantic kind set frozen as a compatibility contract (Issue #393). */
export type StatusKind = 'success' | 'warning' | 'info' | 'neutral' | 'danger' | 'processing';

export const STATUS_KINDS: readonly StatusKind[] = ['success', 'warning', 'info', 'neutral', 'danger', 'processing'];

export type StatusTagSize = NonNullable<TagProps['size']>;

export interface StatusTagProps {
  kind: StatusKind;
  label?: string;
  i18nKey?: string;
  dot?: boolean;
  size?: StatusTagSize;
  icon?: string;
}

/**
 * Business domain -> value -> kind mapping baseline (Issue #393).
 * Pages never pass raw colors; they resolve a kind through this table.
 * Unknown values fall back to `neutral`.
 */
export const STATUS_KIND_MAP = {
  activation: { enabled: 'success', disabled: 'neutral' },
  agentStatus: { draft: 'warning', enabled: 'success', disabled: 'neutral' },
  presence: { online: 'success', offline: 'neutral' },
  health: { healthy: 'success', unhealthy: 'danger' },
  credential: { configured: 'success', unconfigured: 'warning' },
  protocolVersion: { current: 'neutral', outdated: 'warning' },
  runnerToken: { active: 'success', pending: 'warning', revoked: 'neutral' },
  run: {
    pending_enqueue: 'warning',
    queued: 'warning',
    pending: 'warning',
    waiting_confirmation: 'warning',
    running: 'processing',
    retrying: 'processing',
    processing: 'processing',
    succeeded: 'success',
    completed: 'success',
    published: 'success',
    failed: 'danger',
    dead: 'danger',
    cancelled: 'neutral',
    paused: 'neutral'
  },
  delivery: {
    pending: 'warning',
    queued: 'warning',
    sent: 'success',
    delivered: 'success',
    failed: 'danger',
    dead: 'danger'
  },
  logLevel: { debug: 'neutral', info: 'info', warn: 'warning', warning: 'warning', error: 'danger', fatal: 'danger' },
  auditResult: { success: 'success', failure: 'danger', failed: 'danger' },
  risk: { low: 'info', medium: 'warning', high: 'danger', critical: 'danger' },
  sideEffect: {
    none: 'neutral',
    read: 'neutral',
    write: 'warning',
    external: 'warning',
    paid: 'warning',
    destructive: 'danger'
  },
  priority: { low: 'neutral', normal: 'info', high: 'warning', urgent: 'danger', critical: 'danger' },
  source: {
    builtin: 'info',
    system: 'info',
    tenant: 'info',
    custom: 'neutral',
    personal: 'neutral',
    user: 'neutral',
    manual: 'neutral'
  },
  visibility: { private: 'neutral', tenant: 'info', public: 'info' },
  memoryStatus: {
    active: 'success',
    observing: 'processing',
    superseded: 'neutral',
    revoked: 'neutral',
    deleted: 'neutral',
    expired: 'neutral'
  },
  experienceKind: { success: 'success', failure: 'warning' },
  confidence: { confirmed: 'success', observed: 'info', derived: 'neutral' },
  indexState: {
    ready: 'success',
    failed: 'danger',
    pending: 'warning',
    degraded: 'warning',
    building: 'processing',
    not_indexed: 'neutral'
  },
  citation: { fresh: 'info', stale: 'warning' },
  metadataSource: { openrouter: 'success', litellm: 'warning', manual: 'warning' },
  workflowRound: {
    skipped: 'warning',
    failed: 'danger',
    continued: 'warning',
    broken: 'danger',
    running: 'processing',
    cancelled: 'neutral',
    pending: 'neutral',
    completed: 'success'
  },
  runSource: {
    manual: 'neutral',
    draft_debug: 'warning',
    node_debug: 'info',
    assistant: 'info',
    action_event: 'neutral',
    workflow: 'neutral',
    debug: 'info',
    draft: 'warning',
    published: 'success'
  },
  versionStatus: { draft: 'warning', published: 'success' }
} as const satisfies Record<string, Record<string, StatusKind>>;

export type StatusDomain = keyof typeof STATUS_KIND_MAP;

/** Resolve a business status/type value to its semantic kind. Unknown values map to `neutral`. */
export function statusKindOf(domain: StatusDomain, value: string | null | undefined): StatusKind {
  const table = STATUS_KIND_MAP[domain] as Record<string, StatusKind>;
  if (value == null || !Object.prototype.hasOwnProperty.call(table, value)) return 'neutral';
  return table[value] || 'neutral';
}

/** In-progress values rendered with the `processing` kind regardless of backend semantic. */
const PROCESSING_VALUES = new Set([
  'running',
  'processing',
  'retrying',
  'building',
  'indexing',
  'ingesting',
  'observing',
  'streaming'
]);

/** Map a backend CodeSet semantic to a StatusKind (CodeTag adapter). */
export function codeSetSemanticKind(semantic: Api.CodeSet.Semantic | undefined): StatusKind {
  switch (semantic) {
    case 'success':
      return 'success';
    case 'warning':
      return 'warning';
    case 'danger':
      return 'danger';
    case 'info':
      return 'info';
    default:
      return 'neutral';
  }
}

/** Resolve a CodeSet item to a kind: in-progress values use `processing`, otherwise the backend semantic. */
export function codeSetItemKind(item: { value: string; semantic?: Api.CodeSet.Semantic } | undefined): StatusKind {
  if (!item) return 'neutral';
  if (PROCESSING_VALUES.has(item.value)) return 'processing';
  return codeSetSemanticKind(item.semantic);
}
