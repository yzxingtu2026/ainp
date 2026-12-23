import { computed, ref, watch, type Ref } from 'vue';
import { fetchAvailableChatModels } from '@/service/api/ai';
import { fetchUserPreferences, updateUserPreferences } from '@/service/api/profile';
import { $t } from '@/locales';

export type ReasoningEffort = '' | 'off' | 'low' | 'medium' | 'high';

type StoredOptions = {
  modelAlias: string;
  reasoningEffort: ReasoningEffort;
};

type RunSelection = StoredOptions & { toolPermissionMode: Api.AI.ToolPermissionMode };

function storageKey(conversationId: string) {
  return `ainp:ai-run-options:${conversationId || 'new'}`;
}

function parseMode(value: unknown): Api.AI.ToolPermissionMode {
  return value === 'auto' || value === 'full' ? value : 'ask';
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
  const toolPermissionMode = ref<Api.AI.ToolPermissionMode>('ask');
  const preference = ref<Api.Setting.Definition | null>(null);
  let applyingPreference = false;
  let persistQueue: Promise<void> = Promise.resolve();
  const selectedAlias = computed(() => modelAlias.value || defaultAlias.value);
  const selectedModel = computed(() => models.value.find(item => item.code === selectedAlias.value));

  watch(
    conversationId,
    id => {
      const saved = readSelection(id);
      modelAlias.value = saved.modelAlias;
      reasoningEffort.value = saved.reasoningEffort;
    },
    { immediate: true, flush: 'sync' }
  );
  watch(
    [modelAlias, reasoningEffort],
    () => {
      try {
        window.sessionStorage.setItem(storageKey(conversationId.value), JSON.stringify(storedOptions()));
      } catch {
        // Keep the in-memory selection when storage is unavailable.
      }
    },
    { flush: 'sync' }
  );
  watch(
    toolPermissionMode,
    mode => {
      if (applyingPreference) return;
      // Serialize rapid toggles so each save uses the revision returned by the previous one.
      persistQueue = persistQueue.then(() => persistPermissionMode(mode));
    },
    { flush: 'sync' }
  );
  watch(selectedModel, model => {
    if (model && reasoningEffort.value && !model.available_efforts.includes(reasoningEffort.value)) {
      reasoningEffort.value = '';
    }
  });

  function applyPreference(definition: Api.Setting.Definition) {
    preference.value = definition;
    applyingPreference = true;
    toolPermissionMode.value = parseMode(definition.values.tool_permission_mode);
    applyingPreference = false;
  }

  async function persistPermissionMode(mode: Api.AI.ToolPermissionMode) {
    if (!preference.value) {
      const { data } = await fetchUserPreferences();
      if (data) preference.value = data;
    }
    const definition = preference.value;
    if (definition) {
      const { data } = await updateUserPreferences(definition.revision, {
        ...definition.values,
        tool_permission_mode: mode
      });
      if (data) {
        preference.value = data;
        return;
      }
      // Another surface may have saved first (revision conflict): refetch and retry once.
      const { data: fresh } = await fetchUserPreferences();
      if (fresh) {
        const retry = await updateUserPreferences(fresh.revision, { ...fresh.values, tool_permission_mode: mode });
        if (retry.data) {
          preference.value = retry.data;
          return;
        }
        preference.value = fresh;
      }
    }
    applyingPreference = true;
    toolPermissionMode.value = parseMode(preference.value?.values.tool_permission_mode);
    applyingPreference = false;
    window.$message?.error($t('page.aiWorkspace.permissionSaveFailed'));
  }

  async function load() {
    const [modelResult, preferenceResult] = await Promise.all([fetchAvailableChatModels(), fetchUserPreferences()]);
    models.value = modelResult.data || [];
    if (modelAlias.value && !models.value.some(item => item.code === modelAlias.value)) modelAlias.value = '';
    if (preferenceResult.data) applyPreference(preferenceResult.data);
  }

  function requestOptions({ includeToolPermission = true } = {}): Record<string, string> {
    const options: Record<string, string> = {};
    if (modelAlias.value && modelAlias.value !== defaultAlias.value) options.model_alias = modelAlias.value;
    if (reasoningEffort.value && selectedModel.value?.available_efforts.includes(reasoningEffort.value)) {
      options.reasoning_effort = reasoningEffort.value;
    }
    if (includeToolPermission && toolPermissionMode.value !== 'ask')
      options.tool_permission_mode = toolPermissionMode.value;
    return options;
  }

  function storedOptions(): StoredOptions {
    return { modelAlias: modelAlias.value, reasoningEffort: reasoningEffort.value };
  }

  function snapshot(): RunSelection {
    return { ...storedOptions(), toolPermissionMode: toolPermissionMode.value };
  }

  function carryTo(conversation: string, selection: StoredOptions) {
    // Restore the live refs too: creating the conversation flips conversationId
    // from '' to its id, and that watcher reloads the (still empty) new key and
    // clears the selection. Applying the captured snapshot keeps the picker and
    // the persisted key in sync so the next turn keeps the chosen model.
    modelAlias.value = selection.modelAlias;
    reasoningEffort.value = selection.reasoningEffort;
    try {
      window.sessionStorage.setItem(
        storageKey(conversation),
        JSON.stringify({ modelAlias: selection.modelAlias, reasoningEffort: selection.reasoningEffort })
      );
    } catch {
      // Keep the in-memory selection when storage is unavailable.
    }
  }

  return {
    models,
    modelAlias,
    reasoningEffort,
    toolPermissionMode,
    selectedModel,
    load,
    requestOptions,
    snapshot,
    carryTo
  };
}