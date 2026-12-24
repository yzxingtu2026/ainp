<script setup lang="ts">
import { computed } from 'vue';
import { $t } from '@/locales';
import StatusTag from '@/components/common/status-tag.vue';
import { statusKindOf } from '@/hooks/common/status-tag';
import type { RunnerDetail } from '@/service/api/runners';
import { formatDateTime } from '@/utils/datetime';
import { durationText } from './format';

const props = defineProps<{ runner: RunnerDetail }>();
const metrics = computed(() => {
  const stats = props.runner.stats;
  return [
    { label: $t('runners.total'), value: stats.total },
    {
      label: $t('runners.successRate'),
      value: stats.success_rate === null ? '—' : stats.success_rate.toFixed(1) + '%',
      hint: $t('runners.successHint')
    },
    { label: $t('runners.failures'), value: stats.failed },
    { label: $t('runners.activeJobs'), value: `${stats.running} / ${stats.queued}` },
    { label: $t('runners.averageDuration'), value: durationText(stats.average_duration_ms) },
    {
      label: $t('runners.lastExecution'),
      value: formatDateTime(stats.last_started_at, 'relative'),
      hint: formatDateTime(stats.last_started_at)
    }
  ];
});
</script>

<template>
  <div class="flex flex-col gap-16px">
    <div class="runner-info">
      <NCard :title="$t('runners.config')" size="small">
        <NDescriptions :column="2" label-placement="top" size="small">
          <NDescriptionsItem :label="$t('runners.name')">{{ runner.name }}</NDescriptionsItem>
          <NDescriptionsItem :label="$t('runners.labels')">{{ runner.labels.join(', ') || '—' }}</NDescriptionsItem>
          <NDescriptionsItem :label="$t('runners.concurrency')">{{ runner.capacity }}</NDescriptionsItem>
          <NDescriptionsItem :label="$t('runners.protocol')">{{ runner.protocol_version }}</NDescriptionsItem>
          <NDescriptionsItem :label="$t('runners.credential')">
            <NSpace align="center" size="small">
              <code>{{ runner.credential.prefix ? runner.credential.prefix + '…' : '—' }}</code>
              <StatusTag
                :kind="statusKindOf('runnerToken', runner.credential.revoked_at ? 'revoked' : 'active')"
                :label="$t(runner.credential.revoked_at ? 'runners.revoked' : 'runners.active')"
              />
            </NSpace>
          </NDescriptionsItem>
          <NDescriptionsItem :label="$t('runners.registered')">
            {{ formatDateTime(runner.created_at) }}
          </NDescriptionsItem>
        </NDescriptions>
      </NCard>
      <NCard :title="$t('runners.runtime')" size="small">
        <NDescriptions :column="1" label-placement="top" size="small">
          <NDescriptionsItem :label="$t('runners.status')">
            <StatusTag
              :kind="statusKindOf('presence', runner.status)"
              :label="$t(runner.status === 'online' ? 'runners.online' : 'runners.offline')"
            />
          </NDescriptionsItem>
          <NDescriptionsItem :label="$t('runners.heartbeat')">
            <time :title="formatDateTime(runner.last_heartbeat_at)" :datetime="runner.last_heartbeat_at">
              {{ formatDateTime(runner.last_heartbeat_at, 'relative') }}
            </time>
          </NDescriptionsItem>
          <NDescriptionsItem :label="$t('runners.isRevoked')">
            {{ $t(runner.revoked_at ? 'runners.yes' : 'runners.no') }}
          </NDescriptionsItem>
        </NDescriptions>
      </NCard>
    </div>
    <div class="runner-metrics">
      <NCard v-for="metric in metrics" :key="metric.label" size="small">
        <div :title="metric.hint">
          <NText depth="3">{{ metric.label }}</NText>
          <div class="mt-6px text-lg font-semibold">{{ metric.value }}</div>
        </div>
      </NCard>
    </div>
  </div>
</template>

<style scoped>
.runner-info,
.runner-metrics {
  display: grid;
  gap: 12px;
  overflow-wrap: anywhere;
}
.runner-info {
  grid-template-columns: minmax(0, 2fr) minmax(0, 1fr);
}
.runner-metrics {
  grid-template-columns: repeat(6, minmax(0, 1fr));
}
@media (max-width: 1250px) {
  .runner-metrics {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }
}
@media (max-width: 720px) {
  .runner-info {
    grid-template-columns: minmax(0, 1fr);
  }
  .runner-metrics {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
</style>
