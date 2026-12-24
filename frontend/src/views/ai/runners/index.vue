<script setup lang="ts">
import { computed, onMounted, onScopeDispose, ref, watch } from 'vue';
import type { DataTableColumns } from 'naive-ui';
import { useTableActions } from '@/hooks/common/table-actions';
import { renderStatusTag } from '@/hooks/common/status-tag';
import { useAuth } from '@/hooks/business/auth';
import { toListPageQuery } from '@/hooks/common/table';
import { copyPlainText } from '@/components/ai/clipboard';
import { $t } from '@/locales';
import StatusTag from '@/components/common/status-tag.vue';
import { statusKindOf } from '@/hooks/common/status-tag';
import {
  createCredential,
  forceOffline,
  deleteRunner,
  issueCredential,
  listCredentials,
  listNodes,
  revokeCredential
} from '@/service/api/runners';
import type { Credential, Runner } from '@/service/api/runners';
import { useAuthStore } from '@/store/modules/auth';
import { formatDateTime } from '@/utils/datetime';
import { generateIdempotencyKey, useIdempotentAction } from '@/utils/idempotency';
import { nodeScript } from './node-script';
import JobRecords from './job-records.vue';

const { hasAuth } = useAuth();
const auth = useAuthStore();
const canCreate = computed(() => hasAuth('operations.runner_token_create'));
const canList = computed(() => hasAuth('operations.runner_token_list'));
const canRevoke = computed(() => hasAuth('operations.runner_token_revoke'));
const canJobs = computed(() => hasAuth('operations.runner_job_list'));
const jobsRunner = ref<string | null>(null);
const nodePage = ref(1);
const tokenPage = ref(1);
const nodes = ref<Runner[]>([]);
const credentials = ref<Credential[]>([]);
const nodeTotal = ref(0);
const tokenTotal = ref(0);
const version = ref(0);
const empty = ref<'new' | 'offline' | null>(null);
const loading = ref(true);
const drawer = ref(false);
const modal = ref(false);
const name = ref('');
const secret = ref('');
const step = ref<'name' | 'secret' | 'script'>('name');
const busy = ref(false);
const idem = useIdempotentAction('operations.runner_token_create');
let generation = 0;
let nodeRequest = 0;
let tokenRequest = 0;
let intent = '';
const size = 20;

