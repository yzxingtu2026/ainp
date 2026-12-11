<script setup lang="ts">
import { onMounted, ref } from 'vue';
import { workflows } from '@/service/api/workflows';
import type { Connector } from '@/service/api/workflows';
import { $t } from '@/locales';
import { useAuth } from '@/hooks/business/auth';

const { hasAuth } = useAuth();
const rows = ref<Connector[]>([]);
const total = ref(0);
const page = ref(1);
const drawer = ref(false);
const busy = ref(false);
const blank = (): Omit<Connector, 'snapshot_version'> => ({
  code: '',
  name: '',
  kind: 'mcp',
  endpoint: '',
  credential_name: '',
  spec_url: '',
  enabled: true,
  revision: 0
});
const form = ref(blank());
const spec = ref('');
let generation = 0;
async function list(number: number) {
  const current = ++generation;
  const { data } = await workflows.connectors(number);
  if (!data || current !== generation) return;
  rows.value = data.items;
  total.value = data.total;
  page.value = number;
}
function edit(row?: Connector) {
  const { snapshot_version: _, ...fields } = row ?? { ...blank(), snapshot_version: 0 };
  form.value = fields;
  spec.value = '';
  drawer.value = true;
}
async function upload(event: Event) {
  const file = (event.target as HTMLInputElement).files?.[0];
  spec.value = '';
  if (!file) return;
  if (file.size > 1048576) {
    window.$message?.error($t('workflow.specTooLarge'));
    return;
  }
  spec.value = await file.text();
  form.value.spec_url = '';
}
async function save() {
  if (busy.value) return;
  busy.value = true;
  try {
    const config = { ...form.value };
    if (config.kind === 'mcp') config.spec_url = '';
    const { data } = await workflows.saveConnector({
      ...config,
      spec: config.kind === 'openapi' && !config.spec_url ? spec.value : ''
    });
    if (data) {
      drawer.value = false;
      await list(page.value);
    }
  } finally {
    busy.value = false;
  }
}
async function refresh(row: Connector) {
  if (busy.value) return;
  busy.value = true;
  try {
    if ((await workflows.refreshConnector(row.code, row.revision)).data) await list(page.value);
  } finally {
    busy.value = false;
  }
}
onMounted(() => list(1));
</script>

<template>
  <NSpace vertical>
    <NButton v-if="hasAuth('workflow.connector_save')" @click="edit()">{{ $t('common.add') }}</NButton>
    <NTable>
      <thead>
        <tr>
          <th>{{ $t('workflow.name') }}</th>
          <th>{{ $t('workflow.connectorKind') }}</th>
          <th>{{ $t('workflow.snapshotVersion') }}</th>
          <th>{{ $t('workflow.enabled') }}</th>
          <th>{{ $t('common.action') }}</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="row in rows" :key="row.code">
          <td>
            {{ row.name }}
            <br />
            <small>{{ row.code }}</small>
          </td>
          <td>{{ row.kind }}</td>
          <td>{{ row.snapshot_version }}</td>
          <td><NSwitch :value="row.enabled" disabled /></td>
          <td>
            <NSpace>
              <NButton v-if="hasAuth('workflow.connector_save')" size="small" @click="edit(row)">
                {{ $t('common.edit') }}
              </NButton>
              <NButton v-if="hasAuth('workflow.connector_refresh')" size="small" :disabled="busy" @click="refresh(row)">
                {{ $t('workflow.refresh') }}
              </NButton>
            </NSpace>
          </td>
        </tr>
      </tbody>
    </NTable>
    <NPagination v-if="total > 20" :page="page" :item-count="total" :page-size="20" @update:page="list" />
  </NSpace>
  <NDrawer v-model:show="drawer" :width="440">
    <NDrawerContent closable :title="$t('workflow.connectors')">
      <NForm @submit.prevent="save">
        <NFormItem :label="$t('workflow.connectorCode')" required>
          <NInput v-model:value="form.code" :disabled="Boolean(form.revision)" />
        </NFormItem>
        <NFormItem :label="$t('workflow.name')" required><NInput v-model:value="form.name" /></NFormItem>
        <NFormItem :label="$t('workflow.connectorKind')">
          <NRadioGroup v-model:value="form.kind">
            <NRadioButton value="mcp">MCP (Streamable HTTP)</NRadioButton>
            <NRadioButton value="openapi">OpenAPI</NRadioButton>
          </NRadioGroup>
        </NFormItem>
        <NFormItem :label="$t('workflow.endpoint')" required><NInput v-model:value="form.endpoint" /></NFormItem>
        <template v-if="form.kind === 'openapi'">
          <NFormItem :label="$t('workflow.specURL')"><NInput v-model:value="form.spec_url" /></NFormItem>
          <NFormItem :label="$t('workflow.uploadSpec')">
            <input type="file" accept=".json,.yaml,.yml" @change="upload" />
          </NFormItem>
        </template>
        <NFormItem :label="$t('workflow.credentialName')"><NInput v-model:value="form.credential_name" /></NFormItem>
        <NFormItem :label="$t('workflow.enabled')"><NSwitch v-model:value="form.enabled" /></NFormItem>
        <NButton
          attr-type="submit"
          type="primary"
          :loading="busy"
          :disabled="!form.code || !form.name || !form.endpoint"
        >
          {{ $t('common.confirm') }}
        </NButton>
      </NForm>
    </NDrawerContent>
  </NDrawer>
</template>
