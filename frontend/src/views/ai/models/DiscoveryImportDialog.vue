<script setup lang="tsx">
import { computed, h, ref, watch } from 'vue';
import { NTag } from 'naive-ui';
import type { DataTableColumns } from 'naive-ui';
import { $t } from '@/locales';
import { MODEL_FEATURES, MODEL_MODALITIES, MODEL_TYPES, STRUCTURED_OUTPUT_STRATEGIES } from '@/constants/ai';
import { importAIDeployments } from '@/service/api';
import { loadDiscoveredModels } from './model-discovery';
import { resolveModelContextBudget, type ContextBudgetFieldError } from './model-context-budget';

const props = defineProps<{
  providerId: string;
  canImport?: boolean;
  initialModelId?: string;
  configureModelIds?: string[];
}>();
const emit = defineEmits<{
  imported: [];
  configure: [model: Api.AI.RemoteModel, queuedModelIds: string[]];
}>();
const show = defineModel<boolean>('show', { required: true });
const discoveryLoading = ref(false);
const discoveryError = ref('');
const discoveryRetry = ref(0);
const importing = ref(false);
let discoveryRequest = 0;
const remoteModels = ref<Api.AI.RemoteModel[]>([]);
const manualQueue = ref<Api.AI.RemoteModel[]>([]);
const selectedRemote = ref<Array<string | number>>([]);
const remoteKeyword = ref('');
const capabilityFilters = ref<string[]>([]);
const advancedOverride = ref(false);
const importType = ref('chat');
const importInputModalities = ref<string[]>(['text']);
const importOutputModalities = ref<string[]>(['text']);
const importFeatures = ref<string[]>([]);
const importStructuredOutputStrategies = ref<string[]>([]);
const importContextWindow = ref<number | null>(null);
const importMaxOutputTokens = ref<number | null>(null);
const importContextBudget = computed(() =>
  resolveModelContextBudget(importType.value, importContextWindow.value, importMaxOutputTokens.value)
);
function contextBudgetError(error?: ContextBudgetFieldError) {
  return error ? $t(`aiModel.contextBudgetErrors.${error}`) : undefined;
}
watch(
  () => importFeatures.value.includes('structured_output'),
  enabled => {
    if (!enabled) importStructuredOutputStrategies.value = [];
  }
);
const importCandidates = computed(() => {
  const keyword = remoteKeyword.value.trim().toLowerCase();
  return remoteModels.value
    .filter(
      x =>
        !x.imported &&
        (!keyword || x.id.toLowerCase().includes(keyword) || x.display_name.toLowerCase().includes(keyword)) &&
        capabilityFilters.value.every(filter =>
          filter === 'vision'
            ? x.suggested_capabilities.input_modalities.includes('image')
            : x.suggested_capabilities.features.includes(filter)
        )
    )
    .sort((a, b) => (a.suggested_type || 'zz').localeCompare(b.suggested_type || 'zz') || a.id.localeCompare(b.id));
});
function metadataSourceLabel(source: string) {
  if (!source) return '未收录';
  return (
    (
      {
        openrouter: 'OpenRouter',
        litellm: 'LiteLLM 快照',
        manual: '人工覆盖'
      } as Record<string, string>
    )[source] || source
  );
}
function featureLabel(feature: string) {
  const known = MODEL_FEATURES.find(item => item === feature);
  return known ? $t(`aiModel.features.${known}`) : feature;
}
function strategyLabel(strategy: string) {
  const known = STRUCTURED_OUTPUT_STRATEGIES.find(item => item === strategy);
  return known ? $t(`aiModel.structuredOutputStrategies.${known}`) : strategy;
}
function modalityLabel(modality: string) {
  const known = MODEL_MODALITIES.find(item => item === modality);
  return known ? $t(`aiModel.modalities.${known}`) : modality;
}
function capabilitySummary(model: Api.AI.RemoteModel) {
  const caps = model.suggested_capabilities;
  return `${caps.input_modalities.map(modalityLabel).join('、')} → ${caps.output_modalities.map(modalityLabel).join('、')}${caps.features.length ? `；${caps.features.map(featureLabel).join('、')}` : ''}`;
}
function modelRowKey(model: Api.AI.RemoteModel) {
  return model.id;
}
const candidateColumns: DataTableColumns<Api.AI.RemoteModel> = [
  { type: 'selection' },
  { title: '模型 ID', key: 'id' },
  {
    title: '类型',
    key: 'suggested_type',
    render: model => (model.metadata_source ? model.suggested_type : '需人工选择')
  },
  { title: '能力', key: 'suggested_capabilities', render: capabilitySummary },
  {
    title: '来源',
    key: 'metadata_source',
    render: model =>
      h(
        NTag,
        {
          size: 'small',
          type: model.metadata_source === 'openrouter' ? 'success' : model.metadata_source ? 'warning' : 'default'
        },
        {
          default: () => metadataSourceLabel(model.metadata_source)
        }
      )
  },
  {
    title: '上下文 / 最大输出',
    key: 'suggested_limits',
    render: model =>
      model.suggested_type === 'chat'
        ? `${model.suggested_limits?.context_window || '-'} / ${model.suggested_limits?.max_output_tokens || '-'}`
        : '-'
  }
];
function configureNextManualModel() {
  const model = manualQueue.value.shift();
  if (model)
    emit(
      'configure',
      model,
      manualQueue.value.map(item => item.id)
    );
}
function queueManualModels(models: Api.AI.RemoteModel[]) {
  manualQueue.value = models;
  configureNextManualModel();
}
defineExpose({ configureNextManualModel });
function invalidVisionConfig(input: string[], features: string[]) {
  return features.includes('vision') && !input.includes('image');
}
function invalidStructuredOutputConfig(features: string[], strategies: string[]) {
  return features.includes('structured_output') !== strategies.length > 0;
}
watch(
  [show, () => props.providerId, discoveryRetry],
  async ([visible, providerId]) => {
    const requestId = ++discoveryRequest;
    if (!visible || !providerId) return;
    remoteModels.value = [];
    manualQueue.value = [];
    selectedRemote.value = [];
    advancedOverride.value = false;
    remoteKeyword.value = '';
    discoveryError.value = '';
    if (props.initialModelId) remoteKeyword.value = props.initialModelId;
    discoveryLoading.value = true;
    try {
      const models = await loadDiscoveredModels(providerId);
      if (requestId === discoveryRequest) {
        remoteModels.value = models;
        if (props.configureModelIds?.length) {
          const queued = props.configureModelIds
            .map(id => models.find(model => model.id === id))
            .filter((model): model is Api.AI.RemoteModel => Boolean(model));
          queueManualModels(queued);
        }
      }
    } catch (cause) {
      if (requestId === discoveryRequest) {
        discoveryError.value = cause instanceof Error ? cause.message : '模型发现未完成';
      }
    } finally {
      if (requestId === discoveryRequest) discoveryLoading.value = false;
    }
  },
  { immediate: true }
);
function deploymentCode(id: string) {
  const normalized = id
    .toLowerCase()
    .replace(/[^a-z0-9_-]+/g, '-')
    .replace(/^-+|-+$/g, '');
  return (normalized || 'model').slice(0, 64);
}
async function importSelected() {
  const selected = new Set(selectedRemote.value.map(String));
  const models = remoteModels.value.filter(x => selected.has(x.id));
  if (!models.length) return;
  const missing = models.filter(x => !x.metadata_source);
  const known = models.filter(x => x.metadata_source);
  selectedRemote.value = selectedRemote.value.filter(id => !models.some(model => model.id === String(id)));
  if (!known.length) {
    queueManualModels(missing);
    return;
  }
  const items = known.map(x => {
    const modelType = advancedOverride.value ? importType.value : x.suggested_type;
    const capabilities = advancedOverride.value
      ? {
          input_modalities: importInputModalities.value,
          output_modalities: importOutputModalities.value,
          features: importFeatures.value,
          structured_output_strategies: importStructuredOutputStrategies.value
        }
      : x.suggested_capabilities;
    const limits = advancedOverride.value
      ? {
          ...x.suggested_limits,
          context_window: importContextWindow.value || 0,
          max_output_tokens: importMaxOutputTokens.value || 0
        }
      : x.suggested_limits;
    return {
      provider_id: props.providerId,
      code: deploymentCode(x.id),
      remote_model_id: x.id,
      display_name: x.display_name || x.id,
      model_type: modelType,
      capabilities,
      limits,
      status: 'enabled',
      config: {
        metadata_source: advancedOverride.value ? 'manual' : x.metadata_source
      }
    };
  });
  if (
    items.some(
      x =>
        !x.model_type ||
        !resolveModelContextBudget(x.model_type, x.limits.context_window || null, x.limits.max_output_tokens || null)
          .valid
    )
  ) {
    window.$message?.warning('所选模型缺少可用类型或上下文限制，请在高级覆盖中填写');
    return;
  }
  if (
    items.some(
      x =>
        invalidVisionConfig(x.capabilities.input_modalities, x.capabilities.features) ||
        invalidStructuredOutputConfig(x.capabilities.features, x.capabilities.structured_output_strategies || [])
    )
  ) {
    window.$message?.warning('模型能力与模态或结构化输出策略不匹配');
    return;
  }
  importing.value = true;
  try {
    const { error } = await importAIDeployments(items);
    if (!error) {
      show.value = false;
      emit('imported');
      if (missing.length) queueManualModels(missing);
    }
  } finally {
    importing.value = false;
  }
}
</script>

