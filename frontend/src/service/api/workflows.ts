import type { ListPageResult } from '@/hooks/common/table';
import { toListPageQuery } from '@/hooks/common/table';
import type { GenerationMode, Graph, Schema, Values } from '@/utils/workflow/graph';
import { readJson, writeJson } from '@/utils/workflow/graph';
import { request } from '../request';
import type { RequestErrorOptions } from '../request';

export interface Workflow {
  id?: string;
  input_schema?: Schema | null;
  code: string;
  name: string;
  description: string;
  enabled: boolean;
  revision: number;
  published_version_id: string | null;
}
export interface Version {
  id: string;
  number: number;
  status: string;
  graph_json: Graph;
}
export interface Detail extends Workflow {
  version: Version;
}
export interface Connector {
  code: string;
  name: string;
  kind: 'mcp' | 'openapi';
  endpoint: string;
  spec_url?: string;
  credential_name?: string;
  enabled: boolean;
  revision: number;
  snapshot_version: number;
}
export interface Capability {
  name: string;
  description: string;
  input_schema: Schema;
  fingerprint: string;
  risk: string;
  side_effect: 'external';
}
export interface CatalogGroup {
  id: string;
  title: string;
  kind: 'category' | 'capability';
  icon?: string;
}
export interface ImagePixelLimits {
  min_width?: number;
  max_width?: number;
  min_height?: number;
  max_height?: number;
  min_pixels?: number;
  max_pixels?: number;
  max_aspect?: number;
  step?: number;
}
export interface ImageSizing {
  custom: boolean;
  limits: ImagePixelLimits;
  presets?: { ratio: string; tier: string; size: string }[];
  native?: string[];
}
export interface GenerationModel {
  alias: string;
  display_name: string;
  kind: 'image' | 'video' | 'speech' | 'audio';
  default: boolean;
  modes: GenerationMode[];
  parameters: Record<string, Schema & { special?: number[]; pattern?: string; sizing?: ImageSizing }>;
}
export interface AgentKnowledge {
  code: string;
  name: string;
}
export interface AgentModel {
  max_images?: number;
  alias: string;
  display_name: string;
  tools: boolean;
  max_output_tokens: number;
  max_temperature: number;
  efforts: Record<string, number>;
  default_thinking?: number;
}
export interface AgentCatalog {
  knowledge?: AgentKnowledge[];
  models: AgentModel[];
  releases: { code: string; name: string; version: number; max_images?: number; knowledge?: AgentKnowledge[] }[];
  tools: { key: string; title: string }[];
}
export interface Catalog {
  runners?: { name: string; labels: string[] }[];
  agent?: AgentCatalog;
  media_models?: GenerationModel[];
  previews?: Record<string, Capability[]>;
  groups?: CatalogGroup[];
  node_types: {
    media_kind?: GenerationModel['kind'];
    id: string;
    title: string;
    description?: string;
    category: string;
    config_schema: Schema;
    input_schema?: Schema | null;
    output_schema: Schema;
  }[];
  actions: {
    action_id: string;
    name: string;
    description?: string;
    capability: string;
    workflow_candidate: boolean;
    input_schema: Schema | null;
    output_schema: Schema | null;
    event_trigger_candidate?: boolean;
    event_fields?: { resource?: boolean; input?: string[]; output?: string[] };
  }[];
}
export interface MediaDelivery {
  attachment_id: string;
  revision: string;
  mime_type: string;
  file_size: number;
  url: string;
  url_expires_at: string;
  original_url: string | null;
  original_url_expires_at: string | null;
  original_url_reason: string;
  thumb_available: boolean;
}
export interface VideoProgress {
  stage: string;
  started_at: string;
  finished_at?: string;
  elapsed_ms: number;
  stage_elapsed_ms: number;
  error_category?: string;
  history?: VideoStagePeriod[];
}
export interface VideoStagePeriod {
  stage: string;
  started_at: string;
  finished_at?: string;
}
export interface AgentExecution {
  id: string;
  status: string;
  compactions: number;
  steps?: {
    index: number;
    type: 'model' | 'tool_execute';
    status: string;
    tool_id?: string;
    started_at?: string;
    finished_at?: string;
  }[];
  models?: {
    id: string;
    alias?: string;
    status: string;
    started_at: string;
    finished_at?: string;
    input_tokens?: number;
    output_tokens?: number;
    cost_usd?: string;
  }[];
}

