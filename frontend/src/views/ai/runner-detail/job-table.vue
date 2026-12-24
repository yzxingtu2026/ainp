<script setup lang="ts">
import { computed, h, ref, shallowRef, watch } from 'vue';
import { RouterLink } from 'vue-router';
import type { DataTableColumns, DataTableRowKey } from 'naive-ui';
import CodeTag from '@/components/common/code-tag.vue';
import CodeSelect from '@/components/common/code-select.vue';
import { toListPageQuery } from '@/hooks/common/table';
import { listRunnerJobs } from '@/service/api/runners';
import type { RunnerJob } from '@/service/api/runners';
import { formatDateTime } from '@/utils/datetime';
import { $t, getLocale } from '@/locales';
import JobOutput from './job-output.vue';
import { durationText } from './format';

const props = defineProps<{ runnerId: string; recent?: boolean; refreshKey?: number }>();
const codeSet = 'operations.sandbox_job_status';
const rows = shallowRef<RunnerJob[]>([]);
const expanded = ref<DataTableRowKey[]>([]);
const total = ref(0);
const page = ref(1);
const status = ref<string | null>(null);
const loading = ref(false);
const failed = ref(false);
const size = computed(() => (props.recent ? 10 : 20));

watch(
  () => [props.runnerId, props.recent],
  () => {
    status.value = null;
    page.value = 1;
  },
  { flush: 'sync' }
);
watch(
  status,
  () => {
    page.value = 1;
  },
  { flush: 'sync' }
);
watch(
  [() => props.runnerId, size, page, status, getLocale, () => props.refreshKey],
  async (_, __, onCleanup) => {
    let stale = false;
    onCleanup(() => {
      stale = true;
    });
    expanded.value = [];
    rows.value = [];
    total.value = 0;
    failed.value = false;
    loading.value = true;
    const { data } = await listRunnerJobs({
      ...toListPageQuery({ page: page.value, pageSize: size.value }),
      runner_id: props.runnerId,
      ...(status.value ? { status: status.value } : {})
    });
    if (stale) return;
    loading.value = false;
    if (!data) {
      failed.value = true;
      return;
    }
    const lastPage = Math.max(1, Math.ceil(data.total / size.value));
    if (page.value > lastPage) {
      page.value = lastPage;
      return;
    }
    rows.value = data.items;
    total.value = data.total;
  },
  { immediate: true }
);

function triggerSource(job: RunnerJob) {
  if (!job.workflow_run_id) return $t('runners.agentCommand');
  const keys = {
    manual: 'workflow.source_manual',
    draft_debug: 'workflow.source_draft_debug',
    node_debug: 'workflow.source_node_debug',
    assistant: 'workflow.source_assistant',
    action_event: 'workflow.source_action_event',
    workflow: 'workflow.source_workflow'
  } as const;
  const key = keys[job.trigger_source as keyof typeof keys];
  return key ? $t(key) : $t('workflow.source_workflow');
}

function sourceCell(job: RunnerJob) {
  const link =
    job.conversation_id &&
    h(
      RouterLink,
      {
        to: { path: '/ai/workspace', query: { conversation: job.conversation_id, run: job.run_id } },
        class: 'text-primary hover:underline'
      },
      () => $t('runners.viewRun')
    );
  return h('div', { class: 'flex flex-col break-words' }, [
    job.workflow_name && h('strong', job.workflow_name),
    h('span', triggerSource(job)),
    link
  ]);
}

function rowProps(job: RunnerJob) {
  return {
    class: 'cursor-pointer',
    onClick(event: MouseEvent) {
      if ((event.target as Element).closest('a, button, .n-data-table-expand-trigger')) return;
      expanded.value = expanded.value.includes(job.id) ? [] : [job.id];
    }
  };
}

const columns = computed<DataTableColumns<RunnerJob>>(() => [
  { type: 'expand', renderExpand: job => h(JobOutput, { key: job.id, job }) },
  { key: 'status', title: $t('runners.status'), width: 120, render: job => h(CodeTag, { codeSet, value: job.status }) },
  { key: 'trigger_source', title: $t('runners.triggerSource'), minWidth: 180, render: sourceCell },
  { key: 'script_language', title: $t('runners.language'), width: 118, render: job => job.script_language || '—' },
  {
    key: 'duration',
    title: $t('runners.duration'),
    width: 108,
    render: job =>
      job.started_at
        ? durationText((job.finished_at ? Date.parse(job.finished_at) : Date.now()) - Date.parse(job.started_at))
        : '—'
  },
  {
    key: 'created_at',
    title: $t('runners.created'),
    width: 150,
    render: job =>
      h(
        'time',
        { title: formatDateTime(job.created_at), datetime: job.created_at },
        formatDateTime(job.created_at, 'relative')
      )
  },
  { key: 'exit_code', title: $t('runners.exitCode'), width: 90, render: job => job.exit_code ?? '—' },
  {
    key: 'summary',
    title: $t('runners.summary'),
    minWidth: 190,
    render: job =>
      h('div', { class: 'break-words' }, [
        job.summary || '—',
        job.failure_category && h('div', { class: 'text-xs opacity-75' }, job.failure_category)
      ])
  }
]);
</script>

<template>
  <div>
    <div v-if="!recent" class="mb-16px flex items-center gap-12px">
      <span>{{ $t('runners.status') }}</span>
      <CodeSelect :key="getLocale()" v-model:value="status" :code-set="codeSet" class="w-200px" />
    </div>
    <NDataTable
      :columns="columns"
      :data="rows"
      :loading="loading"
      :row-key="(job: RunnerJob) => job.id"
      :row-props="rowProps"
      :expanded-row-keys="expanded"
      :size="recent ? 'small' : 'medium'"
      :scroll-x="1010"
      @update:expanded-row-keys="keys => (expanded = keys.slice(-1))"
    >
      <template #empty>
        <NEmpty v-if="!loading" :description="$t(failed ? 'runners.jobsUnavailable' : 'runners.noJobs')" />
      </template>
    </NDataTable>
    <NPagination
      v-if="!recent && total > size"
      v-model:page="page"
      class="mt-16px justify-end"
      :item-count="total"
      :page-size="size"
    />
  </div>
</template>
