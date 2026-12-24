import type { ListPageQuery, ListPageResult } from '@/hooks/common/table';
import { request } from '../request';

export interface Runner {
  id: string;
  name: string;
  protocol_version: number;
  status: 'online' | 'offline';
  capacity: number;
  labels: string[];
  created_at: string;
  last_heartbeat_at: string;
  revoked_at: string | null;
}

export interface RunnerDetail extends Runner {
  current_protocol_version: number;
  credential: Pick<Credential, 'prefix' | 'revoked_at'>;
  stats: {
    total: number;
    success_rate: number | null;
    failed: number;
    running: number;
    queued: number;
    average_duration_ms: number | null;
    last_started_at: string | null;
  };
}

export interface Credential {
  id: string;
  name: string;
  prefix: string;
  created_at: string;
  last_used_at: string | null;
  revoked_at: string | null;
  can_collect: boolean;
}

interface NodePage extends ListPageResult<Runner> {
  has_online: boolean;
  has_credentials: boolean;
  protocol_version: number;
}

const root = '/api/v1/operations/runners';
export const getRunner = (id: string) => request<RunnerDetail>({ url: root + '/get', method: 'post', data: { id } });
export const listNodes = (data: ListPageQuery) => request<NodePage>({ url: root + '/list', method: 'post', data });
export const listCredentials = (data: ListPageQuery) =>
  request<ListPageResult<Credential>>({ url: root + '/tokens/list', method: 'post', data });
export const createCredential = (name: string, key: string) =>
  request<{ id: string }>({
    url: root + '/tokens/create',
    method: 'post',
    data: { name },
    headers: { 'Idempotency-Key': key }
  });
export const issueCredential = (id: string) =>
  request<{ token: string }>({ url: root + '/tokens/issue', method: 'post', data: { id } });
export const revokeCredential = (id: string) => request({ url: root + '/tokens/revoke', method: 'post', data: { id } });
export const deleteRunner = (id: string, key: string) =>
  request<{ id: string }>({ url: root + '/delete', method: 'post', data: { id }, headers: { 'Idempotency-Key': key } });
export const forceOffline = (id: string) => request({ url: root + '/force-offline', method: 'post', data: { id } });

export interface RunnerJob {
  owner_type: string;
  workflow_run_id?: string;
  node_run_id?: string;
  command_full: string;
  stdout_full: string;
  stderr_full: string;
  command_available: boolean;
  output_legacy: boolean;
  script_source: string;
  script_language: string;
  script_kind: 'workflow_source' | 'agent_command';
  source_available: boolean;
  node_id: string;
  workflow_id: string;
  workflow_name: string;
  version_id: string;
  trigger_source: string;
  id: string;
  runner_id: string;
  run_id: string;
  invocation_id: string;
  conversation_id: string;
  status: 'queued' | 'running' | 'completed' | 'failed' | 'cancelled';
  created_at: string;
  started_at: string | null;
  finished_at: string | null;
  deadline: string;
  stdout: string;
  stderr: string;
  exit_code: number | null;
  failure_category: string;
  summary: string;
}
export const listRunnerJobs = (data: ListPageQuery & { runner_id: string; status?: string }) =>
  request<ListPageResult<RunnerJob>>({ url: root + '/jobs/list', method: 'post', data });
