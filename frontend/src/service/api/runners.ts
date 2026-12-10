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
export const forceOffline = (id: string) => request({ url: root + '/force-offline', method: 'post', data: { id } });
