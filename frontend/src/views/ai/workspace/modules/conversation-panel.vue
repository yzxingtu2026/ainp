<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue';
import DateTimeText from '@/components/common/datetime-text.vue';
import { $t } from '@/locales';
import {
  conversationEarlierDate,
  conversationTime,
  groupConversationsByDay,
  shouldLoadMoreOnScroll,
  type ConversationListStore
} from './conversation-list';

defineOptions({ name: 'WorkspaceConversationPanel' });

const props = defineProps<{
  activeList: ConversationListStore;
  archivedList: ConversationListStore;
  currentId?: string;
}>();
const emit = defineEmits<{
  new: [];
  select: [conversation: Api.AI.Conversation];
  rename: [conversation: Api.AI.Conversation];
  archive: [conversation: Api.AI.Conversation];
  restore: [conversation: Api.AI.Conversation];
  loadMore: [listStatus: 'active' | 'archived'];
}>();

const search = ref('');
const showArchived = ref(false);
const listEl = ref<HTMLElement | null>(null);
const currentStatus = computed<'active' | 'archived'>(() => (showArchived.value ? 'archived' : 'active'));
const currentList = computed(() => (showArchived.value ? props.archivedList : props.activeList));
const visible = computed(() => {
  const source = currentList.value.items;
  const keyword = search.value.trim().toLowerCase();
  return keyword ? source.filter(item => item.title.toLowerCase().includes(keyword)) : source;
});
const groups = computed(() => groupConversationsByDay(visible.value));

function groupLabel(key: 'today' | 'yesterday' | 'earlier') {
  if (key === 'today') return $t('page.aiWorkspace.groupToday');
  if (key === 'yesterday') return $t('page.aiWorkspace.groupYesterday');
  return $t('page.aiWorkspace.groupEarlier');
}

function requestMore() {
  const list = currentList.value;
  if (!list.loaded || list.loading || list.done || list.error) return;
  emit('loadMore', currentStatus.value);
}

function onScroll() {
  const el = listEl.value;
  if (!el) return;
  if (shouldLoadMoreOnScroll(el.scrollTop, el.clientHeight, el.scrollHeight)) requestMore();
}

// 首屏或翻页后内容不足以撑出滚动条时自动补下一页，避免「滚不动就翻不了页」
watch(
  () => [currentList.value.items.length, currentList.value.loading, showArchived.value] as const,
  async () => {
    await nextTick();
    const el = listEl.value;
    if (!el) return;
    if (el.scrollHeight <= el.clientHeight) requestMore();
  },
  { immediate: true }
);
</script>

<template>
  <div class="conversation-panel">
    <div class="conversation-panel__top">
      <NButton type="primary" block @click="emit('new')">
        <template #icon><SvgIcon icon="mdi:plus" /></template>
        {{ $t('page.aiWorkspace.newConversation') }}
      </NButton>
      <NInput v-model:value="search" clearable :placeholder="$t('page.aiWorkspace.searchConversations')">
        <template #prefix><SvgIcon icon="mdi:magnify" /></template>
      </NInput>
      <div class="conversation-panel__tabs">
        <button type="button" :class="{ active: !showArchived }" @click="showArchived = false">
          <span>{{ $t('page.aiWorkspace.recent') }}</span>
          <span v-if="activeList.total > 0" class="conversation-panel__count">{{ activeList.total }}</span>
        </button>
        <button type="button" :class="{ active: showArchived }" @click="showArchived = true">
          <span>{{ $t('page.aiWorkspace.archived') }}</span>
          <span v-if="archivedList.total > 0" class="conversation-panel__count">{{ archivedList.total }}</span>
        </button>
      </div>
    </div>

    <div ref="listEl" class="conversation-panel__list" @scroll.passive="onScroll">
      <NEmpty
        v-if="visible.length === 0 && !currentList.loading"
        size="small"
        :description="showArchived ? $t('page.aiWorkspace.emptyArchived') : $t('page.aiWorkspace.emptyRecent')"
      />
      <template v-for="group in groups" :key="group.key">
        <div class="conversation-panel__group">{{ groupLabel(group.key) }}</div>
        <button
          v-for="item in group.items"
          :key="item.id"
          type="button"
          class="conversation-item"
          :class="{ 'conversation-item--active': currentId === item.id }"
          @click="emit('select', item)"
        >
          <span class="conversation-item__icon"><SvgIcon icon="mdi:message-text-outline" /></span>
          <span class="conversation-item__body">
            <span class="conversation-item__title-row">
              <span class="conversation-item__title" :title="item.title">{{ item.title }}</span>
              <span v-if="group.key === 'earlier'" class="conversation-item__date">
                {{ conversationEarlierDate(item) }}
              </span>
            </span>
            <DateTimeText :value="conversationTime(item)" class="conversation-item__time" />
          </span>
          <NDropdown
            trigger="click"
            :options="
              showArchived
                ? [{ label: $t('page.aiWorkspace.restore'), key: 'restore' }]
                : [
                  { label: $t('page.aiWorkspace.rename'), key: 'rename' },
                  { label: $t('page.aiWorkspace.archive'), key: 'archive' }
                ]
            "
            @select="
              key =>
                key === 'restore'
                  ? emit('restore', item)
                  : key === 'rename'
                    ? emit('rename', item)
                    : emit('archive', item)
            "
          >
            <span class="conversation-item__more" :title="$t('page.aiWorkspace.actions')" @click.stop>
              <SvgIcon icon="mdi:dots-horizontal" />
            </span>
          </NDropdown>
        </button>
      </template>

      <div v-if="currentList.loading" class="conversation-panel__more" role="status">
        <NSpin :size="14" />
        <span>{{ $t('page.aiWorkspace.loadingMore') }}</span>
      </div>
      <button
        v-else-if="currentList.error"
        type="button"
        class="conversation-panel__more conversation-panel__more--retry"
        @click="emit('loadMore', currentStatus)"
      >
        <SvgIcon icon="mdi:refresh" />
        <span>{{ $t('page.aiWorkspace.loadFailedRetry') }}</span>
      </button>
      <div v-else-if="currentList.done && visible.length > 0" class="conversation-panel__more">
        {{ $t('page.aiWorkspace.noMore') }}
      </div>
    </div>
  </div>
