<script setup lang="ts">
import { computed } from 'vue';
import { NDataTable } from 'naive-ui';
import type { DataTableColumns } from 'naive-ui';
import { renderStatusTag, statusKindOf } from '@/hooks/common/status-tag';
import { useTableActions } from '@/hooks/common/table-actions';
import { $t } from '@/locales';

interface Delivery {
  reference: string;
  status: string;
  statusLabel: string;
}

const props = defineProps<{ rows: Delivery[]; statusTitle: string }>();
const emit = defineEmits<{ detail: [reference: string] }>();

const actions = useTableActions<Delivery>([
  {
    key: 'detail',
    i18nKey: 'common.detail',
    permission: 'example.delivery_detail',
    kind: 'primary',
    onClick: row => emit('detail', row.reference)
  }
]);

const columns = computed<DataTableColumns<Delivery>>(() => [
  { key: 'reference', title: $t('common.index') },
  {
    key: 'status',
    title: props.statusTitle,
    render: renderStatusTag<Delivery>(
      row => statusKindOf('delivery', row.status),
      row => row.statusLabel
    )
  },
  ...(actions.isEmpty.value ? [] : [actions.column])
]);
</script>

<template>
  <NDataTable :columns="columns" :data="rows" />
</template>
