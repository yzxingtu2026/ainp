<script setup lang="ts">
import { computed } from 'vue';
import type { AgentExecution } from '@/service/api/workflows';
import { $t } from '@/locales';
import { formatDateTime } from '@/utils/datetime';
import { debugDuration } from '@/utils/workflow/node-debug';
import { motionDuration } from '@/utils/workflow/run-motion';
import CodeTag from '@/components/common/code-tag.vue';

const props = defineProps<{ agent: AgentExecution }>();
const toolCalls = computed(() => props.agent.steps?.filter(step => step.type === 'tool_execute').length ?? 0);
</script>

<template>
  <section class="agent-history">
    <h4>{{ $t('workflow.agentExecution') }}</h4>
    <CodeTag code-set="ai.agent_run_status" :value="agent.status" />
    <code>{{ agent.id }}</code>
    <small v-if="toolCalls">{{ $t('page.aiWorkspace.toolCalls') }} ({{ toolCalls }})</small>
    <small v-if="agent.compactions">{{ $t('workflow.agentCompactions', { count: agent.compactions }) }}</small>
    <ol v-if="agent.steps?.length">
      <li v-for="step in agent.steps" :key="step.index">
        {{ $t(step.type === 'model' ? 'workflow.agentModelStep' : 'workflow.agentToolStep') }}
        {{ step.tool_id }}
        <CodeTag code-set="ai.agent_step_status" :value="step.status" />
        <small>
          {{ formatDateTime(step.started_at) }} {{ motionDuration(debugDuration(step.started_at, step.finished_at)) }}
        </small>
      </li>
    </ol>
    <details v-if="agent.models?.length">
      <summary>{{ $t('workflow.agentLedger') }} ({{ agent.models.length }})</summary>
      <ol>
        <li v-for="call in agent.models" :key="call.id">
          <strong>{{ call.alias }}</strong>
          <CodeTag v-if="call.status !== 'unknown'" code-set="ai.agent_step_status" :value="call.status" />
          <small v-else>{{ $t('workflow.agentUnknown') }}</small>
          {{ formatDateTime(call.started_at) }}
          {{ motionDuration(debugDuration(call.started_at, call.finished_at)) }}
          <small>
            {{
              $t('workflow.agentMeters', {
                input: call.input_tokens ?? $t('workflow.agentUnknown'),
                output: call.output_tokens ?? $t('workflow.agentUnknown'),
                cost: call.cost_usd ?? $t('workflow.agentUnknown')
              })
            }}
          </small>
        </li>
      </ol>
    </details>
  </section>
</template>

<style scoped>
.agent-history {
  overflow-wrap: anywhere;
}
.agent-history code,
.agent-history small {
  margin-inline-start: 0.5em;
}
.agent-history ol {
  padding-inline-start: 1.5em;
}
.agent-history li {
  margin-block: 0.4em;
}
.agent-history summary {
  cursor: pointer;
}
</style>
