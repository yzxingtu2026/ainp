<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue';
import type { DataTableColumns } from 'naive-ui';
import { NButton, NCard, NDataTable, NDescriptions, NDescriptionsItem, NDrawer, NDrawerContent, NInput, NPagination, NSpace } from 'naive-ui';
import { renderStatusTag, statusKindOf } from '@/hooks/common/status-tag';
import { useTableActions } from '@/hooks/common/table-actions';
import { OPERATIONS_ACTIONS } from '@/constants/operations';
import { $t } from '@/locales';
import { fetchCancelJob, fetchJobDetail, fetchJobList, fetchRetryJob } from '@/service/api';
import { formatDateTime } from '@/utils/datetime';

defineOptions({ name: 'OperationsJobs' });
const loading = ref(false);
const rows = ref<Api.Operations.JobRun[]>([]);
const total = ref(0);
const query = reactive({ page: 1, page_size: 20, job_type: '', status: '' });
const detail = ref<Api.Operations.JobRun | null>(null);
const drawer = ref(false);
const statuses = ['pending_enqueue', 'queued', 'running', 'retrying', 'succeeded', 'failed', 'dead', 'cancelled'];
const statusOptions = computed(() => statuses.map(value => ({ value, label: $t(`operations.status.${value}` as any) })));
const jobActions = useTableActions<Api.Operations.JobRun>([
  {
    key: 'detail',
    i18nKey: 'common.detail',
    kind: 'primary',
    permission: OPERATIONS_ACTIONS.jobGet,
    onClick: row => openDetail(row.id)
  },
  {
    key: 'cancel',
    i18nKey: 'operations.cancelJob',
    kind: 'danger',
    permission: OPERATIONS_ACTIONS.jobCancel,
    visible: row => ['pending_enqueue', 'queued', 'running', 'retrying'].includes(row.status),
    confirm: { i18nKey: 'operations.confirmAction', positiveText: $t('common.confirm') },
    onClick: row => mutate(() => fetchCancelJob(row.id))
  },
  {
    key: 'retry',
    i18nKey: 'operations.retry',
    kind: 'danger',
    permission: OPERATIONS_ACTIONS.jobRetry,
    visible: row => ['failed', 'dead'].includes(row.status),
    confirm: { i18nKey: 'operations.confirmAction', positiveText: $t('common.confirm') },
    onClick: row => mutate(() => fetchRetryJob(row.id))
  }
]);
const columns = computed<DataTableColumns<Api.Operations.JobRun>>(() => [
  { title: $t('operations.jobType'), key: 'job_type', ellipsis: { tooltip: true } },
  { title: $t('operations.statusLabel'), key: 'status', width: 130, render: renderStatusTag(r => statusKindOf('run', r.status), r => $t(`operations.status.${r.status}` as any)) },
  { title: $t('operations.progress'), key: 'progress', width: 100, render: r => `${r.progress}%` },
  { title: $t('operations.attempts'), key: 'attempt', width: 100, render: r => `${r.attempt}/${r.max_attempts}` },
  { title: $t('operations.createdAt'), key: 'created_at', width: 180, render: r => formatDateTime(r.created_at) },
  ...(jobActions.isEmpty.value ? [] : [jobActions.column])
]);
async function load() {
  loading.value = true;
  try {
    const res = await fetchJobList({ ...query, job_type: query.job_type || undefined, status: query.status || undefined });
    if (!res.error && res.data) { rows.value = res.data.items || []; total.value = res.data.total || 0; }
  } finally { loading.value = false; }
}
async function openDetail(id: string) {
  drawer.value = true; detail.value = null;
  const res = await fetchJobDetail(id);
  if (!res.error && res.data) detail.value = res.data.job;
}
async function mutate(call: () => ReturnType<typeof fetchCancelJob>) {
  const res = await call();
  if (!res.error) { window.$message?.success($t('operations.success')); await load(); }
}
function search() { query.page = 1; load(); }
onMounted(load);
</script>

<template>
  <div class="min-h-500px">
    <NCard :title="$t('operations.jobsTitle')" :bordered="false">
      <NSpace class="mb-12px">
        <NInput v-model:value="query.job_type" clearable :placeholder="$t('operations.jobType')" @keyup.enter="search" />
        <AppSelect v-model:value="query.status" clearable class="w-180px" :options="statusOptions" :placeholder="$t('operations.statusLabel')" />
        <NButton type="primary" @click="search">{{ $t('common.search') }}</NButton>
      </NSpace>
      <NDataTable :columns="columns" :data="rows" :loading="loading" :row-key="row => row.id" :scroll-x="1000" />
      <div class="mt-16px flex justify-end"><NPagination v-model:page="query.page" v-model:page-size="query.page_size" :item-count="total" show-size-picker :page-sizes="[10,20,50]" @update:page="load" @update:page-size="search" /></div>
    </NCard>
    <NDrawer v-model:show="drawer" :width="560">
      <NDrawerContent :title="$t('operations.jobDetail')" closable>
        <NDescriptions v-if="detail" :column="1" bordered>
          <NDescriptionsItem :label="$t('operations.jobType')">{{ detail.job_type }}</NDescriptionsItem>
          <NDescriptionsItem :label="$t('operations.statusLabel')">{{ $t(`operations.status.${detail.status}` as any) }}</NDescriptionsItem>
          <NDescriptionsItem :label="$t('operations.progress')">{{ detail.progress }}% {{ detail.progress_message }}</NDescriptionsItem>
          <NDescriptionsItem :label="$t('operations.createdAt')">{{ formatDateTime(detail.created_at) }}</NDescriptionsItem>
          <NDescriptionsItem :label="$t('operations.updatedAt')">{{ formatDateTime(detail.updated_at) }}</NDescriptionsItem>
          <NDescriptionsItem :label="$t('operations.error')">{{ detail.last_error || '-' }}</NDescriptionsItem>
        </NDescriptions>
      </NDrawerContent>
    </NDrawer>
  </div>
</template>
