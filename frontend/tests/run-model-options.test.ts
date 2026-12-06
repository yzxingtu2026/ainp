import { afterEach, describe, expect, it, vi } from 'vitest';
import { effectScope, nextTick, ref } from 'vue';
import { useRunModelOptions } from '../src/composables/use-run-model-options';

vi.mock('../src/service/api/ai', () => ({
  fetchAvailableChatModels: vi.fn(async () => ({
    data: [
      {
        code: 'default',
        display_name: 'Default',
        supports_reasoning: true,
        available_efforts: ['off', 'low', 'medium', 'high']
      },
      { code: 'simple', display_name: 'Simple', supports_reasoning: false, available_efforts: [] }
    ]
  }))
}));

afterEach(() => window.sessionStorage.clear());

describe('run model options', () => {
  it('keeps default requests unchanged and restores selections per conversation', async () => {
    const scope = effectScope();
    const conversation = ref('conversation-a');
    const options = scope.run(() => useRunModelOptions(conversation, ref('default')))!;
    await options.load();
    expect(options.requestOptions()).toEqual({});

    options.reasoningEffort.value = 'high';
    await nextTick();
    expect(options.requestOptions()).toEqual({ reasoning_effort: 'high' });

    conversation.value = 'conversation-b';
    await nextTick();
    expect(options.requestOptions()).toEqual({});
    options.modelAlias.value = 'simple';
    options.reasoningEffort.value = 'medium';
    await nextTick();
    expect(options.requestOptions()).toEqual({ model_alias: 'simple' });

    conversation.value = 'conversation-a';
    await nextTick();
    expect(options.requestOptions()).toEqual({ reasoning_effort: 'high' });
    scope.stop();
  });
});
