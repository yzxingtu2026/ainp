import { discoverAIModels } from '@/service/api';

// The provider can return several cursor pages and may repeat a candidate across pages.
export async function loadDiscoveredModels(
  providerId: string,
  requestPage: typeof discoverAIModels = discoverAIModels
): Promise<Api.AI.RemoteModel[] | null> {
  const items = new Map<string, Api.AI.RemoteModel>();
  const cursors = new Set<string>();
  let cursor = '';
  for (let page = 0; page < 100; page += 1) {
    const { data, error } = await requestPage(providerId, cursor);
    if (error || !data) return null;
    for (const model of data.items) {
      if (!items.has(model.id)) items.set(model.id, model);
    }
    const next = data.next_cursor?.trim() || '';
    if (!next) return [...items.values()];
    if (next === cursor || cursors.has(next)) throw new Error('模型发现接口返回重复游标');
    cursors.add(next);
    cursor = next;
  }
  throw new Error('模型发现页数超过上限');
}
