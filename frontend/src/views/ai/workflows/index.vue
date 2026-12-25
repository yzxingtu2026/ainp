<script setup lang="ts">
import { computed, h, onScopeDispose, ref, watch } from 'vue';
import { useRouter } from 'vue-router';
import { NSwitch } from 'naive-ui';
import type { DataTableColumns } from 'naive-ui';
import { $t } from '@/locales';
import { workflows } from '@/service/api/workflows';
import type { Run, Workflow } from '@/service/api/workflows';
import { getRequestErrorMessage, isRevisionConflictError } from '@/service/request';
import { useAuth } from '@/hooks/business/auth';
import { useTableActions } from '@/hooks/common/table-actions';
import { useAuthStore } from '@/store/modules/auth';
import { useIdempotentAction } from '@/utils/idempotency';
import { formatDateTime } from '@/utils/datetime';
import Connectors from './connectors.vue';
import CodeTag from '@/components/common/code-tag.vue';
const { hasAuth } = useAuth(),
  router = useRouter(),
  auth = useAuthStore();
const items = ref<Workflow[]>([]),
  latest = ref<Record<string, Run | undefined>>({}),
  page = ref(1),
  total = ref(0);
const modal = ref(false),
  code = ref(''),
  name = ref(''),
  busy = ref(false),
  loading = ref(false);
const renameRow = ref<Workflow | null>(null),
  renameName = ref(''),
  renameBusy = ref(false);
const renameOpen = computed({
  get: () => Boolean(renameRow.value),
  set: (open: boolean) => {
    if (!open && !renameBusy.value) renameRow.value = null;
  }
});
const { execute: deleteOnce, isSubmitting: deleting } = useIdempotentAction('workflow.delete');
let generation = 0,
  renameGeneration = 0,
  key = crypto.randomUUID();
watch([code, name], () => {
  key = crypto.randomUUID();
});
async function load() {
  const current = ++generation;
  items.value = [];
  latest.value = {};
  total.value = 0;
  loading.value = true;
  const { data } = await workflows.list(page.value);
  if (current !== generation) return;
  loading.value = false;
  if (!data) return;
  items.value = data.items;
  total.value = data.total;
  if (hasAuth('workflow.run_list'))
    await Promise.all(
      data.items.map(async item => {
        const result = await workflows.runs(item.code, 1, 1);
        if (result.data && current === generation) latest.value[item.code] = result.data.items[0];
      })
    );
}
function edit(item: Workflow, runs = false) {
  return router.push({
    path: '/ai/workflows/' + encodeURIComponent(item.code) + '/edit',
    query: runs ? { tab: 'runs' } : {}
  });
}
async function create() {
  if (busy.value || !code.value.trim() || !name.value.trim()) return;
  busy.value = true;
  try {
    const { data } = await workflows.create(code.value.trim(), name.value.trim(), key);
    if (data) {
      modal.value = false;
      await load();
      if (hasAuth('workflow.get')) await edit(data);
    }
  } finally {
    busy.value = false;
  }
}
async function remove(item: Workflow) {
  if (deleting.value || !hasAuth('workflow.delete') || !items.value.includes(item)) return;
  const current = generation;
  const itemCode = item.code;
  const { revision } = item;
  const { data } = await deleteOnce({ code: itemCode, revision, intent: crypto.randomUUID() }, idempotencyKey =>
    workflows.delete(itemCode, revision, idempotencyKey)
  );
  if (!data || current !== generation) return;
  if (page.value > 1 && items.value.length === 1) page.value--;
  else await load();
}
async function toggle(item: Workflow, enabled: boolean) {
  const { data } = await workflows.update(item.code, item.revision, { enabled });
  if (data) await load();
}
function openRename(item: Workflow) {
  if (!hasAuth('workflow.update')) return;
  renameRow.value = item;
  renameName.value = item.name;
  renameGeneration = generation;
}
async function rename() {
  const row = renameRow.value;
  if (!row || renameBusy.value || !hasAuth('workflow.update')) return;
  const next = renameName.value.trim();
  if (!next || next === row.name) return;
  renameBusy.value = true;
  try {
    const { data, error } = await workflows.update(row.code, row.revision, { name: next }, { errorMode: 'custom' });
    if (data) {
      renameRow.value = null;
      await load();
      return;
    }
    if (renameGeneration !== generation) return;
    if (isRevisionConflictError(error)) window.$message?.warning($t('workflow.renameConflict'));
    else window.$message?.error(getRequestErrorMessage(error, $t('workflow.renameFailed')));
  } finally {
    renameBusy.value = false;
  }
}
watch(
  [page, () => auth.userInfo.tenantId, () => auth.userInfo.userId],
  () => {
    modal.value = false;
    renameRow.value = null;
    void load();
  },
  { immediate: true }
);
onScopeDispose(() => {
  generation++;
});

