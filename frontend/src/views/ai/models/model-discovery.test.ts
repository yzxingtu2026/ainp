import { AxiosError } from 'axios';
import { describe, expect, it, vi } from 'vitest';
import type { discoverAIModels } from '@/service/api';

vi.mock('@/service/api', () => ({ discoverAIModels: vi.fn() }));
vi.mock('@/service/request', async () => {
  const actual = await vi.importActual<typeof import('@/service/request/error')>('@/service/request/error');
  return { getRequestErrorMessage: actual.getRequestErrorMessage };
});

import { loadDiscoveredModels } from './model-discovery';

type Page = Awaited<ReturnType<typeof discoverAIModels>>;

function model(id: string) {
  return { id, display_name: id } as Api.AI.RemoteModel;
}

function ok(items: Api.AI.RemoteModel[], nextCursor = ''): Page {
  return { data: { items, next_cursor: nextCursor }, error: null } as Page;
}

function backendFail(message: string): Page {
  const error = new AxiosError('Request failed with status code 200');
  error.response = { status: 200, data: { code: 10001, message } } as AxiosError['response'];
  return { data: null, error } as Page;
}

function pages(...list: Page[]) {
  let call = 0;
  return vi.fn(async () => list[Math.min(call++, list.length - 1)]) as unknown as typeof discoverAIModels;
}

describe('loadDiscoveredModels', () => {
  it('aggregates cursor pages and deduplicates candidates', async () => {
    const request = pages(ok([model('a'), model('b')], 'c1'), ok([model('b'), model('c')]));
    const models = await loadDiscoveredModels('provider-1', request);
    expect(models.map(item => item.id)).toEqual(['a', 'b', 'c']);
    expect(request).toHaveBeenCalledTimes(2);
  });

  it('surfaces the backend guidance instead of silently returning null', async () => {
    const request = pages(ok([model('first')], 'next'), backendFail('供应商拒绝了凭证（401/403）。请检查 API Key'));
    await expect(loadDiscoveredModels('provider-1', request)).rejects.toThrow('供应商拒绝了凭证');
    expect(request).toHaveBeenCalledTimes(2);
  });

  it('treats an empty provider list as a successful empty result', async () => {
    expect(await loadDiscoveredModels('provider-1', pages(ok([])))).toEqual([]);
  });

  it('rejects a repeated cursor', async () => {
    const request = pages(ok([model('a')], 'same'), ok([model('b')], 'same'));
    await expect(loadDiscoveredModels('provider-1', request)).rejects.toThrow('重复游标');
  });
});