</template>

<style scoped>
.conversation-panel {
  height: 100%;
  min-height: 0;
  display: flex;
  flex-direction: column;
  background: rgb(var(--container-bg-color));
}

.conversation-panel__top {
  flex: none;
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 14px 12px 10px;
}

.conversation-panel__tabs {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 4px;
  border: 1px solid rgba(127, 127, 127, 0.14);
  border-radius: 8px;
  background: rgba(127, 127, 127, 0.06);
  padding: 3px;
}

.conversation-panel__tabs button {
  height: 30px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 5px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: rgb(var(--base-text-color) / 0.78);
  font-size: 12.5px;
  cursor: pointer;
  transition:
    background 0.16s ease,
    color 0.16s ease;
}

.conversation-panel__tabs button.active {
  background: rgb(var(--container-bg-color));
  color: rgb(var(--base-text-color));
  box-shadow: 0 1px 4px rgba(25, 31, 46, 0.1);
  font-weight: 600;
}

.conversation-panel__count {
  min-width: 18px;
  height: 16px;
  display: inline-grid;
  place-items: center;
  border-radius: 999px;
  background: rgba(127, 127, 127, 0.14);
  padding: 0 5px;
  font-size: 10.5px;
  font-variant-numeric: tabular-nums;
}

.conversation-panel__tabs button.active .conversation-panel__count {
  background: rgb(var(--primary-color) / 0.14);
  color: rgb(var(--primary-color));
}

.conversation-panel__list {
  min-height: 0;
  flex: 1;
  display: flex;
  flex-direction: column;
  gap: 2px;
  overflow-y: auto;
  padding: 4px 8px 16px;
}

.conversation-panel__group {
  flex: none;
  padding: 10px 10px 4px;
  color: rgba(127, 127, 127, 0.9);
  font-size: 11px;
  font-weight: 600;
  letter-spacing: 0.02em;
}

.conversation-panel__more {
  flex: none;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  padding: 10px 0 4px;
  border: 0;
  background: transparent;
  color: rgba(127, 127, 127, 0.85);
  font-size: 11.5px;
}

.conversation-panel__more--retry {
  cursor: pointer;
  color: rgb(var(--primary-color));
}

.conversation-item {
  position: relative;
  width: 100%;
  min-height: 56px;
  display: flex;
  align-items: center;
  gap: 9px;
  border: 1px solid transparent;
  border-radius: 9px;
  background: transparent;
  padding: 7px 6px 7px 10px;
  color: inherit;
  text-align: left;
  cursor: pointer;
  transition:
    border-color 0.16s ease,
    background 0.16s ease;
}

.conversation-item:hover {
  background: rgba(127, 127, 127, 0.065);
}

.conversation-item--active {
  border-color: rgb(var(--primary-color) / 0.28);
  background: linear-gradient(90deg, rgb(var(--primary-color) / 0.12) 0%, rgb(var(--primary-color) / 0.05) 100%);
  color: rgb(var(--primary-color));
}

.conversation-item__icon {
  width: 28px;
  height: 28px;
  flex: none;
  display: grid;
  place-items: center;
  border-radius: 7px;
  background: rgba(127, 127, 127, 0.08);
  font-size: 15px;
}

.conversation-item--active .conversation-item__icon {
  background: rgb(var(--primary-color) / 0.15);
}

.conversation-item__body {
  min-width: 0;
  flex: 1;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.conversation-item__title {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 13px;
  font-weight: 560;
}

.conversation-item__title-row {
  min-width: 0;
  display: flex;
  align-items: baseline;
  gap: 6px;
}

.conversation-item__date {
  flex: none;
  color: rgba(127, 127, 127, 0.78);
  font-size: 11px;
  font-variant-numeric: tabular-nums;
}

.conversation-item__time {
  color: rgba(127, 127, 127, 0.82);
  font-size: 11px;
  font-variant-numeric: tabular-nums;
}

.conversation-item__more {
  width: 28px;
  height: 28px;
  flex: none;
  display: grid;
  place-items: center;
  border-radius: 6px;
  opacity: 0;
  transition:
    opacity 0.16s ease,
    background 0.16s ease;
}

.conversation-item__more:hover {
  background: rgba(127, 127, 127, 0.14);
}

.conversation-item:hover .conversation-item__more,
.conversation-item--active .conversation-item__more,
.conversation-item__more:focus {
  opacity: 1;
}

@media (hover: none) {
  .conversation-item__more {
    opacity: 0.85;
  }
}

@media (prefers-reduced-motion: reduce) {
  .conversation-panel__tabs button,
  .conversation-item,
  .conversation-item__more {
    transition: none;
  }
}
</style>