const workflowActions = useTableActions<Workflow>(
  [
    {
      key: 'edit',
      i18nKey: 'workflow.edit',
      kind: 'primary',
      permission: 'workflow.get',
      onClick: row => edit(row)
    },
    {
      key: 'runs',
      i18nKey: 'workflow.runs',
      permission: 'workflow.run_list',
      visible: () => hasAuth('workflow.get'),
      onClick: row => edit(row, true)
    },
    {
      key: 'rename',
      i18nKey: 'workflow.rename',
      permission: 'workflow.update',
      onClick: openRename
    },
    {
      key: 'delete',
      i18nKey: 'common.delete',
      kind: 'danger',
      permission: 'workflow.delete',
      confirm: { i18nKey: 'workflow.confirmDelete' },
      disabled: () => deleting.value,
      onClick: remove
    }
  ],
  { maxVisible: 4 }
);

const columns = computed<DataTableColumns<Workflow>>(() => [
  {
    key: 'name',
    title: $t('workflow.name'),
    minWidth: 220,
    render: row => h('div', [h('strong', row.name), h('div', { class: 'text-12px opacity-60' }, row.code)])
  },
  {
    key: 'enabled',
    title: $t('workflow.enabled'),
    width: 90,
    render: row =>
      h(NSwitch, {
        value: row.enabled,
        disabled: !hasAuth('workflow.update'),
        'onUpdate:value': (value: boolean) => toggle(row, value)
      })
  },
  ...(hasAuth('workflow.run_list')
    ? [
        {
          key: 'latest',
          title: $t('workflow.latest'),
          width: 220,
          render: (row: Workflow) => {
            const run = latest.value[row.code];
            if (!run) return '—';
            return h('div', { class: 'flex-y-center gap-8px' }, [
              h(CodeTag, { codeSet: 'workflow.run_status', value: run.status }),
              formatDateTime(run.started_at)
            ]);
          }
        }
      ]
    : []),
  ...(workflowActions.isEmpty.value ? [] : [workflowActions.column])
]);
</script>

<template>
  <NCard :title="$t('menu.ai.workflows.title')" :bordered="false">
    <template #header-extra>
      <NButton
        v-if="hasAuth('workflow.create')"
        type="primary"
        @click="
          code = '';
          name = '';
          modal = true;
        "
      >
        {{ $t('workflow.create') }}
      </NButton>
    </template>
    <NTabs type="line">
      <NTabPane name="workflows" :tab="$t('menu.ai.workflows.title')">
        <NDataTable
          :columns="columns"
          :data="items"
          :row-key="(row: Workflow) => row.code"
          :loading="loading"
          :scroll-x="760"
        />
        <NPagination v-if="total > 20" v-model:page="page" class="mt-16px" :page-size="20" :item-count="total" />
      </NTabPane>
      <NTabPane v-if="hasAuth('workflow.connector_list')" name="connectors" :tab="$t('workflow.connectors')">
        <Connectors :key="JSON.stringify([auth.userInfo.tenantId, auth.userInfo.userId])" />
      </NTabPane>
    </NTabs>
    <NModal v-model:show="modal" preset="card" class="max-w-440px" :title="$t('workflow.create')">
      <NForm>
        <NFormItem :label="$t('workflow.code')" required><NInput v-model:value="code" maxlength="128" /></NFormItem>
        <NFormItem :label="$t('workflow.name')" required><NInput v-model:value="name" maxlength="200" /></NFormItem>
      </NForm>
      <NButton type="primary" :loading="busy" :disabled="!code.trim() || !name.trim()" @click="create">
        {{ $t('workflow.create') }}
      </NButton>
    </NModal>
    <NModal v-model:show="renameOpen" preset="card" class="max-w-440px" :title="$t('workflow.rename')">
      <NForm>
        <NFormItem :label="$t('workflow.code')">
          <NInput :value="renameRow?.code || ''" readonly />
        </NFormItem>
        <NFormItem :label="$t('workflow.name')" required>
          <NInput v-model:value="renameName" maxlength="200" :disabled="renameBusy" />
        </NFormItem>
      </NForm>
      <NButton
        type="primary"
        :loading="renameBusy"
        :disabled="!renameName.trim() || renameName.trim() === renameRow?.name"
        @click="rename"
      >
        {{ $t('workflow.rename') }}
      </NButton>
    </NModal>
  </NCard>
</template>
