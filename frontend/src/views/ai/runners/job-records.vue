<script setup lang="ts">
import { ref, watch } from 'vue';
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
    total.value = 0;
    loading.value = false;
    if (page.value !== 1) page.value = 1;
    else void load();
  },
  { immediate: true }
);
watch(page, load);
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
    :width="720"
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
            <RouterLink :to="{ path: '/ai/workspace', query: { conversation: job.conversation_id, run: job.run_id } }">
              {{ $t('runners.viewRun') }}
            </RouterLink>
          </NSpace>
          <div class="mt-8px">{{ formatDateTime(job.created_at) }}</div>
          <div v-if="!job.failure_category">{{ job.summary }}</div>
          <div v-if="job.failure_category">{{ $t('runners.failureCategory') }} · {{ job.summary }}</div>
          <div v-if="job.exit_code !== null">{{ $t('runners.exitCode') }} · {{ job.exit_code }}</div>
        </NListItem>
      </NList>
      <NPagination v-if="total > size" v-model:page="page" :item-count="total" :page-size="size" />
    </NDrawerContent>
  </NDrawer>
</template>
