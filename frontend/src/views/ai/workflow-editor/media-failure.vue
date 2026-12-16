<script setup lang="ts">
import { computed } from 'vue';
import { $t } from '@/locales';
import type { Snapshot } from '@/service/api/workflows';
const props = defineProps<{ record: Snapshot; title?: string; target?: string }>();
const emit = defineEmits<{ locate: [id: string] }>();
const failure = computed(() => props.record.media_failure);
const details = computed(() => {
  const f = failure.value;
  return [
    f?.category,
    f?.stage,
    f?.http_status && 'HTTP ' + f.http_status,
    f?.provider_code,
    f?.parameter,
    f?.provider_request_id && 'request_id=' + f.provider_request_id,
    f?.trace_id && 'trace_id=' + f.trace_id,
    'node_run_id=' + props.record.id
  ]
    .filter(Boolean)
    .join(' · ');
});
</script>

<template>
  <section class="media-failure" role="alert">
    <strong>{{ title || $t('workflow.mediaCause') }}</strong>
    <span v-if="failure?.model">· {{ $t('workflow.mediaModel', { name: failure.model }) }}</span>
    <p v-if="failure">
      {{ failure.size?.replace('x', ' × ') ?? failure.parameter }} {{ failure.reason }} {{ failure.suggestion }}
      <span v-if="failure.recommended">
        {{ $t('workflow.mediaUseSize', { size: failure.recommended.replace('x', ' × ') }) }}
      </span>
    </p>
    <p v-else>{{ $t('workflow.mediaUnknown') }}</p>
    <button v-if="target" type="button" @click="emit('locate', target)">{{ $t('workflow.mediaLocate') }}</button>
    <details>
      <summary>{{ $t('workflow.mediaDetails') }}</summary>
      <code>{{ details }}</code>
    </details>
  </section>
</template>

<style scoped>
.media-failure {
  overflow-wrap: anywhere;
  line-height: 1.55;
  padding: 8px 12px;
  border-radius: 8px;
  border-left: 3px solid rgb(var(--error-color));
  background: rgb(var(--error-color) / 7%);
}
p {
  margin: 4px 0;
}
details,
button {
  display: inline-block;
  font-size: 12px;
  margin-right: 12px;
}
button {
  color: rgb(var(--primary-color));
  font-weight: 600;
}
summary {
  cursor: pointer;
}
code {
  white-space: normal;
}
</style>