<template>
  <NModal v-model:show="show" preset="card" title="发现并导入模型" class="w-900px max-w-90vw">
    <NAlert v-if="discoveryError" type="error" :bordered="false" class="mb-12px" title="模型发现失败">
      <div class="flex-col gap-8px">
        <span class="text-12px">{{ discoveryError }}</span>
        <NButton size="tiny" class="self-start" :loading="discoveryLoading" @click="discoveryRetry += 1">重试</NButton>
      </div>
    </NAlert>
    <div v-else-if="!discoveryLoading && remoteModels.length === 0" class="mb-12px text-12px text-gray-500">
      供应商返回了空模型列表。请确认该 Endpoint 提供 /models 接口，或改用手动添加模型。
    </div>
    <NInput v-model:value="remoteKeyword" class="mb-12px" :disabled="discoveryLoading" placeholder="搜索模型 ID" />
    <NCheckboxGroup v-model:value="capabilityFilters" class="mb-12px">
      <NSpace>
        <NCheckbox value="vision" label="视觉" />
        <NCheckbox value="tool_calling" :label="featureLabel('tool_calling')" />
        <NCheckbox value="reasoning" :label="featureLabel('reasoning')" />
        <NCheckbox value="structured_output" :label="featureLabel('structured_output')" />
        <NCheckbox value="embeddings" :label="featureLabel('embeddings')" />
      </NSpace>
    </NCheckboxGroup>
    <NDataTable
      v-model:checked-row-keys="selectedRemote"
      :loading="discoveryLoading"
      :scroll-x="1000"
      max-height="min(430px, 50vh)"
      virtual-scroll
      :row-key="modelRowKey"
      :columns="candidateColumns"
      :data="importCandidates"
    />
    <NCollapse class="mt-12px">
      <NCollapseItem title="高级覆盖" name="override">
        <NCheckbox v-model:checked="advancedOverride">对本次所选模型使用以下人工设置</NCheckbox>
        <div v-if="advancedOverride" class="mt-12px">
          <AppSelect
            v-model:value="importType"
            class="w-180px mb-12px"
            :options="MODEL_TYPES.map(x => ({ label: x, value: x }))"
          />
          <div class="mb-8px">{{ $t('aiModel.inputModalities') }}</div>
          <NCheckboxGroup v-model:value="importInputModalities" class="mb-12px">
            <NSpace><NCheckbox v-for="x in MODEL_MODALITIES" :key="x" :value="x" :label="modalityLabel(x)" /></NSpace>
          </NCheckboxGroup>
          <div class="mb-8px">{{ $t('aiModel.outputModalities') }}</div>
          <NCheckboxGroup v-model:value="importOutputModalities" class="mb-12px">
            <NSpace><NCheckbox v-for="x in MODEL_MODALITIES" :key="x" :value="x" :label="modalityLabel(x)" /></NSpace>
          </NCheckboxGroup>
          <div class="mb-8px">{{ $t('aiModel.capabilities') }}</div>
          <NCheckboxGroup v-model:value="importFeatures" class="mb-12px">
            <NSpace><NCheckbox v-for="x in MODEL_FEATURES" :key="x" :value="x" :label="featureLabel(x)" /></NSpace>
          </NCheckboxGroup>
          <AppSelect
            v-if="importFeatures.includes('structured_output')"
            v-model:value="importStructuredOutputStrategies"
            multiple
            class="mb-12px"
            :options="
              STRUCTURED_OUTPUT_STRATEGIES.map(x => ({
                label: strategyLabel(x),
                value: x
              }))
            "
          />
          <NSpace v-if="importType === 'chat'" align="start">
            <NFormItem
              :label="$t('aiModel.contextWindow')"
              required
              :validation-status="importContextBudget.contextWindowError ? 'error' : undefined"
              :feedback="contextBudgetError(importContextBudget.contextWindowError)"
            >
              <NInputNumber v-model:value="importContextWindow" :min="1" :precision="0" />
            </NFormItem>
            <NFormItem
              :label="$t('aiModel.maxOutputTokens')"
              required
              :validation-status="importContextBudget.maxOutputTokensError ? 'error' : undefined"
              :feedback="contextBudgetError(importContextBudget.maxOutputTokensError)"
            >
              <NInputNumber v-model:value="importMaxOutputTokens" :min="1" :precision="0" />
            </NFormItem>
          </NSpace>
        </div>
      </NCollapseItem>
    </NCollapse>
    <template #footer>
      <NSpace justify="end">
        <NText v-if="importCandidates.some(model => !model.metadata_source)" depth="3">
          目录未收录的模型需手动配置后保存；取消可跳过。
        </NText>
        <NButton @click="show = false">取消</NButton>
        <NButton
          v-if="canImport"
          type="primary"
          :loading="importing"
          :disabled="discoveryLoading || importing || selectedRemote.length === 0"
          @click="importSelected"
        >
          导入所选
        </NButton>
      </NSpace>
    </template>
  </NModal>
</template>
