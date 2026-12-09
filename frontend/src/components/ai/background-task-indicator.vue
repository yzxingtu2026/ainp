<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { useI18n } from 'vue-i18n';
import { fetchAttachment } from '@/service/api';
import { useAttachmentGridThumbs } from '@/hooks/business/attachment';
import { useAiConversationController } from '@/views/ai/workspace/use-workspace';

defineOptions({ name: 'BackgroundTaskIndicator' });

const controller = useAiConversationController();
const { t, te } = useI18n();
const panelOpen = ref(false);
const tasks = controller.backgroundTasks;
const activeCount = computed(
  () => tasks.value.filter(task => task.status === 'queued' || task.status === 'running').length
);
const failedCount = computed(
  () => tasks.value.filter(task => task.status === 'failed' || task.status === 'timed_out').length
);

function attachmentIdOf(task: Api.AI.BackgroundTask) {
  return task.result_ref?.startsWith('attachment:') ? task.result_ref.slice('attachment:'.length) : '';
}

const attachmentMeta = ref<Record<string, Api.Attachment.Item>>({});
watch(
  tasks,
  async list => {
    const ids = list.map(attachmentIdOf).filter(id => id && !attachmentMeta.value[id]);
    if (ids.length === 0) return;
    const results = await Promise.all(
      ids.map(id =>
        fetchAttachment(id)
          .then(({ data }) => data)
          .catch(() => null)
      )
    );
    const next = { ...attachmentMeta.value };
    results.forEach((item, index) => {
      if (item) next[ids[index]] = item;
    });
    attachmentMeta.value = next;
  },
  { immediate: true, deep: true }
);
const thumbItems = computed(() =>
  tasks.value
    .map(attachmentIdOf)
    .filter(id => id && attachmentMeta.value[id])
    .map(id => attachmentMeta.value[id])
);
const { urls } = useAttachmentGridThumbs(thumbItems);

function isActive(task: Api.AI.BackgroundTask) {
  return task.status === 'queued' || task.status === 'running';
}

function errorText(task: Api.AI.BackgroundTask) {
  if (task.safe_summary) return task.safe_summary;
  const category = task.error_category || '';
  const key = category && te(`page.aiWorkspace.taskError.${category}`) ? category : 'fallback';
  return t(`page.aiWorkspace.taskError.${key}`);
}

function elapsedLabel(task: Api.AI.BackgroundTask) {
  const start = Date.parse(task.created_at);
  const end = task.finished_at ? Date.parse(task.finished_at) : Date.now();
  if (Number.isNaN(start) || Number.isNaN(end) || end < start) return '';
  const seconds = Math.round((end - start) / 1000);
  return `${String(Math.floor(seconds / 60)).padStart(2, '0')}:${String(seconds % 60).padStart(2, '0')}`;
}

function locate(task: Api.AI.BackgroundTask) {
  if (!task.run_id) return;
  controller.locateRunMessage(task.run_id);
  panelOpen.value = false;
}
</script>

