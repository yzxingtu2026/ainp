<script setup lang="tsx">
import { computed, h, onMounted, reactive, ref, watch } from 'vue';
import type { Component } from 'vue';
import { useRoute } from 'vue-router';
import type { DataTableColumns } from 'naive-ui';
import { NButton, NSpace, NTag } from 'naive-ui';
import StatusTag from '@/components/common/status-tag.vue';
import { renderStatusTag, statusKindOf } from '@/hooks/common/status-tag';
import { $t } from '@/locales';
import { useRevisionForm } from '@/hooks/common/useRevisionForm';
import { useTableActions } from '@/hooks/common/table-actions';
import { audioCapabilities, executionTypes, preferredProtocol, protocolOptions, selectedTypes } from './protocols';
import {
  AI_ACTIONS,
  MODEL_FEATURES,
  MODEL_MODALITIES,
  MODEL_TYPES,
  STRUCTURED_OUTPUT_STRATEGIES
} from '@/constants/ai';
import {
  createAIDeployment,
  deleteAIAlias,
  deleteAIDeployment,
  fetchAIAliases,
  fetchAIDeployments,
  fetchAIProviders,
  fetchProviderTypes,
  updateAIDeployment,
  updateAIDeploymentStatus,
  upsertAIAlias
} from '@/service/api';
import { useAuthStore } from '@/store/modules/auth';
import DiscoveryImportDialog from './DiscoveryImportDialog.vue';
import { resolveModelContextBudget, type ContextBudgetFieldError } from './model-context-budget';
defineOptions({ name: 'AIModels' });
const auth = useAuthStore();
const route = useRoute();
const rows = ref<Api.AI.Deployment[]>([]);
const aliases = ref<Api.AI.Alias[]>([]);
const providers = ref<Api.AI.Provider[]>([]);
const types = ref<Api.AI.ProviderType[]>([]);
const { loadRevision, expectedRevision } = useRevisionForm<Api.AI.Deployment>();
function providerTypes(id: string | null) {
  return selectedTypes(types.value, providers.value.find(p => p.id === id)?.protocols);
}
const loading = ref(false);
const query = reactive({ page: 1, page_size: 20, keyword: '', status: '' });
const total = ref(0);
const visible = ref(false);
const editing = ref<Api.AI.Deployment | null>(null);
const aliasVisible = ref(false);
const aliasDeployment = ref<Api.AI.Deployment | null>(null);
const aliasCode = ref('');
const form = reactive({
  provider_id: null as string | null,
  protocol: null as string | null,
  code: '',
  remote_model_id: '',
  display_name: '',
  model_type: 'chat',
  input_modalities: ['text'] as string[],
  output_modalities: ['text'] as string[],
  features: [] as string[],
  structured_output_strategies: [] as string[],
  context_window: null as number | null,
  max_output_tokens: null as number | null,
  max_input_images: null as number | null,
  image_parameters_json: '',
  image_profile: ''
});
function changeModelType(kind: string | number | (string | number)[] | null) {
  if (typeof kind !== 'string') return;
  const previous = audioCapabilities(form.model_type);
  form.model_type = kind;
  const caps = audioCapabilities(kind);
  if (caps) Object.assign(form, caps);
  else if (previous)
    Object.assign(form, {
      input_modalities: ['text'],
      output_modalities: ['text'],
      features: [],
      structured_output_strategies: []
    });
}
const executionProtocols = computed(() => executionTypes(providerTypes(form.provider_id), form.model_type));
watch(
  [() => form.provider_id, () => form.model_type],
  () => {
    form.protocol = preferredProtocol(executionProtocols.value);
  },
  { flush: 'sync' }
);
const isOpenRouterImage = computed(() => form.model_type === 'image' && form.protocol === 'openrouter_image');
const can = (p: string) => auth.userInfo.buttons.includes(p) || auth.userInfo.buttons.includes('*');
const discoveryVisible = ref(false);
const discoveryProvider = ref<string | null>(null);
const discoveryTypes = computed(() => providerTypes(discoveryProvider.value));
const configureModelIDs = ref<string[]>([]);
const initialProtocol = ref('');
const discoveryDialog = ref<InstanceType<typeof DiscoveryImportDialog> | null>(null);
const configuringDiscoveredModel = ref(false);
const formContextBudget = computed(() =>
  resolveModelContextBudget(form.model_type, form.context_window, form.max_output_tokens)
);
function contextBudgetError(error?: ContextBudgetFieldError) {
  return error ? $t(`aiModel.contextBudgetErrors.${error}`) : undefined;
}
watch(
  () => form.features.includes('structured_output'),
  enabled => {
    if (!enabled) form.structured_output_strategies = [];
  }
);
function metadataSourceLabel(source: string) {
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
function invalidVisionConfig(input: string[], features: string[]) {
  return features.includes('vision') && !input.includes('image');
}
function invalidStructuredOutputConfig(features: string[], strategies: string[]) {
  return features.includes('structured_output') !== strategies.length > 0;
}
async function loadProviders() {
  const list: Api.AI.Provider[] = [];
  for (let page = 1; ; page += 1) {
    const { data } = await fetchAIProviders({ page, page_size: 100 });
    if (!data?.items?.length) break;
    list.push(...data.items);
    if (!data.total || list.length >= data.total) break;
  }
  return list;
}
async function load() {
  loading.value = true;
  try {
    const [d, a, p, t] = await Promise.all([
      fetchAIDeployments(query),
      fetchAIAliases(),
      loadProviders(),
      fetchProviderTypes()
    ]);
    if (d.data) {
      rows.value = d.data.items;
      total.value = d.data.total;
    }
    aliases.value = a.data || [];
    providers.value = p;
    types.value = t.data || [];
  } finally {
    loading.value = false;
  }
}
function openEditor(row?: Api.AI.Deployment) {
  editing.value = row || null;
  loadRevision(row);
  Object.assign(
    form,
    row
      ? {
          provider_id: row.provider_id,
          code: row.code,
          remote_model_id: row.remote_model_id,
          display_name: row.display_name,
          model_type: row.model_type,
          input_modalities: [...(row.capabilities_json.input_modalities || [])],
          output_modalities: [...(row.capabilities_json.output_modalities || [])],
          features: [...(row.capabilities_json.features || [])],
          structured_output_strategies: [...(row.capabilities_json.structured_output_strategies || [])],
          context_window: row.limits_json.context_window || null,
          max_output_tokens: row.limits_json.max_output_tokens || null,
          max_input_images: row.limits_json.max_input_images || null,
          image_parameters_json: JSON.stringify(row.limits_json.image_parameters || {}, null, 2),
          image_profile: typeof row.config_json?.image_profile === 'string' ? row.config_json.image_profile : ''
        }
      : {
          provider_id: null,
          code: '',
          remote_model_id: '',
          display_name: '',
          model_type: 'chat',
          input_modalities: ['text'],
          output_modalities: ['text'],
          features: [],
          structured_output_strategies: [],
          context_window: null,
          max_output_tokens: null,
          max_input_images: null,
          image_parameters_json: '',
          image_profile: ''
        }
  );
  form.protocol = row?.protocol ?? preferredProtocol(executionProtocols.value);
  visible.value = true;
}
function configureDiscoveredModel(model: Api.AI.RemoteModel, _queued: string[], protocol: string) {
  configuringDiscoveredModel.value = true;
  editing.value = null;
  Object.assign(form, {
    provider_id: discoveryProvider.value,
    code:
      model.id
        .toLowerCase()
        .replace(/[^a-z0-9_-]+/g, '-')
        .replace(/^-+|-+$/g, '')
        .replace(/^[^a-z]+/, '')
        .slice(0, 64) || 'model',
    remote_model_id: model.id,
    display_name: model.display_name || model.id,
    model_type: model.suggested_type || 'chat',
    input_modalities: [...(model.suggested_capabilities.input_modalities || ['text'])],
    output_modalities: [...(model.suggested_capabilities.output_modalities || ['text'])],
    features: [...(model.suggested_capabilities.features || [])],
    structured_output_strategies: [...(model.suggested_capabilities.structured_output_strategies || [])],
    context_window: model.suggested_limits.context_window || null,
    max_output_tokens: model.suggested_limits.max_output_tokens || null,
    max_input_images: model.suggested_limits.max_input_images || null,
    image_parameters_json: JSON.stringify(model.suggested_limits.image_parameters || {}, null, 2),
    image_profile: ''
  });
  form.protocol = preferredProtocol(executionProtocols.value, protocol);
  discoveryVisible.value = false;
  visible.value = true;
}
watch(visible, (opened, wasOpened) => {
  if (!opened && wasOpened && configuringDiscoveredModel.value) {
    configuringDiscoveredModel.value = false;
    discoveryDialog.value?.configureNextManualModel();
  }
});
async function save() {
  if (!/^[a-z][a-z0-9_-]{1,63}$/.test(form.code)) {
    window.$message?.warning($t('aiModel.codeInvalid'));
    return;
  }
  if (!form.protocol || !executionProtocols.value.some(type => type.protocol === form.protocol)) {
    window.$message?.warning($t('aiModel.selectDeploymentProtocol'));
    return;
  }
  let imageParameters: Record<string, Api.AI.ImageParameter> | undefined;
  if (isOpenRouterImage.value) {
    try {
      const parsed: unknown = JSON.parse(form.image_parameters_json);
      if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed) || !Object.keys(parsed).length)
        throw new Error('empty');
      imageParameters = parsed as Record<string, Api.AI.ImageParameter>;
    } catch {
      window.$message?.warning('请填写 OpenRouter 图像参数能力 JSON（可从模型目录复制）');
      return;
    }
  }
  if (!formContextBudget.value.valid) {
    window.$message?.warning($t('aiModel.contextBudgetInvalid'));
    return;
  }
  if (invalidVisionConfig(form.input_modalities, form.features)) {
    window.$message?.warning($t('aiModel.visionNeedsImage'));
    return;
  }
  if (invalidStructuredOutputConfig(form.features, form.structured_output_strategies)) {
    window.$message?.warning('结构化输出能力与策略必须同时配置');
    return;
  }
  const common = {
    protocol: form.protocol,
    display_name: form.display_name,
    model_type: form.model_type,
    capabilities: {
      input_modalities: form.input_modalities,
      output_modalities: form.output_modalities,
      features: form.features,
      structured_output_strategies: form.structured_output_strategies
    },
    limits: {
      ...editing.value?.limits_json,
      context_window: form.context_window || 0,
      max_output_tokens: form.max_output_tokens || 0,
      ...(isOpenRouterImage.value
        ? {
            max_input_images: form.max_input_images || 0,
            image_parameters: imageParameters
          }
        : {})
    },
    config: { ...editing.value?.config_json, metadata_source: 'manual', image_profile: form.image_profile || undefined }
  };
  const result = editing.value
    ? await updateAIDeployment({ id: editing.value.id, revision: expectedRevision.value, ...common })
    : await createAIDeployment({
        provider_id: form.provider_id ?? '',
        code: form.code,
        remote_model_id: form.remote_model_id,
        ...common,
        status: 'enabled'
      });
  if (!result.error) {
    visible.value = false;
    await load();
  }
}
async function toggle(r: Api.AI.Deployment) {
  await updateAIDeploymentStatus(r.id, r.status === 'enabled' ? 'disabled' : 'enabled');
  await load();
}
async function removeDeployment(r: Api.AI.Deployment) {
  const { error } = await deleteAIDeployment(r.id);
  if (!error) await load();
}
function openDiscovery() {
  initialProtocol.value = '';
  configureModelIDs.value = [];
  if (!discoveryProvider.value)
    discoveryProvider.value =
      providers.value.find(x => x.status === 'enabled' && providerTypes(x.id).some(type => type.model_discovery))?.id ||
      null;
  if (!discoveryProvider.value) {
    window.$message?.warning('请先选择可用的模型供应商');
    return;
  }
  discoveryVisible.value = true;
}
function openAlias(r: Api.AI.Deployment) {
  aliasDeployment.value = r;
  aliasCode.value = '';
  aliasVisible.value = true;
}
async function bindAlias() {
  const code = aliasCode.value.trim();
  if (!aliasDeployment.value || !code) return;
  if (!/^[a-zA-Z][a-zA-Z0-9._-]{0,63}$/.test(code)) {
    window.$message?.warning($t('aiModel.aliasCodeInvalid'));
    return;
  }
  const { error } = await upsertAIAlias(code, aliasDeployment.value.id);
  if (!error) {
    aliasVisible.value = false;
    await load();
  }
}
async function removeAlias(code: string) {
  const { error } = await deleteAIAlias(code);
  if (!error) await load();
}
const modelActions = useTableActions<Api.AI.Deployment>([
  {
    key: 'edit',
    i18nKey: 'common.edit',
    kind: 'primary',
    permission: AI_ACTIONS.deploymentUpdate,
    onClick: openEditor
  },
  {
    key: 'bindAlias',
    i18nKey: 'aiModel.bindAlias',
    kind: 'primary',
    permission: AI_ACTIONS.aliasUpsert,
    onClick: openAlias
  },
  {
    key: 'disable',
    i18nKey: 'aiModel.disabled',
    kind: 'danger',
    permission: AI_ACTIONS.deploymentStatus,
    visible: row => row.status === 'enabled',
    confirm: { i18nKey: 'common.confirmDisable', positiveText: $t('common.confirm') },
    onClick: toggle
  },
  {
    key: 'enable',
    i18nKey: 'aiModel.enabled',
    kind: 'primary',
    permission: AI_ACTIONS.deploymentStatus,
    visible: row => row.status !== 'enabled',
    onClick: toggle
  },
  {
    key: 'delete',
    i18nKey: 'common.delete',
    kind: 'danger',
    permission: AI_ACTIONS.deploymentDelete,
    confirm: { i18nKey: 'aiModel.deleteConfirm' },
    onClick: removeDeployment
  }
]);
const columns = computed<DataTableColumns<Api.AI.Deployment>>(() => [
  { title: '代码', key: 'code', minWidth: 120 },
  { title: '远端模型', key: 'remote_model_id', minWidth: 180 },
  { title: $t('aiModel.deploymentProtocol'), key: 'protocol', minWidth: 160 },
  { title: '类型', key: 'model_type', width: 110 },
  {
    title: '元数据来源',
    key: 'config_json',
    width: 120,
    render: r => metadataSourceLabel(r.config_json?.metadata_source || 'manual')
  },
  {
    title: '能力',
    key: 'capabilities_json',
    minWidth: 220,
    render: r =>
      h(
        NSpace,
        { size: 4 },
        {
          default: () =>
            (r.capabilities_json.features || []).map(x =>
              h(StatusTag as Component, { kind: 'neutral', label: featureLabel(x) })
            )
        }
      )
  },
  {
    title: $t('aiModel.alias'),
    key: 'aliases',
    minWidth: 180,
    render: r =>
      h(
        NSpace,
        { size: 4 },
        {
          default: () =>
            aliases.value
              .filter(a => a.deployment_id === r.id)
              .map(a =>
                h(
                  NTag,
                  {
                    closable: can(AI_ACTIONS.aliasDelete),
                    onClose: () => removeAlias(a.code)
                  },
                  { default: () => a.code }
                )
              )
        }
      )
  },
  {
    title: '状态',
    key: 'status',
    width: 100,
    render: renderStatusTag(
      r => statusKindOf('activation', r.status),
      r => $t(`aiModel.${r.status}`)
    )
  },
  ...(modelActions.isEmpty.value ? [] : [modelActions.column])
]);
onMounted(load);
watch(
  () => [route.query.discovery_provider, route.query.configure_model, route.query.discovery_protocol],
  ([provider, models, protocol]) => {
    if (typeof provider !== 'string') return;
    discoveryProvider.value = provider;
    initialProtocol.value = typeof protocol === 'string' ? protocol : '';
    discoveryVisible.value = true;
    configureModelIDs.value = Array.isArray(models)
      ? models.filter((model): model is string => typeof model === 'string')
      : typeof models === 'string'
        ? [models]
        : [];
  },
  { immediate: true }
);
</script>

