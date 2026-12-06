<script setup lang="ts">
import { $t } from '@/locales';
import TableColumnSetting from './table-column-setting.vue';

defineOptions({
  name: 'TableHeaderOperation'
});

interface Props {
  itemAlign?: NaiveUI.Align;
  disabledDelete?: boolean;
  loading?: boolean;
  exportFormats?: string[];
  asyncExportFormats?: string[];
  exportLoading?: boolean;
  showRefresh?: boolean;
  showColumnSetting?: boolean;
  showDefaultActions?: boolean;
}

withDefaults(defineProps<Props>(), {
  showRefresh: true,
  showColumnSetting: true,
  showDefaultActions: true
});

interface Emits {
  (e: 'add'): void;
  (e: 'delete'): void;
  (e: 'refresh'): void;
  (e: 'export', format: string): void;
}

const emit = defineEmits<Emits>();

const columns = defineModel<NaiveUI.TableColumnCheck[]>('columns', {
  default: () => []
});

function add() {
  emit('add');
}

function batchDelete() {
  emit('delete');
}

function refresh() {
  emit('refresh');
}

function exportFile(format: string | number) {
  emit('export', String(format));
}
</script>

<template>
  <NSpace :align="itemAlign" wrap justify="end" class="lt-sm:w-200px">
    <slot name="prefix"></slot>
    <slot v-if="showDefaultActions" name="default">
      <NButton size="small" ghost type="primary" @click="add">
        <template #icon>
          <icon-ic-round-plus class="text-icon" />
        </template>
        {{ $t('common.add') }}
      </NButton>
      <NPopconfirm @positive-click="batchDelete">
        <template #trigger>
          <NButton size="small" ghost type="error" :disabled="disabledDelete">
            <template #icon>
              <icon-ic-round-delete class="text-icon" />
            </template>
            {{ $t('common.batchDelete') }}
          </NButton>
        </template>
        {{ $t('common.confirmDelete') }}
      </NPopconfirm>
    </slot>
    <NDropdown
      v-if="exportFormats?.length || asyncExportFormats?.length"
      trigger="click"
      :options="[
        ...(exportFormats || []).map(format => ({ label: format.toUpperCase(), key: format })),
        ...(asyncExportFormats || []).map(format => ({
          label: `${format.toUpperCase()} · ${$t('common.backgroundExport')}`,
          key: `${format}:async`
        }))
      ]"
      @select="exportFile"
    >
      <NButton size="small" :loading="exportLoading">{{ $t('common.export') }}</NButton>
    </NDropdown>
    <NButton v-if="showRefresh" size="small" @click="refresh">
      <template #icon>
        <icon-mdi-refresh class="text-icon" :class="{ 'animate-spin': loading }" />
      </template>
      {{ $t('common.refresh') }}
    </NButton>
    <TableColumnSetting v-if="showColumnSetting" v-model:columns="columns" />
    <slot name="suffix"></slot>
  </NSpace>
</template>

<style scoped></style>
