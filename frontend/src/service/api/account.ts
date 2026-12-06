import { request } from '../request';
import { getAuthorization, handleExpiredRequest } from '../request/shared';
import { getServiceBaseURL, buildServiceURL } from '@/utils/service';
import { localStg } from '@/utils/storage';

const ACCOUNT_API = {
  list: '/api/v1/system/accounts/list',
  export: '/api/v1/system/accounts/export',
  exportOptions: '/api/v1/system/accounts/export/options',
  exportAsync: '/api/v1/system/accounts/export/async',
  get: '/api/v1/system/accounts/get',
  create: '/api/v1/system/accounts/create',
  update: '/api/v1/system/accounts/update',
  statusUpdate: '/api/v1/system/accounts/status/update',
  rolesUpdate: '/api/v1/system/accounts/roles/update',
  passwordReset: '/api/v1/system/accounts/password/reset',
  identityList: '/api/v1/system/accounts/identities/list',
  identityBind: '/api/v1/system/accounts/identities/bind',
  identityUnbind: '/api/v1/system/accounts/identities/unbind'
} as const;

export function fetchAccountList(params: Api.Account.ListParams) {
  return request<Api.Account.ListResult>({ url: ACCOUNT_API.list, method: 'post', data: params });
}

export function fetchAccountExportOptions() {
  return request<{ formats: string[]; async_enabled: boolean }>({
    url: ACCOUNT_API.exportOptions,
    method: 'post',
    data: {}
  });
}

export function enqueueAccountExport(params: Api.Account.ListParams & { format: string; visible_columns: string[] }) {
  return request<{ job_id: string }>({ url: ACCOUNT_API.exportAsync, method: 'post', data: params });
}

export { ACCOUNT_API };

/** Binary Action response uses the same bearer credential and refresh flow as JSON Actions. */
export async function downloadAccountExport(
  params: Api.Account.ListParams & { format: string; visible_columns: string[] }
) {
  const isProxy = import.meta.env.DEV && import.meta.env.VITE_HTTP_PROXY === 'Y';
  const url = buildServiceURL(getServiceBaseURL(import.meta.env, isProxy).baseURL, ACCOUNT_API.export);
  async function send() {
    return fetch(url, {
      method: 'POST',
      headers: {
        Authorization: getAuthorization() || '',
        'Content-Type': 'application/json',
        'Accept-Language': localStg.get('lang') || 'zh-CN'
      },
      body: JSON.stringify(params)
    });
  }
  let response = await send();
  if (response.status === 401 && (await handleExpiredRequest(request.state))) response = await send();
  if (!response.ok) {
    const payload = await response.json().catch(() => null);
    throw new Error(payload?.message || 'Export failed');
  }
  return response.blob();
}

export function fetchAccount(id: string) {
  return request<Api.Account.Record>({ url: ACCOUNT_API.get, method: 'post', data: { id } });
}

export function createAccount(data: Api.Account.CreateParams) {
  return request<Api.Account.Record>({ url: ACCOUNT_API.create, method: 'post', data });
}

export function updateAccount(data: Api.Account.UpdateParams) {
  return request<Api.Account.Record>({ url: ACCOUNT_API.update, method: 'post', data });
}

export function updateAccountStatus(id: string, status: Api.Account.ActivationStatus) {
  return request<{ id: string; status: Api.Account.ActivationStatus }>({
    url: ACCOUNT_API.statusUpdate,
    method: 'post',
    data: { id, status }
  });
}

export function updateAccountRoles(id: string, roleIds: string[]) {
  return request<{ id: string; roles: Api.Account.RoleBrief[] }>({
    url: ACCOUNT_API.rolesUpdate,
    method: 'post',
    data: { id, role_ids: roleIds }
  });
}

export function resetAccountPassword(id: string, password: string) {
  return request<{ id: string }>({
    url: ACCOUNT_API.passwordReset,
    method: 'post',
    data: { id, password }
  });
}

export function fetchAccountIdentities(accountId: string) {
  return request<Api.Account.ManagedIdentity[]>({
    url: ACCOUNT_API.identityList,
    method: 'post',
    data: { account_id: accountId }
  });
}

export function bindAccountIdentity(data: Api.Account.BindIdentityParams) {
  return request<Api.Account.ManagedIdentity>({ url: ACCOUNT_API.identityBind, method: 'post', data });
}

export function unbindAccountIdentity(accountId: string, identityId: string) {
  return request<{ account_id: string; identity_id: string }>({
    url: ACCOUNT_API.identityUnbind,
    method: 'post',
    data: { account_id: accountId, identity_id: identityId }
  });
}
