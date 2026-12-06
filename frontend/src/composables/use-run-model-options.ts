import { computed, ref, watch, type Ref } from 'vue';
import { fetchAvailableChatModels } from '@/service/api/ai';

export type ReasoningEffort = '' | 'off' | 'low' | 'medium' | 'high';

type StoredOptions = { modelAlias: string; reasoningEffort: ReasoningEffort };

function storageKey(conversationId: string) {
  return `ainp:ai-run-options:${conversationId || 'new'}`;
}

function readSelection(conversationId: string): StoredOptions {
  try {
    const raw = window.sessionStorage.getItem(storageKey(conversationId));
    if (raw) {
      const value = JSON.parse(raw) as StoredOptions;
      return {
        modelAlias: typeof value.modelAlias === 'string' ? value.modelAlias : '',
        reasoningEffort: ['', 'off', 'low', 'medium', 'high'].includes(value.reasoningEffort)
          ? value.reasoningEffort
          : ''
      };
    }
  } catch {
    // Session storage may be disabled; selection still works for the current view.
  }
  return { modelAlias: '', reasoningEffort: '' };
}

export function useRunModelOptions(conversationId: Ref<string>, defaultAlias: Ref<string>) {
  const models = ref<Api.AI.AvailableChatModel[]>([]);
  const modelAlias = ref('');
  const reasoningEffort = ref<ReasoningEffort>('');
  const selectedAlias = computed(() => modelAlias.value || defaultAlias.value);
  const selectedModel = computed(() => models.value.find(item => item.code === selectedAlias.value));

  watch(
    conversationId,
    id => {
      const saved = readSelection(id);
      modelAlias.value = saved.modelAlias;
      reasoningEffort.value = saved.reasoningEffort;
    },
    { immediate: true }
  );
  watch([modelAlias, reasoningEffort], () => {
    try {
      window.sessionStorage.setItem(
        storageKey(conversationId.value),
        JSON.stringify({ modelAlias: modelAlias.value, reasoningEffort: reasoningEffort.value })
      );
    } catch {
      // Keep the in-memory selection when storage is unavailable.
    }
  });
  watch(selectedModel, model => {
    if (model && reasoningEffort.value && !model.available_efforts.includes(reasoningEffort.value)) {
      reasoningEffort.value = '';
    }
  });

  async function load() {
    const { data } = await fetchAvailableChatModels();
    models.value = data || [];
    if (modelAlias.value && !models.value.some(item => item.code === modelAlias.value)) modelAlias.value = '';
  }

  function requestOptions(): Record<string, string> {
    const options: Record<string, string> = {};
    if (modelAlias.value && modelAlias.value !== defaultAlias.value) options.model_alias = modelAlias.value;
    if (reasoningEffort.value && selectedModel.value?.available_efforts.includes(reasoningEffort.value)) {
      options.reasoning_effort = reasoningEffort.value;
    }
    return options;
  }

  function carryTo(conversation: string) {
    try {
      window.sessionStorage.setItem(
        storageKey(conversation),
        JSON.stringify({ modelAlias: modelAlias.value, reasoningEffort: reasoningEffort.value })
      );
    } catch {
      // Keep the in-memory selection when storage is unavailable.
    }
  }

  return { models, modelAlias, reasoningEffort, selectedModel, load, requestOptions, carryTo };
}
