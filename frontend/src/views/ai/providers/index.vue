<script setup lang="tsx">
import { computed, h, onMounted, reactive, ref } from 'vue';
import type { Component } from 'vue';
import { useRouter } from 'vue-router';
import type { DataTableColumns, FormInst } from 'naive-ui';
import { NButton, NPopconfirm, NSpace } from 'naive-ui';
import StatusTag from '@/components/common/status-tag.vue';
import { renderStatusTag, statusKindOf } from '@/hooks/common/status-tag';
import { useIdempotentAction } from '@/utils/idempotency';
import { $t } from '@/locales';
import { useRevisionForm } from '@/hooks/common/useRevisionForm';
import { providerConfig, protocolOptions, selectedTypes } from '../models/protocols';
import { AI_ACTIONS } from '@/constants/ai';
import {
  createAIProvider,
  deleteAIProvider,
  fetchAIProviders,
  fetchProviderTypes,
  updateAIProvider,
  updateAIProviderStatus
} from '@/service/api';
import { useAuthStore } from '@/store/modules/auth';
import DiscoveryImportDialog from '../models/DiscoveryImportDialog.vue';

defineOptions({ name: 'AIProviders' });
const auth = useAuthStore();
const { execute: deleteOnce, isSubmitting: deleting } = useIdempotentAction(AI_ACTIONS.providerDelete);
const router = useRouter();
const loading = ref(false);
const saving = ref(false);
const rows = ref<Api.AI.Provider[]>([]);
const total = ref(0);
const query = reactive({ page: 1, page_size: 20, keyword: '', status: '' });
const visible = ref(false);
const editing = ref<Api.AI.Provider | null>(null);
const formRef = ref<FormInst | null>(null);
const protocols = ref<Api.AI.ProviderType[]>([]);
const { loadRevision, expectedRevision } = useRevisionForm<Api.AI.Provider>();
const form = reactive({
  code: '',
  name: '',
  protocols: ['openai'],
  base_url: '',
  credential: '',
  status: 'enabled' as Api.AI.Status
});
const endpointPlaceholder = computed(() => {
  if (form.protocols.length !== 1) return 'https://api.example.com/v1';
  switch (form.protocols[0]) {
    case 'openrouter_image':
      return 'https://openrouter.ai/api/v1（留空使用官方地址）';
    case 'openai_compatible':
      return 'https://api.example.com/v1';
    case 'anthropic':
      return 'https://api.anthropic.com/v1（留空使用官方地址）';
    default:
      return 'https://api.openai.com/v1（留空使用官方地址）';
  }
});
const endpointHint = computed(() =>
  form.protocols.length > 1
    ? $t('aiModel.sharedEndpoint')
    : form.protocols.includes('openai_compatible')
      ? '填写带版本段的完整地址：通用 /v1，火山方舟 /api/v3。仅填域名会自动补 /v1。'
      : '填写带版本段的完整地址（如 /v1）。留空使用官方默认地址；仅填域名会自动补 /v1。'
);
const discoveryProvider = ref<Api.AI.Provider | null>(null);
const discoveryTypes = computed(() => selectedTypes(protocols.value, discoveryProvider.value?.protocols));
const discoveryVisible = ref(false);
const can = (p: string) => auth.userInfo.buttons.includes(p) || auth.userInfo.buttons.includes('*');
async function load() {
  loading.value = true;
  try {
    const { data } = await fetchAIProviders(query);
    if (data) {
      rows.value = data.items;
      total.value = data.total;
    }
  } finally {
    loading.value = false;
  }
}
function edit(row?: Api.AI.Provider) {
  editing.value = row || null;
  loadRevision(row);
  Object.assign(
    form,
    row
      ? {
          code: row.code,
          name: row.name,
          protocols: [...row.protocols],
          base_url: row.base_url,
          credential: '',
          status: row.status
        }
      : {
          code: '',
          name: '',
          protocols: ['openai'],
          base_url: '',
          credential: '',
          status: 'enabled'
        }
  );
  visible.value = true;
}
async function save() {
  await formRef.value?.validate();
  saving.value = true;
  try {
    const config = providerConfig(selectedTypes(protocols.value, form.protocols), editing.value?.config_json ?? {});
    const r = editing.value
      ? await updateAIProvider({
          id: editing.value.id,
          revision: expectedRevision.value,
          protocols: form.protocols,
          name: form.name,
          base_url: form.base_url,
          credential: form.credential,
          config
        })
      : await createAIProvider({ ...form, config });
    if (!r.error) {
      visible.value = false;
      window.$message?.success('保存成功');
      await load();
    }
  } finally {
    saving.value = false;
  }
}
async function toggle(row: Api.AI.Provider) {
  const status = row.status === 'enabled' ? 'disabled' : 'enabled';
  if (!(await updateAIProviderStatus(row.id, status)).error) await load();
}
async function removeProvider(row: Api.AI.Provider) {
  if (deleting.value) return;
  const { error } = await deleteOnce({ id: row.id }, key => deleteAIProvider(row.id, key));
  if (error) return;
  if (query.page > 1 && rows.value.length === 1) query.page -= 1;
  await load();
}
function discover(row: Api.AI.Provider) {
  discoveryProvider.value = row;
  discoveryVisible.value = true;
}
async function configureDiscoveredModel(model: Api.AI.RemoteModel, queuedModelIds: string[], protocol: string) {
  await router.push({
    name: 'ai_models',
    query: {
      discovery_provider: discoveryProvider.value?.id,
      discovery_protocol: protocol,
      configure_model: [model.id, ...queuedModelIds]
    }
  });
}
const columns = computed<DataTableColumns<Api.AI.Provider>>(() => [
  { title: '代码', key: 'code', minWidth: 130 },
  { title: '名称', key: 'name', minWidth: 140 },
  {
    title: $t('aiModel.protocols'),
    key: 'protocols',
    minWidth: 190,
    render: row =>
      h(
        NSpace,
        { size: 4 },
        {
          default: () =>
            row.protocols.map(protocol => h(StatusTag as Component, { kind: 'neutral', label: protocol, key: protocol }))
        }
      )
  },
  {
    title: 'Endpoint',
    key: 'base_url',
    minWidth: 220,
    ellipsis: { tooltip: true }
  },
  {
    title: '凭证',
    key: 'credential_configured',
    width: 110,
    render: renderStatusTag(
      r => statusKindOf('credential', r.credential_configured ? 'configured' : 'unconfigured'),
      r => (r.credential_configured ? '已配置' : '未配置')
    )
  },
  {
    title: '状态',
    key: 'status',
    width: 90,
    render: renderStatusTag(
      r => statusKindOf('activation', r.status),
      r => (r.status === 'enabled' ? '启用' : '停用')
    )
  },
  {
    title: '操作',
    key: 'actions',
    width: 340,
    render: r =>
      h(NSpace, null, {
        default: () =>
          [
            can(AI_ACTIONS.providerUpdate)
              ? h(NButton, { size: 'small', onClick: () => edit(r) }, { default: () => '编辑' })
              : null,
            can(AI_ACTIONS.providerDiscover)
              ? h(
                  NButton,
                  {
                    size: 'small',
                    disabled:
                      r.status !== 'enabled' ||
                      !selectedTypes(protocols.value, r.protocols).some(type => type.model_discovery),
                    onClick: () => discover(r)
                  },
                  { default: () => '获取模型' }
                )
              : null,
            r.status === 'disabled' && can(AI_ACTIONS.providerDelete)
              ? h(
                  NPopconfirm,
                  { onPositiveClick: () => removeProvider(r) },
                  {
                    trigger: () =>
                      h(
                        NButton,
                        { size: 'small', type: 'error', disabled: deleting.value },
                        { default: () => $t('common.delete') }
                      ),
                    default: () => $t('aiModel.deleteProviderConfirm', { name: r.name })
                  }
                )
              : null,
            can(AI_ACTIONS.providerStatus)
              ? h(
                  NButton,
                  {
                    size: 'small',
                    type: r.status === 'enabled' ? 'warning' : 'success',
                    onClick: () => toggle(r)
                  },
                  { default: () => (r.status === 'enabled' ? '停用' : '启用') }
                )
              : null
          ].filter(Boolean)
      })
  }
]);
onMounted(async () => {
  const { data } = await fetchProviderTypes();
  protocols.value = data || [];
  await load();
});
</script>

