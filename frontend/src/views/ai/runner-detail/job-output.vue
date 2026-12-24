<script setup lang="ts">
import { ref } from 'vue';
import CodeViewer from '@/components/common/code-viewer.vue';
import type { RunnerJob } from '@/service/api/runners';
import { formatDateTime } from '@/utils/datetime';
import { $t } from '@/locales';

defineProps<{ job: RunnerJob }>();
const activeTab = ref('script');
const showCommand = ref(false);
</script>

<template>
  <div class="min-w-0">
    <NSpace>
      <span v-if="job.started_at">{{ $t('runners.startedAt') }} · {{ formatDateTime(job.started_at) }}</span>
      <span v-if="job.finished_at">{{ $t('runners.finishedAt') }} · {{ formatDateTime(job.finished_at) }}</span>
    </NSpace>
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
</template>