async function loadNodes() {
  const serial = ++nodeRequest;
  loading.value = true;
  const { data } = await listNodes(toListPageQuery({ page: nodePage.value, pageSize: size }));
  if (serial !== nodeRequest) return;
  loading.value = false;
  if (!data) return;
  nodes.value = data.items;
  nodeTotal.value = data.total;
  version.value = data.protocol_version;
  empty.value = data.has_online ? null : data.has_credentials ? 'offline' : 'new';
}
async function loadCredentials() {
  if (!canList.value || !drawer.value) return;
  const serial = ++tokenRequest;
  const { data } = await listCredentials(toListPageQuery({ page: tokenPage.value, pageSize: size }));
  if (!data || serial !== tokenRequest) return;
  credentials.value = data.items;
  tokenTotal.value = data.total;
}
function clearModal() {
  generation++;
  modal.value = false;
  name.value = '';
  secret.value = '';
  step.value = 'name';
  busy.value = false;
  idem.resetKey();
}
function openCreate() {
  clearModal();
  intent = crypto.randomUUID();
  modal.value = true;
}
async function collect(id: string, current: number) {
  const { data } = await issueCredential(id);
  if (current !== generation || !data) return;
  secret.value = data.token;
  step.value = 'secret';
  modal.value = true;
  await Promise.all([loadNodes(), loadCredentials()]);
}
async function submit(id?: string) {
  if (busy.value || !canCreate.value) return;
  const current = generation;
  busy.value = true;
  try {
    if (id) {
      await collect(id, current);
      return;
    }
    const label = name.value.trim();
    if (!label) return;
    const { data } = await createCredential(label, idem.getKey({ intent, name: label }));
    if (current !== generation || !data) return;
    await collect(data.id, current);
  } finally {
    if (current === generation) busy.value = false;
  }
}
async function disconnect(id: string) {
  const { error } = await forceOffline(id);
  if (!error) await loadNodes();
}
const deleting = ref(new Set<string>());
async function removeRunner(row: Runner) {
  if (row.status === 'online' || deleting.value.has(row.id)) return;
  deleting.value.add(row.id);
  try {
    const { error } = await deleteRunner(
      row.id,
      generateIdempotencyKey('operations.runner_delete', { id: row.id, intent: crypto.randomUUID() })
    );
    if (error) return;
    if (nodes.value.length === 1 && nodePage.value > 1) nodePage.value--;
    else await loadNodes();
    await loadCredentials();
  } finally {
    deleting.value.delete(row.id);
  }
}
const runnerActions = useTableActions<Runner>([
  {
    key: 'jobs',
    i18nKey: 'runners.jobRecords',
    kind: 'primary',
    permission: 'operations.runner_job_list',
    onClick: row => { jobsRunner.value = row.id; }
  },
  {
    key: 'disconnect',
    i18nKey: 'runners.disconnect',
    kind: 'danger',
    permission: 'operations.runner_force_offline',
    visible: row => !row.revoked_at,
    confirm: { i18nKey: 'runners.disconnectConfirm', get positiveText() { return $t('common.confirm'); } },
    onClick: row => { void disconnect(row.id); }
  },
  {
    key: 'delete',
    i18nKey: 'common.delete',
    kind: 'danger',
    permission: 'operations.runner_delete',
    disabled: row => row.status === 'online' || deleting.value.has(row.id),
    disabledReason: row => row.status === 'online' ? $t('runners.deleteOnlineHint') : '',
    confirm: { i18nKey: 'runners.deleteConfirm' },
    onClick: row => { void removeRunner(row); }
  }
]);
const columns = computed<DataTableColumns<Runner>>(() => [
  { key: 'name', title: $t('runners.name'), minWidth: 140 },
  { key: 'status', title: $t('runners.status'), width: 100,
    render: renderStatusTag(row => statusKindOf('presence', row.status), row => $t(row.status === 'online' ? 'runners.online' : 'runners.offline')) },
  { key: 'last_heartbeat_at', title: $t('runners.heartbeat'), width: 180, render: row => formatDateTime(row.last_heartbeat_at) },
  { key: 'protocol_version', title: $t('runners.protocol'), width: 110,
    render: renderStatusTag(row => statusKindOf('protocolVersion', row.protocol_version === version.value ? 'current' : 'outdated'), row => String(row.protocol_version)) },
  { key: 'capacity', title: $t('runners.capacity'), width: 90 },
  { key: 'labels', title: $t('runners.labels'), minWidth: 160, render: row => row.labels.join(', ') || '—' },
  { key: 'created_at', title: $t('runners.registered'), width: 180, render: row => formatDateTime(row.created_at) },
  ...(runnerActions.isEmpty.value ? [] : [runnerActions.column])
]);
async function revoke(id: string) {
  const { error } = await revokeCredential(id);
  if (!error) await Promise.all([loadCredentials(), loadNodes()]);
}
async function copy(text: string) {
  if (await copyPlainText(text)) window.$message?.success($t('runners.copied'));
  else window.$message?.error($t('runners.copyFailed'));
}
function script(withSecret: boolean) {
  const base = new URL(import.meta.env.VITE_SERVICE_BASE_URL || '/', window.location.origin);
  return nodeScript(base.href, withSecret ? secret.value : '');
}
function resetView() {
  clearModal();
  nodeRequest++;
  tokenRequest++;
  loading.value = false;
  empty.value = null;
  nodes.value = [];
  credentials.value = [];
  drawer.value = false;
  jobsRunner.value = null;
  nodePage.value = 1;
  tokenPage.value = 1;
}
watch(
  () => [auth.userInfo.tenantId, auth.userInfo.userId],
  () => {
    resetView();
    if (auth.userInfo.userId) void loadNodes();
  }
);
watch(name, () => idem.resetKey());
watch(nodePage, loadNodes);
watch([drawer, tokenPage], loadCredentials);
onMounted(loadNodes);
onScopeDispose(resetView);
</script>

