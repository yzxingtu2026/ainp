// @vitest-environment happy-dom

import { nextTick, ref } from 'vue';
import { beforeEach, describe, expect, it, vi } from 'vitest';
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

describe('useRunModelOptions carryTo', () => {
  beforeEach(() => {
    window.sessionStorage.clear();
  });

  it('restores the captured selection after the new-conversation watcher clears the live refs', async () => {
    const conversationId = ref('');
    const defaultAlias = ref('default-model');
    const options = useRunModelOptions(conversationId, defaultAlias);
    await options.load();

    options.modelAlias.value = 'qwen4-max';
    options.reasoningEffort.value = 'medium';
    options.toolPermissionMode.value = 'full';
    const selection = options.snapshot();
    expect(selection).toEqual({ modelAlias: 'qwen4-max', reasoningEffort: 'medium', toolPermissionMode: 'full' });

    // Creating the conversation flips the id from '' to its id; the watcher then
    // reloads the still-empty new key and clears the live selection. Emulate that
    // clobber deterministically instead of depending on watcher flush ordering.
    conversationId.value = 'conv-1';
    options.modelAlias.value = '';
    options.reasoningEffort.value = '';
    await nextTick();

    expect(options.toolPermissionMode.value).toBe('ask');
    options.carryTo('conv-1', selection);
    await nextTick();

    expect(options.modelAlias.value).toBe('qwen4-max');
    expect(options.reasoningEffort.value).toBe('medium');
    expect(options.requestOptions()).toMatchObject({
      model_alias: 'qwen4-max',
      reasoning_effort: 'medium',
      tool_permission_mode: 'full'
    });
    expect(JSON.parse(window.sessionStorage.getItem('ainp:ai-run-options:conv-1') || '{}')).toMatchObject({
      modelAlias: 'qwen4-max',
      toolPermissionMode: 'full',
      reasoningEffort: 'medium'
    });
    conversationId.value = '';
    await nextTick();
    expect(options.toolPermissionMode.value).toBe('ask');
    conversationId.value = 'conv-1';
    await nextTick();
    expect(options.toolPermissionMode.value).toBe('full');
  });
});
