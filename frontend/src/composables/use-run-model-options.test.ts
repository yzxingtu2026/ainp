// @vitest-environment happy-dom

import { flushPromises } from '@vue/test-utils';
import { nextTick, ref } from 'vue';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fetchUserPreferences, updateUserPreferences } from '@/service/api/profile';
import { useRunModelOptions } from './use-run-model-options';

vi.mock('@/service/api/ai', () => ({
  fetchAvailableChatModels: vi.fn(async () => ({
    data: [
      { code: 'default-model', display_name: 'Default', supports_reasoning: false, available_efforts: [] },
      {
        code: 'qwen4-max',
        display_name: 'Qwen4 Max',
        supports_reasoning: true,
        available_efforts: ['off', 'low', 'medium', 'high']
      }
    ]
  }))
}));
vi.mock('@/service/api/profile', () => ({
  fetchUserPreferences: vi.fn(),
  updateUserPreferences: vi.fn()
}));
vi.mock('@/locales', () => ({ $t: (key: string) => key }));

function definition(revision: number, mode: string): Api.Setting.Definition {
  return {
    key: 'profile.runtime_preferences',
    revision,
    values: {
      preferred_address_override: '',
      timezone: 'Asia/Shanghai',
      locale: 'zh-CN',
      response_style: 'standard',
      date_format: 'YYYY-MM-DD',
      time_format: '24h',
      history_reference_enabled: true,
      auto_memory_enabled: true,
      tool_permission_mode: mode
    }
  } as unknown as Api.Setting.Definition;
}

function mockPreference(revision: number, mode: string) {
  vi.mocked(fetchUserPreferences).mockResolvedValue({ data: definition(revision, mode) } as any);
}

function mockUpdateSuccess() {
  vi.mocked(updateUserPreferences).mockImplementation(async (revision: number, values: Record<string, unknown>) => {
    const next = definition(revision + 1, String(values.tool_permission_mode));
    next.values = { ...values };
    return { data: next } as any;
  });
}

describe('useRunModelOptions user-level tool permission mode', () => {
  beforeEach(() => {
    window.sessionStorage.clear();
    vi.mocked(fetchUserPreferences).mockReset();
    vi.mocked(updateUserPreferences).mockReset();
    window.$message = { error: vi.fn() } as any;
  });

  it('loads the persisted user preference and keeps it across conversation switches', async () => {
    mockPreference(3, 'full');
    const conversationId = ref('');
    const options = useRunModelOptions(conversationId, ref('default-model'));
    await options.load();

    expect(options.toolPermissionMode.value).toBe('full');
    expect(options.requestOptions()).toMatchObject({ tool_permission_mode: 'full' });
    expect(updateUserPreferences).not.toHaveBeenCalled();

    conversationId.value = 'conv-1';
    await nextTick();
    expect(options.toolPermissionMode.value).toBe('full');
    conversationId.value = '';
    await nextTick();
    expect(options.toolPermissionMode.value).toBe('full');
    expect(options.requestOptions()).toMatchObject({ tool_permission_mode: 'full' });
  });

  it('persists toggles as the user preference and serializes revisions', async () => {
    mockPreference(0, 'ask');
    mockUpdateSuccess();
    const options = useRunModelOptions(ref(''), ref('default-model'));
    await options.load();

    options.toolPermissionMode.value = 'auto';
    await flushPromises();
    expect(updateUserPreferences).toHaveBeenCalledTimes(1);
    expect(updateUserPreferences).toHaveBeenLastCalledWith(
      0,
      expect.objectContaining({ timezone: 'Asia/Shanghai', tool_permission_mode: 'auto' })
    );

    options.toolPermissionMode.value = 'full';
    await flushPromises();
    expect(updateUserPreferences).toHaveBeenCalledTimes(2);
    expect(updateUserPreferences).toHaveBeenLastCalledWith(1, expect.objectContaining({ tool_permission_mode: 'full' }));
    expect(options.toolPermissionMode.value).toBe('full');
    expect(window.$message?.error).not.toHaveBeenCalled();
  });

  it('refetches and retries once on revision conflict', async () => {
    mockPreference(0, 'ask');
    vi.mocked(updateUserPreferences)
      .mockResolvedValueOnce({ error: {} } as any)
      .mockImplementationOnce(async (revision: number, values: Record<string, unknown>) => {
        const next = definition(revision + 1, String(values.tool_permission_mode));
        next.values = { ...values };
        return { data: next } as any;
      });
    const options = useRunModelOptions(ref(''), ref('default-model'));
    await options.load();
    mockPreference(5, 'auto');

    options.toolPermissionMode.value = 'full';
    await flushPromises();

    expect(updateUserPreferences).toHaveBeenCalledTimes(2);
    expect(updateUserPreferences).toHaveBeenLastCalledWith(5, expect.objectContaining({ tool_permission_mode: 'full' }));
    expect(options.toolPermissionMode.value).toBe('full');
    expect(window.$message?.error).not.toHaveBeenCalled();
  });

  it('rolls back to the last saved choice when persistence fails', async () => {
    mockPreference(2, 'auto');
    vi.mocked(updateUserPreferences).mockResolvedValue({ error: {} } as any);
    const options = useRunModelOptions(ref(''), ref('default-model'));
    await options.load();

    options.toolPermissionMode.value = 'full';
    await flushPromises();

    expect(options.toolPermissionMode.value).toBe('auto');
    expect(window.$message?.error).toHaveBeenCalledWith('page.aiWorkspace.permissionSaveFailed');
  });

  it('carryTo restores model options without touching the user-level permission mode', async () => {
    mockPreference(1, 'full');
    mockUpdateSuccess();
    const conversationId = ref('');
    const options = useRunModelOptions(conversationId, ref('default-model'));
    await options.load();

    options.modelAlias.value = 'qwen4-max';
    options.reasoningEffort.value = 'medium';
    const selection = options.snapshot();
    expect(selection).toEqual({ modelAlias: 'qwen4-max', reasoningEffort: 'medium', toolPermissionMode: 'full' });

    conversationId.value = 'conv-1';
    options.modelAlias.value = '';
    options.reasoningEffort.value = '';
    await nextTick();

    options.carryTo('conv-1', selection);
    await nextTick();

    expect(options.modelAlias.value).toBe('qwen4-max');
    expect(options.reasoningEffort.value).toBe('medium');
    expect(options.toolPermissionMode.value).toBe('full');
    expect(options.requestOptions()).toMatchObject({
      model_alias: 'qwen4-max',
      reasoning_effort: 'medium',
      tool_permission_mode: 'full'
    });
    const stored = JSON.parse(window.sessionStorage.getItem('ainp:ai-run-options:conv-1') || '{}');
    expect(stored).toEqual({ modelAlias: 'qwen4-max', reasoningEffort: 'medium' });
    expect(updateUserPreferences).not.toHaveBeenCalled();
  });
});