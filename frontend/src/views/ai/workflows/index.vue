<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue';
import { useRouter } from 'vue-router';
import { $t } from '@/locales';
import { workflows } from '@/service/api/workflows';
import type { Run, Workflow } from '@/service/api/workflows';
import { getRequestErrorMessage, isRevisionConflictError } from '@/service/request';
import { useAuth } from '@/hooks/business/auth';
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
        <NSpin :show="loading">
          <NTable>
            <thead>
              <tr>
                <th>{{ $t('workflow.name') }}</th>
                <th>{{ $t('workflow.enabled') }}</th>
                <th v-if="hasAuth('workflow.run_list')">{{ $t('workflow.latest') }}</th>
                <th>{{ $t('common.action') }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="item in items" :key="item.code">
                <td>
                  <strong>{{ item.name }}</strong>
                  <div>{{ item.code }}</div>
                </td>
                <td>
                  <NSwitch
                    :value="item.enabled"
                    :disabled="!hasAuth('workflow.update')"
                    @update:value="v => toggle(item, v)"
                  />
                </td>
                <td v-if="hasAuth('workflow.run_list')">
                  <template v-if="latest[item.code]">
                    <CodeTag code-set="workflow.run_status" :value="latest[item.code]!.status" />
                    {{ formatDateTime(latest[item.code]?.started_at) }}
                  </template>
                  <span v-else>—</span>
                </td>
                <td>
                  <NSpace>
                    <template v-if="hasAuth('workflow.get')">
                      <NButton size="small" @click="edit(item)">{{ $t('workflow.edit') }}</NButton>
                      <NButton v-if="hasAuth('workflow.run_list')" size="small" @click="edit(item, true)">
                        {{ $t('workflow.runs') }}
                      </NButton>
                    </template>
                    <NButton v-if="hasAuth('workflow.update')" size="small" @click="openRename(item)">
                      {{ $t('workflow.rename') }}
                    </NButton>
                    <NPopconfirm
                      v-if="hasAuth('workflow.delete')"
                      :positive-text="$t('common.delete')"
                      :negative-text="$t('common.cancel')"
                      :positive-button-props="{ type: 'error', loading: deleting }"
                      @positive-click="remove(item)"
                    >
                      <template #trigger>
                        <NButton size="small" type="error" :disabled="deleting">{{ $t('common.delete') }}</NButton>
                      </template>
                      {{ $t('workflow.confirmDelete', { name: item.name }) }}
                    </NPopconfirm>
                  </NSpace>
                </td>
              </tr>
            </tbody>
          </NTable>
        </NSpin>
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