<template>
  <NPopover v-if="tasks.length" v-model:show="panelOpen" trigger="click" placement="bottom-end" :width="360">
    <template #trigger>
      <button
        type="button"
        class="background-task-indicator"
        :class="{ 'background-task-indicator--active': activeCount > 0 }"
        :aria-label="t('page.aiWorkspace.backgroundTask')"
      >
        <SvgIcon icon="mdi:progress-clock" class="background-task-indicator__icon" />
        <span v-if="activeCount > 0" class="background-task-indicator__badge">{{ activeCount }}</span>
        <span v-else-if="failedCount > 0" class="background-task-indicator__dot" aria-hidden="true" />
      </button>
    </template>
    <div class="background-task-panel">
      <header class="background-task-panel__header">
        <strong>{{ t('page.aiWorkspace.backgroundTask') }}</strong>
        <span>{{ tasks.length }}</span>
      </header>
      <ul class="background-task-panel__list">
        <li v-for="task in tasks" :key="task.id" class="background-task-panel__row">
          <div class="background-task-panel__row-head">
            <span class="background-task-panel__status" :class="`background-task-panel__status--${task.status}`">
              {{ t(`page.aiWorkspace.taskStatus.${task.status}`) }}
            </span>
            <span class="background-task-panel__elapsed">{{ elapsedLabel(task) }}</span>
            <NButton v-if="isActive(task)" size="tiny" quaternary @click="controller.cancelBackgroundTask(task.id)">
              {{ t('page.aiRun.cancel') }}
            </NButton>
          </div>
          <NProgress v-if="isActive(task)" type="line" :percentage="task.progress" :show-indicator="false" />
          <p v-if="task.status === 'failed' || task.status === 'timed_out'" class="background-task-panel__error">
            {{ errorText(task) }}
          </p>
          <div v-if="task.status === 'completed' && attachmentIdOf(task)" class="background-task-panel__result">
            <img v-if="urls[attachmentIdOf(task)]" :src="urls[attachmentIdOf(task)]" alt="" class="background-task-panel__thumb" />
            <SvgIcon v-else icon="mdi:image-outline" class="background-task-panel__thumb-placeholder" />
            <NButton size="tiny" quaternary :disabled="!task.run_id" @click="locate(task)">
              {{ t('page.aiWorkspace.locateMessage') }}
            </NButton>
          </div>
        </li>
      </ul>
    </div>
  </NPopover>
</template>

<style scoped>
.background-task-indicator {
  position: relative;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  border: none;
  border-radius: 8px;
  background: transparent;
  color: rgb(var(--primary-color));
  cursor: pointer;
}
.background-task-indicator:hover {
  background: rgb(var(--primary-color) / 0.1);
}
.background-task-indicator__icon {
  font-size: 18px;
}
.background-task-indicator--active .background-task-indicator__icon {
  animation: background-task-spin 1.6s linear infinite;
}
.background-task-indicator__badge {
  position: absolute;
  top: -2px;
  right: -2px;
  min-width: 14px;
  height: 14px;
  padding: 0 3px;
  border-radius: 7px;
  background: rgb(var(--primary-color));
  color: #fff;
  font-size: 10px;
  line-height: 14px;
  text-align: center;
}
.background-task-indicator__dot {
  position: absolute;
  top: 1px;
  right: 1px;
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: rgb(var(--error-color));
}
@keyframes background-task-spin {
  to {
    transform: rotate(360deg);
  }
}
@media (prefers-reduced-motion: reduce) {
  .background-task-indicator--active .background-task-indicator__icon {
    animation: none;
  }
}
.background-task-panel__header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding-bottom: 8px;
  border-bottom: 1px solid rgb(var(--base-text-color) / 0.12);
  font-size: 13px;
}
.background-task-panel__list {
  max-height: 320px;
  margin: 0;
  padding: 0;
  overflow-y: auto;
  list-style: none;
}
.background-task-panel__row {
  padding: 10px 0;
  border-bottom: 1px solid rgb(var(--base-text-color) / 0.08);
}
.background-task-panel__row:last-child {
  border-bottom: none;
}
.background-task-panel__row-head {
  display: flex;
  align-items: center;
  gap: 8px;
}
.background-task-panel__status {
  font-size: 12.5px;
  font-weight: 600;
}
.background-task-panel__status--failed,
.background-task-panel__status--timed_out {
  color: rgb(var(--error-color));
}
.background-task-panel__status--completed {
  color: rgb(var(--success-color));
}
.background-task-panel__status--queued,
.background-task-panel__status--running {
  color: rgb(var(--primary-color));
}
.background-task-panel__elapsed {
  flex: 1;
  color: rgb(var(--base-text-color) / 0.6);
  font-size: 11.5px;
  font-variant-numeric: tabular-nums;
}
.background-task-panel__error {
  margin: 6px 0 0;
  color: rgb(var(--error-color));
  font-size: 12px;
}
.background-task-panel__result {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 6px;
}
.background-task-panel__thumb {
  width: 40px;
  height: 40px;
  border-radius: 6px;
  object-fit: cover;
}
.background-task-panel__thumb-placeholder {
  width: 40px;
  height: 40px;
  color: rgb(var(--base-text-color) / 0.6);
  font-size: 22px;
}
</style>