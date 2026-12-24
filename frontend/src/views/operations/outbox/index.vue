<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue';
import type { DataTableColumns } from 'naive-ui';
import { NButton, NCard, NDataTable, NDescriptions, NDescriptionsItem, NDrawer, NDrawerContent, NInput, NPagination, NSpace } from 'naive-ui';
import { renderStatusTag, statusKindOf } from '@/hooks/common/status-tag';
import { useTableActions } from '@/hooks/common/table-actions';
import { OPERATIONS_ACTIONS } from '@/constants/operations';
import { $t } from '@/locales';
import { fetchOutboxDetail, fetchOutboxList, fetchRetryOutbox } from '@/service/api';
import { formatDateTime } from '@/utils/datetime';

defineOptions({ name: 'OperationsOutbox' });
const loading = ref(false);
const rows = ref<Api.Operations.OutboxEvent[]>([]);
const total = ref(0);
const query = reactive({ page: 1, page_size: 20, event_type: '', status: '' });
const detail = ref<Api.Operations.OutboxDetail | null>(null);
const drawer = ref(false);
const statuses = ['pending', 'processing', 'published', 'failed', 'dead'];
const statusOptions = computed(() => statuses.map(value => ({ value, label: $t(`operations.status.${value}` as any) })));
const outboxActions = useTableActions<Api.Operations.OutboxEvent>([
  {
    key: 'detail',
    i18nKey: 'common.detail',
    kind: 'primary',
    permission: OPERATIONS_ACTIONS.outboxListDeliveries,
    onClick: row => openDetail(row.id)
  },
  {
    key: 'retry',
    i18nKey: 'operations.retry',
    kind: 'danger',
    permission: OPERATIONS_ACTIONS.outboxRetry,
    visible: row => ['failed', 'dead'].includes(row.status),
    confirm: { i18nKey: 'operations.confirmAction', positiveText: $t('common.confirm') },
    onClick: row => retry(row.id)
  }
]);
const columns = computed<DataTableColumns<Api.Operations.OutboxEvent>>(() => [
  { title: $t('operations.eventType'), key: 'event_type', ellipsis: { tooltip: true } },
  { title: $t('operations.aggregate'), key: 'aggregate_id', ellipsis: { tooltip: true }, render: r => `${r.aggregate_type || '-'}/${r.aggregate_id || '-'}` },
  { title: $t('operations.statusLabel'), key: 'status', width: 120, render: renderStatusTag(r => statusKindOf('run', r.status), r => $t(`operations.status.${r.status}` as any)) },
  { title: $t('operations.attempts'), key: 'attempts', width: 90 },
  { title: $t('operations.occurredAt'), key: 'occurred_at', width: 180, render: r => formatDateTime(r.occurred_at) },
  ...(outboxActions.isEmpty.value ? [] : [outboxActions.column])
]);
async function load() {
  loading.value = true;
  try {
    const res = await fetchOutboxList({ ...query, event_type: query.event_type || undefined, status: query.status || undefined });
    if (!res.error && res.data) { rows.value = res.data.items || []; total.value = res.data.total || 0; }
  } finally { loading.value = false; }
}
async function openDetail(id: string) { drawer.value = true; detail.value = null; const res = await fetchOutboxDetail(id); if (!res.error && res.data) detail.value = res.data; }
async function retry(id: string) { const res = await fetchRetryOutbox(id); if (!res.error) { window.$message?.success($t('operations.success')); await load(); } }
function search() { query.page = 1; load(); }
onMounted(load);
</script>

<template>
  <div class="min-h-500px">
    <NCard :title="$t('operations.outboxTitle')" :bordered="false">
      <NSpace class="mb-12px">
        <NInput v-model:value="query.event_type" clearable :placeholder="$t('operations.eventType')" @keyup.enter="search" />
        <AppSelect v-model:value="query.status" clearable class="w-180px" :options="statusOptions" :placeholder="$t('operations.statusLabel')" />
        <NButton type="primary" @click="search">{{ $t('common.search') }}</NButton>
      </NSpace>
      <NDataTable :columns="columns" :data="rows" :loading="loading" :row-key="row => row.id" :scroll-x="1000" />
      <div class="mt-16px flex justify-end"><NPagination v-model:page="query.page" v-model:page-size="query.page_size" :item-count="total" show-size-picker :page-sizes="[10,20,50]" @update:page="load" @update:page-size="search" /></div>
    </NCard>
    <NDrawer v-model:show="drawer" :width="620">
      <NDrawerContent :title="$t('operations.outboxDetail')" closable>
        <template v-if="detail">
          <NDescriptions :column="1" bordered>
            <NDescriptionsItem :label="$t('operations.eventType')">{{ detail.event.event_type }}</NDescriptionsItem>
            <NDescriptionsItem :label="$t('operations.statusLabel')">{{ $t(`operations.status.${detail.event.status}` as any) }}</NDescriptionsItem>
            <NDescriptionsItem :label="$t('operations.payload')"><pre class="m-0 whitespace-pre-wrap break-all">{{ JSON.stringify(detail.event.payload, null, 2) }}</pre></NDescriptionsItem>
          </NDescriptions>
          <NDataTable
            class="mt-16px" :data="detail.deliveries" :columns="[
              { title: $t('operations.handler'), key: 'handler_name' },
              { title: $t('operations.statusLabel'), key: 'status' },
              { title: $t('operations.attempts'), key: 'attempts' },
              { title: $t('operations.error'), key: 'last_error' }
            ]"
          />
        </template>
      </NDrawerContent>
    </NDrawer>
  </div>
</template>