<template>
  <div class="flex-col-stretch gap-16px">
    <NCard title="模型目录" :bordered="false">
      <NSpace>
        <NInput v-model:value="query.keyword" placeholder="搜索模型" @keyup.enter="load" />
        <NButton @click="load">查询</NButton>
        <AppSelect
          v-model:value="discoveryProvider"
          class="w-180px"
          placeholder="选择供应商"
          :options="providers.filter(x => x.status === 'enabled').map(x => ({ label: x.name, value: x.id }))"
        />
        <NButton v-if="can(AI_ACTIONS.deploymentImport) && can(AI_ACTIONS.providerDiscover)" @click="openDiscovery">
          远端发现
        </NButton>
        <NButton v-if="can(AI_ACTIONS.deploymentCreate)" type="primary" @click="openEditor()">手工新增</NButton>
      </NSpace>
    </NCard>
    <NCard :bordered="false">
      <NDataTable :columns="columns" :data="rows" :loading="loading" :scroll-x="1400" />
      <NPagination
        v-model:page="query.page"
        class="mt-16px justify-end"
        :item-count="total"
        :page-size="query.page_size"
        @update:page="load"
      />
    </NCard>
    <NModal
      v-model:show="visible"
      preset="card"
      :title="editing ? $t('aiModel.editTitle') : $t('aiModel.createTitle')"
      class="w-660px max-w-90vw"
    >
      <NAlert v-if="!editing" type="warning" class="mb-12px">手工模型必须明确确认类型、能力和限制。</NAlert>
      <NForm :model="form" label-placement="left" label-width="110">
        <NFormItem label="供应商">
          <AppSelect
            v-model:value="form.provider_id"
            :disabled="Boolean(editing)"
            :options="providers.filter(x => x.status === 'enabled').map(x => ({ label: x.name, value: x.id }))"
            placeholder="请选择供应商"
          />
        </NFormItem>
        <NFormItem label="代码">
          <NInput v-model:value="form.code" :disabled="Boolean(editing)" :placeholder="$t('aiModel.codePlaceholder')" />
        </NFormItem>
        <NFormItem label="远端模型 ID">
          <NInput v-model:value="form.remote_model_id" :disabled="Boolean(editing)" />
        </NFormItem>
        <NFormItem label="显示名称"><NInput v-model:value="form.display_name" /></NFormItem>
        <NFormItem label="模型类型">
          <AppSelect
            :value="form.model_type"
            :options="MODEL_TYPES.map(x => ({ label: x, value: x }))"
            @update:value="changeModelType"
          />
        </NFormItem>
        <NFormItem :label="$t('aiModel.deploymentProtocol')" required>
          <AppSelect
            v-model:value="form.protocol"
            :options="protocolOptions(executionProtocols)"
            :placeholder="
              form.provider_id && !executionProtocols.length ? $t('aiModel.noProtocol') : $t('aiModel.chooseProtocol')
            "
          />
        </NFormItem>
        <NFormItem :label="$t('aiModel.inputModalities')">
          <NCheckboxGroup v-model:value="form.input_modalities">
            <NSpace><NCheckbox v-for="x in MODEL_MODALITIES" :key="x" :value="x" :label="modalityLabel(x)" /></NSpace>
          </NCheckboxGroup>
        </NFormItem>
        <NFormItem :label="$t('aiModel.outputModalities')">
          <NCheckboxGroup v-model:value="form.output_modalities">
            <NSpace><NCheckbox v-for="x in MODEL_MODALITIES" :key="x" :value="x" :label="modalityLabel(x)" /></NSpace>
          </NCheckboxGroup>
        </NFormItem>
        <NFormItem label="能力">
          <NCheckboxGroup v-model:value="form.features">
            <NSpace><NCheckbox v-for="x in MODEL_FEATURES" :key="x" :value="x" :label="featureLabel(x)" /></NSpace>
          </NCheckboxGroup>
        </NFormItem>
        <NFormItem v-if="form.features.includes('structured_output')" label="输出策略">
          <AppSelect
            v-model:value="form.structured_output_strategies"
            multiple
            :options="
              STRUCTURED_OUTPUT_STRATEGIES.map(x => ({
                label: strategyLabel(x),
                value: x
              }))
            "
          />
        </NFormItem>
        <NAlert
          v-if="invalidVisionConfig(form.input_modalities, form.features)"
          type="warning"
          class="mb-12px"
          :title="$t('aiModel.visionNeedsImage')"
        />
        <NAlert v-if="form.model_type === 'chat'" type="info" class="mb-12px" :bordered="false">
          {{ $t('aiModel.tokenBudgetHelp') }}
        </NAlert>
        <NFormItem
          :label="$t('aiModel.contextWindow')"
          :required="form.model_type === 'chat'"
          :validation-status="formContextBudget.contextWindowError ? 'error' : undefined"
          :feedback="contextBudgetError(formContextBudget.contextWindowError)"
        >
          <NInputNumber v-model:value="form.context_window" :min="1" :precision="0" />
        </NFormItem>
        <NFormItem
          :label="$t('aiModel.maxOutputTokens')"
          :required="form.model_type === 'chat'"
          :validation-status="formContextBudget.maxOutputTokensError ? 'error' : undefined"
          :feedback="contextBudgetError(formContextBudget.maxOutputTokensError)"
        >
          <NInputNumber v-model:value="form.max_output_tokens" :min="1" :precision="0" />
        </NFormItem>
        <NFormItem v-if="form.model_type === 'chat'" :label="$t('aiModel.availableInputTokens')">
          <NText>{{ formContextBudget.availableInputTokens?.toLocaleString() ?? '-' }}</NText>
        </NFormItem>
        <NFormItem v-if="form.model_type === 'image'" label="参数契约">
          <div class="w-full">
            <AppSelect
              v-model:value="form.image_profile"
              :options="[
                { label: '按 Endpoint 自动识别', value: '' },
                { label: 'OpenAI 公共集', value: 'openai' },
                { label: '火山方舟 Ark', value: 'ark' },
                { label: '阿里云百炼', value: 'bailian' }
              ]"
            />
            <div class="mt-4px text-12px text-gray-500">
              中转站代理已知供应商时在此显式指定，避免发送对方不接受的参数；水印默认关闭。
            </div>
          </div>
        </NFormItem>
        <template v-if="isOpenRouterImage">
          <NAlert type="info" class="mb-12px" :bordered="false">
            填写图像目录的
            supported_parameters（resolution、aspect_ratio、n、input_references、output_format）。未知参数会被拒绝。
          </NAlert>
          <NFormItem label="参考图上限">
            <NInputNumber v-model:value="form.max_input_images" :min="0" :max="16" :precision="0" />
          </NFormItem>
          <NFormItem label="图像参数 JSON" required>
            <NInput
              v-model:value="form.image_parameters_json"
              type="textarea"
              :autosize="{ minRows: 5, maxRows: 12 }"
            />
          </NFormItem>
        </template>
      </NForm>
      <template #footer>
        <NSpace justify="end">
          <NButton @click="visible = false">取消</NButton>
          <NButton type="primary" :disabled="!formContextBudget.valid || !form.protocol" @click="save">保存</NButton>
        </NSpace>
      </template>
    </NModal>
    <DiscoveryImportDialog
      ref="discoveryDialog"
      v-model:show="discoveryVisible"
      :provider-id="discoveryProvider || ''"
      :provider-types="discoveryTypes"
      :initial-protocol="initialProtocol"
      :initial-model-id="configureModelIDs[0] || ''"
      :configure-model-ids="configureModelIDs"
      :can-import="can(AI_ACTIONS.deploymentImport)"
      @imported="load"
      @configure="configureDiscoveredModel"
    />
    <NModal v-model:show="aliasVisible" preset="card" :title="$t('aiModel.bindAlias')" class="w-460px max-w-90vw">
      <NInput v-model:value="aliasCode" maxlength="64" :placeholder="$t('aiModel.aliasCodePlaceholder')" @keyup.enter="bindAlias" />
      <template #footer>
        <NButton type="primary" :disabled="!aliasCode.trim()" @click="bindAlias">绑定</NButton>
      </template>
    </NModal>
  </div>
</template>
