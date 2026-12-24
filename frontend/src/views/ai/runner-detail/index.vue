<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { useAuthStore } from '@/store/modules/auth';
import { useAuth } from '@/hooks/business/auth';
import { $t } from '@/locales';
import StatusTag from '@/components/common/status-tag.vue';
import TableActions from '@/components/common/table-actions.vue';
import { statusKindOf } from '@/hooks/common/status-tag';
import { getRunner } from '@/service/api/runners';
import type { RunnerDetail } from '@/service/api/runners';
import { useRunnerActions } from '../runners/runner-actions';
import Overview from './overview.vue';
import JobTable from './job-table.vue';

const route = useRoute();
const router = useRouter();
const auth = useAuthStore();
const { hasAuth } = useAuth();
const canView = computed(() => hasAuth(['operations.runner_list', '*']));
const canJobs = computed(() => hasAuth(['operations.runner_job_list', '*']));
const runner = ref<RunnerDetail>();
const loading = ref(false);
const tab = ref('overview');
const refreshKey = ref(0);
let request = 0;

function back() {
  void router.push('/ai/runners');
}

async function load() {
  const current = ++request;
  loading.value = true;
  const { data } = await getRunner(String(route.params.id));
  if (current !== request) return;
  loading.value = false;
  runner.value = data || undefined;
}

function refresh() {
  refreshKey.value++;
  void load();
}

const actions = useRunnerActions(
  id => {
    if (runner.value?.id === id) refresh();
  },
  id => {
    if (runner.value?.id === id) back();
  }
);

watch(
  [() => route.params.id, () => auth.userInfo.tenantId, () => auth.userInfo.userId, canView],
  () => {
    request++;
    runner.value = undefined;
    tab.value = 'overview';
    if (canView.value) void load();
    else void router.replace('/403');
  },
  { immediate: true }
);
watch(canJobs, allowed => {
  if (!allowed) tab.value = 'overview';
});
</script>

<template>
  <NCard v-if="canView" :bordered="false">
    <div class="mb-12px flex flex-wrap items-center justify-between gap-12px">
      <NSpace align="center">
        <NButton quaternary size="small" @click="back">
          <template #icon><SvgIcon icon="mdi:arrow-left" /></template>
          {{ $t('runners.back') }}
        </NButton>
        <template v-if="runner">
          <h1 class="break-all text-xl font-semibold">{{ runner.name }}</h1>
          <StatusTag
            :kind="runner.revoked_at ? statusKindOf('runnerToken', 'revoked') : statusKindOf('presence', runner.status)"
            :label="
              $t(
                runner.revoked_at
                  ? 'runners.revoked'
                  : runner.status === 'online'
                    ? 'runners.online'
                    : 'runners.offline'
              )
            "
          />
          <StatusTag
            :kind="
              statusKindOf(
                'protocolVersion',
                runner.protocol_version === runner.current_protocol_version ? 'current' : 'outdated'
              )
            "
            :label="`${$t('runners.protocol')} ${runner.protocol_version}`"
            :dot="false"
          />
          <StatusTag v-for="label in runner.labels" :key="label" kind="neutral" :dot="false" :label="label" />
        </template>
      </NSpace>
      <NSpace align="center">
        <NButton :loading="loading" @click="refresh">{{ $t('runners.refresh') }}</NButton>
        <TableActions v-if="runner" :key="runner.id" :actions="actions" :row="runner" />
      </NSpace>
    </div>
    <NTabs v-if="runner" v-model:value="tab" type="line">
      <NTabPane name="overview" :tab="$t('runners.overview')" display-directive="if">
        <Overview :runner="runner" />
        <template v-if="canJobs">
          <h2 class="mb-12px mt-20px text-base font-semibold">{{ $t('runners.recent') }}</h2>
          <JobTable :runner-id="runner.id" :refresh-key="refreshKey" recent />
        </template>
      </NTabPane>
      <NTabPane v-if="canJobs" name="history" :tab="$t('runners.jobRecords')" display-directive="if">
        <JobTable :runner-id="runner.id" :refresh-key="refreshKey" />
      </NTabPane>
    </NTabs>
    <NSpin v-else-if="loading" />
    <NEmpty v-else :description="$t('runners.unavailable')" />
  </NCard>
</template>