<template>
  <div>
    <NCard :title="$t('route.ai_runners')" :bordered="false">
      <template #header-extra>
        <NSpace>
          <NButton @click="loadNodes">{{ $t('runners.refresh') }}</NButton>
          <NButton v-if="canList" @click="drawer = true">{{ $t('runners.credentials') }}</NButton>
          <NButton v-if="canCreate" type="primary" @click="openCreate">{{ $t('runners.generate') }}</NButton>
        </NSpace>
      </template>
      <NAlert v-if="empty" class="mb-16px" :type="empty === 'offline' ? 'warning' : 'info'">
        {{ empty === 'new' ? $t('runners.newHint') : $t('runners.offlineHint') }}
        <NButton v-if="empty === 'new' && canCreate" size="small" @click="copy(script(false))">
          {{ $t('runners.copyScript') }}
        </NButton>
      </NAlert>
      <p v-if="canCreate" class="mb-12px">{{ $t('runners.labelsHint') }}</p>
      <NDataTable :columns="columns" :data="nodes" :row-key="(row: Runner) => row.id" :loading="loading" :scroll-x="1240" />
      <NPagination
        v-if="nodeTotal > size"
        v-model:page="nodePage"
        class="mt-16px"
        :item-count="nodeTotal"
        :page-size="size"
      />
    </NCard>

    <JobRecords v-if="canJobs" :runner-id="jobsRunner" @close="jobsRunner = null" />

    <NDrawer v-model:show="drawer" :width="540" class="max-w-100vw">
      <NDrawerContent :title="$t('runners.credentials')" closable>
        <NEmpty v-if="!credentials.length" :description="$t('runners.noTokens')" />
        <NList>
          <NListItem v-for="token in credentials" :key="token.id">
            <NThing :title="token.name">
              <template #header-extra>
                <StatusTag
                  :kind="statusKindOf('runnerToken', token.revoked_at ? 'revoked' : token.prefix ? 'active' : 'pending')"
                  :label="token.revoked_at ? $t('runners.revoked') : token.prefix ? $t('runners.active') : $t('runners.pending')"
                />
              </template>
              <code>{{ token.prefix ? token.prefix + '…' : '—' }}</code>
              <div>{{ $t('runners.created') }} · {{ formatDateTime(token.created_at) }}</div>
              <div>{{ $t('runners.lastUsed') }} · {{ formatDateTime(token.last_used_at) }}</div>
              <template #footer>
                <NSpace>
                  <NButton v-if="canCreate && token.can_collect" size="small" :disabled="busy" @click="submit(token.id)">
                    {{ $t('runners.collect') }}
                  </NButton>
                  <NPopconfirm v-if="canRevoke && !token.revoked_at" @positive-click="revoke(token.id)">
                    <template #trigger>
                      <NButton size="small" type="error" secondary>{{ $t('runners.revoke') }}</NButton>
                    </template>
                    {{ $t('runners.revokeConfirm') }}
                  </NPopconfirm>
                </NSpace>
              </template>
            </NThing>
          </NListItem>
        </NList>
        <NPagination v-if="tokenTotal > size" v-model:page="tokenPage" :item-count="tokenTotal" :page-size="size" />
      </NDrawerContent>
    </NDrawer>

    <NModal
      :show="modal"
      preset="card"
      class="max-w-560px"
      :title="step === 'script' ? $t('runners.runOnNode') : $t('runners.generate')"
      @update:show="clearModal"
    >
      <NFormItem v-if="step === 'name'" :label="$t('runners.name')">
        <NInput v-model:value="name" :maxlength="128" :disabled="busy" @keyup.enter="submit()" />
      </NFormItem>
      <template v-else-if="step === 'secret'">
        <NAlert type="warning">{{ $t('runners.oneTime') }}</NAlert>
        <code class="my-12px block break-all">{{ secret }}</code>
        <NButton @click="copy(secret)">{{ $t('runners.copySecret') }}</NButton>
      </template>
      <template v-else>
        <p>{{ $t('runners.runHint') }}</p>
        <p>{{ $t('runners.labelsHint') }}</p>
        <NButton @click="copy(script(true))">{{ $t('runners.copyScript') }}</NButton>
      </template>
      <template #footer>
        <NButton v-if="step === 'name'" type="primary" :loading="busy" :disabled="!name.trim()" @click="submit()">
          {{ $t('runners.generate') }}
        </NButton>
        <NButton v-else-if="step === 'secret'" type="primary" @click="step = 'script'">
          {{ $t('runners.runOnNode') }}
        </NButton>
        <NButton v-else @click="clearModal">{{ $t('runners.done') }}</NButton>
      </template>
    </NModal>
  </div>
</template>
