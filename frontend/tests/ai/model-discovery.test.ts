import { describe, expect, it, vi } from 'vitest';
import { loadDiscoveredModels } from '@/views/ai/models/model-discovery';
import type { discoverAIModels } from '@/service/api';

const model = (id: string) => ({ id, display_name: id, imported: false }) as Api.AI.RemoteModel;

describe('cursor model discovery', () => {
  it('loads later pages, deduplicates model IDs and stops at the final page', async () => {
    const request = vi
      .fn()
      .mockResolvedValueOnce({ data: { items: [model('first'), model('same')], next_cursor: 'more-models' } })
      .mockResolvedValueOnce({ data: { items: [model('same'), model('last')] } });
    const items = await loadDiscoveredModels('provider-1', request as typeof discoverAIModels, 'anthropic');
    expect(request.mock.calls).toEqual([
      ['provider-1', '', 'anthropic'],
      ['provider-1', 'more-models', 'anthropic']
    ]);
    expect(items.map(item => item.id)).toEqual(['first', 'same', 'last']);
  });

  it('stops a repeated cursor instead of requesting forever', async () => {
    const request = vi.fn().mockResolvedValue({ data: { items: [], next_cursor: 'same' } });
    await expect(loadDiscoveredModels('provider-1', request as typeof discoverAIModels)).rejects.toThrow('重复游标');
    expect(request).toHaveBeenCalledTimes(2);
  });

  it('does not expose an incomplete candidate list after a page request fails', async () => {
    const request = vi
      .fn()
      .mockResolvedValueOnce({ data: { items: [model('first')], next_cursor: 'next' } })
      .mockResolvedValueOnce({ data: null, error: new Error('failed') });
    await expect(loadDiscoveredModels('provider-1', request as typeof discoverAIModels)).rejects.toThrow(
      '模型发现失败'
    );
    expect(request).toHaveBeenCalledTimes(2);
  });
});
