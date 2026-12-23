<script setup lang="ts">
import { ref, watch } from 'vue';
import CodeViewer from '@/components/common/code-viewer.vue';
import CodeTag from '@/components/common/code-tag.vue';
import { toListPageQuery } from '@/hooks/common/table';
import { listRunnerJobs } from '@/service/api/runners';
import type { RunnerJob } from '@/service/api/runners';
import { formatDateTime } from '@/utils/datetime';
import { $t } from '@/locales';

const props = defineProps<{ runnerId: string | null }>();
const emit = defineEmits<{ close: [] }>();
const rows = ref<RunnerJob[]>([]);
const total = ref(0);
const page = ref(1);
const loading = ref(false);
const size = 20;
const selectedJob = ref<string | null>(null);
const activeTab = ref('script');
const showCommand = ref(false);
watch(selectedJob, () => {
  activeTab.value = 'script';
  showCommand.value = false;
});
let generation = 0;
async function load() {
  const current = ++generation;
  const id = props.runnerId;
  if (!id) return;
  loading.value = true;
  const { data } = await listRunnerJobs({ ...toListPageQuery({ page: page.value, pageSize: size }), runner_id: id });
  if (current !== generation) return;
  loading.value = false;
  if (!data) return;
  rows.value = data.items;
  total.value = data.total;
}
watch(
  () => props.runnerId,
  () => {
    generation++;
    rows.value = [];
    selectedJob.value = null;
    total.value = 0;
    loading.value = false;
    if (page.value !== 1) page.value = 1;
    else void load();
  },
  { immediate: true }
);
watch(page, () => {
  selectedJob.value = null;
  void load();
});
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
  return key ? $t(key) : job.trigger_source;
}
function duration(job: RunnerJob) {
  if (!job.started_at) return '—';
  const milliseconds = Date.parse(job.finished_at || new Date().toISOString()) - Date.parse(job.started_at);
  return Number.isFinite(milliseconds)
    ? $t('runners.durationSeconds', { seconds: (Math.max(0, milliseconds) / 1000).toFixed(1) })
    : '—';
}
</script>

<template>
  <NDrawer
    :show="Boolean(runnerId)"
    :width="960"
    class="max-w-100vw"
    @update:show="
      value => {
        if (!value) emit('close');
      }
    "
  >
    <NDrawerContent :title="$t('runners.jobRecords')" closable>
      <NButton :loading="loading" @click="load">{{ $t('runners.refresh') }}</NButton>
      <NSpin v-if="loading && !rows.length" />
      <NEmpty v-else-if="!rows.length" :description="$t('runners.noJobs')" />
      <NList>
        <NListItem v-for="job in rows" :key="job.id">
          <NSpace align="center">
            <CodeTag code-set="operations.sandbox_job_status" :value="job.status" />
            <span>{{ $t('runners.duration') }} · {{ duration(job) }}</span>
            <RouterLink
              v-if="job.conversation_id"
              :to="{ path: '/ai/workspace', query: { conversation: job.conversation_id, run: job.run_id } }"
            >
              {{ $t('runners.viewRun') }}
            </RouterLink>
            <NButton size="small" @click="selectedJob = selectedJob === job.id ? null : job.id">
              {{ $t('runners.details') }}
            </NButton>
          </NSpace>
          <div class="mt-8px">{{ formatDateTime(job.created_at) }}</div>
          <div v-if="!job.failure_category">{{ job.summary }}</div>
          <div v-if="job.failure_category">{{ $t('runners.failureCategory') }} · {{ job.summary }}</div>
          <div v-if="job.exit_code !== null">{{ $t('runners.exitCode') }} · {{ job.exit_code }}</div>
          <div v-if="selectedJob === job.id" class="mt-12px min-w-0">
            <dl class="job-trace">
              <dt>{{ $t('runners.jobId') }}</dt>
              <dd>{{ job.id }}</dd>
              <dt>{{ $t('runners.runId') }}</dt>
              <dd>{{ job.workflow_run_id || job.run_id }}</dd>
              <template v-if="job.node_id">
                <dt>{{ $t('runners.nodeId') }}</dt>
                <dd>{{ job.node_id }} · {{ job.node_run_id }}</dd>
              </template>
              <template v-if="job.version_id">
                <dt>{{ $t('runners.versionId') }}</dt>
                <dd>{{ job.version_id }}</dd>
              </template>
              <template v-if="job.invocation_id">
                <dt>{{ $t('runners.invocationId') }}</dt>
                <dd>{{ job.invocation_id }}</dd>
              </template>
              <dt>{{ $t('runners.triggerSource') }}</dt>
              <dd>
                {{ triggerSource(job) }}
              </dd>
              <template v-if="job.started_at">
                <dt>{{ $t('runners.startedAt') }}</dt>
                <dd>{{ formatDateTime(job.started_at) }}</dd>
              </template>
              <template v-if="job.finished_at">
                <dt>{{ $t('runners.finishedAt') }}</dt>
                <dd>{{ formatDateTime(job.finished_at) }}</dd>
              </template>
            </dl>
            <NTabs v-model:value="activeTab" type="line" animated>
              <NTabPane name="script" :tab="$t('runners.executionScript')" display-directive="if">
                <NSpace v-if="job.script_kind === 'workflow_source'" class="mb-8px">
                  <NButton size="small" :type="!showCommand ? 'primary' : 'default'" @click="showCommand = false">
                    {{ $t('runners.cleanSource') }}
                  </NButton>
                  <NButton size="small" :type="showCommand ? 'primary' : 'default'" @click="showCommand = true">
                    {{ $t('runners.rawCommand') }}
                  </NButton>
                </NSpace>
                <template v-if="job.script_kind === 'workflow_source' && !showCommand">
                  <CodeViewer
                    v-if="job.source_available"
                    :value="job.script_source"
                    :language="job.script_language"
                    :label="$t('runners.cleanSource')"
                  />
                  <NEmpty v-else :description="$t('runners.sourceUnavailable')" />
                </template>
                <CodeViewer
                  v-else-if="job.command_available"
                  :value="job.command_full"
                  language="shell"
                  :label="$t('runners.rawCommand')"
                />
                <NEmpty v-else :description="$t('runners.commandUnavailable')" />
              </NTabPane>
              <NTabPane name="stdout" tab="stdout" display-directive="if">
                <NAlert v-if="job.output_legacy" type="warning" class="mb-8px">{{ $t('runners.legacyOutput') }}</NAlert>
                <CodeViewer :value="job.stdout_full" label="stdout" />
              </NTabPane>
              <NTabPane name="stderr" tab="stderr" display-directive="if">
                <NAlert v-if="job.output_legacy" type="warning" class="mb-8px">{{ $t('runners.legacyOutput') }}</NAlert>
                <CodeViewer :value="job.stderr_full" label="stderr" />
              </NTabPane>
            </NTabs>
          </div>
        </NListItem>
      </NList>
      <NPagination v-if="total > size" v-model:page="page" :item-count="total" :page-size="size" />
    </NDrawerContent>
  </NDrawer>
</template>

<style scoped>
.job-trace {
  display: grid;
  grid-template-columns: max-content minmax(0, 1fr);
  gap: 4px 12px;
  margin-bottom: 12px;
}
.job-trace dd {
  margin: 0;
  overflow-wrap: anywhere;
}
</style>