<template>
  <div class="flex-col-stretch gap-16px">
    <NCard title="模型供应商" :bordered="false">
      <NSpace>
        <NInput v-model:value="query.keyword" placeholder="搜索代码或名称" clearable @keyup.enter="load" />
        <NButton @click="load">查询</NButton>
        <NButton v-if="can(AI_ACTIONS.providerCreate)" type="primary" @click="edit()">新增供应商</NButton>
      </NSpace>
    </NCard>
    <NCard :bordered="false">
      <NDataTable :columns="columns" :data="rows" :loading="loading" :scroll-x="1100" />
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
      :title="editing ? '编辑供应商' : '新增供应商'"
      class="w-600px max-w-90vw"
    >
      <NForm ref="formRef" :model="form" label-placement="left" label-width="100">
        <NFormItem label="代码" path="code" :rule="{ required: true, message: '请输入代码' }">
          <NInput v-model:value="form.code" :disabled="Boolean(editing)" />
        </NFormItem>
        <NFormItem label="名称"><NInput v-model:value="form.name" /></NFormItem>
        <NFormItem
          :label="$t('aiModel.protocols')"
          path="protocols"
          :rule="{ type: 'array', required: true, min: 1, message: $t('aiModel.selectProtocols') }"
        >
          <AppSelect v-model:value="form.protocols" multiple :options="protocolOptions(protocols)" />
        </NFormItem>
        <NFormItem label="Endpoint">
          <div class="w-full">
            <NInput v-model:value="form.base_url" :placeholder="endpointPlaceholder" />
            <div v-if="!form.base_url" class="mt-4px text-12px text-gray-500">{{ endpointHint }}</div>
          </div>
        </NFormItem>
        <NFormItem
          label="凭证"
          path="credential"
          :rule="editing ? undefined : { required: true, message: '请输入供应商凭证' }"
        >
          <NInput
            v-model:value="form.credential"
            type="password"
            show-password-on="click"
            :placeholder="editing ? '留空表示保留现有凭证' : '请输入 API Key'"
          />
        </NFormItem>
      </NForm>
      <template #footer>
        <NSpace justify="end">
          <NButton @click="visible = false">取消</NButton>
          <NButton
            type="primary"
            :loading="saving"
            :disabled="!form.protocols.length || !protocols.length"
            @click="save"
          >
            保存
          </NButton>
        </NSpace>
      </template>
    </NModal>
    <DiscoveryImportDialog
      v-model:show="discoveryVisible"
      :provider-id="discoveryProvider?.id || ''"
      :provider-types="discoveryTypes"
      :can-import="can(AI_ACTIONS.deploymentImport)"
      @configure="configureDiscoveredModel"
    />
  </div>
</template>