export interface MediaFailure {
  category: string;
  stage: string;
  http_status?: number;
  provider_code?: string;
  parameter?: string;
  provider_request_id?: string;
  trace_id?: string;
  model?: string;
  reason: string;
  suggestion: string;
  size?: string;
  recommended?: string;
}
export interface Snapshot {
  media_failure?: MediaFailure;
  agent?: AgentExecution;
  video?: VideoProgress;
  skipped_sources?: string[];
  id: string;
  status: string;
  started_at: string;
  input_json: unknown;
  output_json: unknown;
  error?: string;
  finished_at?: string;
}
export interface Run extends Snapshot {
  workflow_id?: string;
  video_tasks?: (VideoProgress & {
    node_run_id: string;
    node_id: string;
    parent_run_id?: string;
    item_index?: number;
  })[];
  version_id: string;
  trigger_source: string;
  graph_snapshot?: Graph;
}
export interface NodeRunLatest extends NodeRun {
  trigger_source: string;
  run_id: string;
  run_input: unknown;
}
export interface NodeRun extends Snapshot {
  run_id?: string;
  parent_run_id?: string | null;
  item_index?: number | null;
  node_id: string;
}
const root = '/api/v1/workflows/';
function post<T>(verb: string, data: Values = {}, key?: string, options?: RequestErrorOptions) {
  return request<T>({
    url: root + verb,
    method: 'post',
    data: writeJson(data),
    errorMode: options?.errorMode,
    headers: { 'Content-Type': 'application/json', ...(key ? { 'Idempotency-Key': key } : {}) },
    transformResponse: [raw => (typeof raw === 'string' && raw ? readJson(raw) : raw)]
  });
}
function page<T>(verb: string, filter: Values, number: number, size: number) {
  return post<ListPageResult<T>>(verb, { ...filter, ...toListPageQuery({ page: number, pageSize: size }) });
}
export const workflows = {
  list: (number: number) => page<Workflow>('list', {}, number, 20),
  get: (code: string) => post<Detail>('get', { code }),
  create: (code: string, name: string, key: string) => post<Detail>('create', { code, name, enabled: true }, key),
  update: (
    code: string,
    revision: number,
    changes: { graph_json?: Graph; enabled?: boolean; name?: string; description?: string },
    options?: RequestErrorOptions
  ) => post<{ revision: number }>('update', { code, revision, ...changes }, undefined, options),
  delete: (code: string, revision: number, key?: string) =>
    post<{ revision: number }>('delete', { code, revision }, key),
  publish: (code: string, revision: number) => post<{ revision: number }>('publish', { code, revision }),
  connectors: (number = 1) => page<Connector>('connector_list', {}, number, 20),
  preview: (code: string) =>
    post<{ snapshot_version: number; capabilities: Capability[] }>('capability_preview', { code }),
  saveConnector: (config: Omit<Connector, 'snapshot_version'> & { spec?: string }) =>
    post<Connector>('connector_save', { ...config }),
  refreshConnector: (code: string, revision: number) => post<Connector>('connector_refresh', { code, revision }),
  catalog: () => post<Catalog>('node_catalog'),
  runs: (code: string, number = 1, size = 20, trigger_source?: string) =>
    page<Run>('run_list', { code, ...(trigger_source ? { trigger_source } : {}) }, number, size),
  run: (code: string, input: Values, key: string) => post<Run>('run', { code, input }, key),
  draftRun: (code: string, revision: number, input: Values, key: string) =>
    post<Run>('draft_run', { code, revision, input }, key),
  nodeDebug: (code: string, node_id: string, revision: number, input: Values, upstream: Values, key: string) =>
    post<Run>('node_debug', { code, node_id, revision, input, upstream }, key),
  nodeLatest: (code: string, node_id: string) => post<NodeRunLatest | null>('node_run_latest', { code, node_id }),
  resolveMedia: (attachment_id: string, revision?: string) =>
    post<MediaDelivery>('media_resolve', { attachment_id, ...(revision ? { revision } : {}) }),
  status: (run_id: string) => post<Run>('run_get', { run_id }),
  cancel: (run_id: string) => post<Run>('run_cancel', { run_id }),
  nodes: (run_id: string, number = 1) => page<NodeRun>('node_run_list', { run_id }, number, 100),
  versions: (code: string, number: number) => page<Version>('version_list', { code }, number, 50)
};
