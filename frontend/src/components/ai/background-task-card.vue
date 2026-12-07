<script setup lang="ts">
import { computed } from 'vue';
import { useI18n } from 'vue-i18n';

const props = defineProps<{ task: Api.AI.BackgroundTask }>();
const emit = defineEmits<{ cancel: [id: string] }>();
const { t } = useI18n();
const active = computed(() => props.task.status === 'queued' || props.task.status === 'running');
const attachmentId = computed(() =>
  props.task.result_ref?.startsWith('attachment:') ? props.task.result_ref.slice('attachment:'.length) : ''
);
</script>

<template>
  <section class="background-task-card" :aria-label="t('page.aiWorkspace.backgroundTask')">
    <div class="background-task-card__header">
      <strong>{{ t('page.aiWorkspace.backgroundTask') }}</strong>
      <span>{{ t(`page.aiWorkspace.taskStatus.${task.status}`) }}</span>
    </div>
    <NProgress v-if="active" type="line" :percentage="task.progress" :show-indicator="true" />
    <p v-if="task.safe_summary">{{ task.safe_summary }}</p>
    <div class="background-task-card__actions">
      <NButton v-if="active" size="small" @click="emit('cancel', task.id)">
        {{ t('page.aiRun.cancel') }}
      </NButton>
      <NButton v-if="attachmentId" size="small" tag="a" :href="`/system/attachments?download=${encodeURIComponent(attachmentId)}`">
        {{ t('page.aiWorkspace.viewTaskResult') }}
      </NButton>
    </div>
  </section>
</template>

<style scoped>
.background-task-card {
  max-width: 600px;
  margin: 10px auto;
  padding: 12px 14px;
  border: 1px solid rgb(var(--primary-color) / 0.22);
  border-radius: 12px;
  background: rgb(var(--container-bg-color));
}
.background-task-card__header, .background-task-card__actions {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}
.background-task-card p { margin: 8px 0; }
.background-task-card__actions { justify-content: flex-end; margin-top: 8px; }
</style>
