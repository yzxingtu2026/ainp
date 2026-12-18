import { computed, ref } from 'vue';
import { fetchAssistantPersonalization } from '@/service/api';

const snapshot = ref<Api.AI.AssistantPersonalization | null>(null);
const loading = ref(false);
const frozen = ref(false);
const pendingPrompt = ref('');
let identity = '';
let generation = 0;

export function useAssistantPersonalization() {
  async function load(currentIdentity = '', allowReplace = true) {
    if (currentIdentity !== identity) {
      generation++;
      loading.value = false;
      identity = currentIdentity;
      snapshot.value = null;
      frozen.value = false;
    }
    if (loading.value || (frozen.value && snapshot.value)) return;
    const version = generation;
    loading.value = true;
    try {
      const { data } = await fetchAssistantPersonalization();
      if (version === generation && data && (allowReplace || !snapshot.value) && !frozen.value) snapshot.value = data;
    } finally {
      if (version === generation) loading.value = false;
    }
  }

  function freeze() {
    frozen.value = true;
  }

  function choose(prompt: string) {
    pendingPrompt.value = prompt;
    freeze();
  }

  function consumePrompt() {
    const prompt = pendingPrompt.value;
    pendingPrompt.value = '';
    return prompt;
  }

  function reset() {
    generation++;
    loading.value = false;
    snapshot.value = null;
    frozen.value = false;
    pendingPrompt.value = '';
    identity = '';
  }

  return {
    snapshot: computed(() => snapshot.value),
    greeting: computed(() => snapshot.value?.greeting || ''),
    suggestions: computed(() => snapshot.value?.suggestions || []),
    loading: computed(() => loading.value),
    frozen: computed(() => frozen.value),
    load,
    freeze,
    choose,
    consumePrompt,
    reset
  };
}
