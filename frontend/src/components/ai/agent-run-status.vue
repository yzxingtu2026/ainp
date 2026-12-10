<script setup lang="ts">
import { computed } from 'vue';
import { useI18n } from 'vue-i18n';
import CodeTag from '@/components/common/code-tag.vue';
import { CODESET_KEYS } from '@/constants/codeset';
import { runTerminalNotice } from './run-terminal-notice';

const props = defineProps<{ run: Api.AI.AgentRun }>();
const emit = defineEmits<{ cancel: []; resume: []; retry: [] }>();
const { t } = useI18n();
const terminalNotice = computed(() => runTerminalNotice(props.run));
const cancellable = computed(() => ['queued', 'running', 'waiting_confirmation', 'paused'].includes(props.run.status));
const retryable = computed(() => props.run.retryable ?? true);
</script>

<template>
  <NSpace align="center" justify="space-between" :wrap="true">
    <NSpace align="center">
      <CodeTag :code-set="CODESET_KEYS.agentRunStatus" :value="run.status" />
      <span class="text-12px text-gray-500">
        {{ t('page.aiRun.progress', { step: run.current_step, model: run.model_calls, tool: run.tool_calls }) }}
      </span>
      <span class="text-12px">
        {{ t('page.aiWorkspace.toolPermissions') }} ·
        {{ t(`page.aiWorkspace.permissionMode.${run.tool_permission_mode || 'ask'}`) }}
      </span>
      <NText v-if="terminalNotice" type="error">
        {{ t(`page.aiRun.terminal.${terminalNotice}`) }}
      </NText>
    </NSpace>
    <NSpace>
      <NButton v-if="cancellable" size="small" @click="emit('cancel')">
        {{ t('page.aiRun.cancel') }}
      </NButton>
      <NButton
        v-if="run.status === 'waiting_confirmation' || run.status === 'paused'"
        size="small"
        type="primary"
        @click="emit('resume')"
      >
        {{ t('page.aiRun.resume') }}
      </NButton>
      <NButton v-if="run.status === 'failed' && retryable" size="small" type="primary" @click="emit('retry')">
        {{ t('page.aiRun.retry') }}
      </NButton>
    </NSpace>
  </NSpace>
</template>
