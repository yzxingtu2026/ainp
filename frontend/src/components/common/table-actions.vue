<script setup lang="ts" generic="R">
import { computed, h, ref } from 'vue';
import { NButton, NDropdown, NPopconfirm, NTooltip, useThemeVars } from 'naive-ui';
import type { DropdownOption } from 'naive-ui';
import { $t } from '@/locales';
import { useAuthStore } from '@/store/modules/auth';
import { TABLE_ACTIONS_MAX_VISIBLE, filterTableActions, splitTableActions } from './table-actions';
import type { TableAction } from './table-actions';

defineOptions({ name: 'TableActions' });

const props = withDefaults(
  defineProps<{
    row: R;
    actions: TableAction<R>[];
    maxVisible?: number;
  }>(),
  { maxVisible: TABLE_ACTIONS_MAX_VISIBLE }
);

const authStore = useAuthStore();
const themeVars = useThemeVars();

const visibleActions = computed(() => filterTableActions(props.actions, props.row, authStore.userInfo.buttons));
const layout = computed(() => splitTableActions(visibleActions.value, props.maxVisible));

const dropdownShow = ref(false);
const pendingDanger = ref<TableAction<R> | null>(null);
const overflowConfirmShow = computed(() => Boolean(pendingDanger.value));

const dropdownOptions = computed<DropdownOption[]>(() =>
  layout.value.overflow.map(action => ({
    key: action.key,
    disabled: actionDisabled(action),
    label:
      action.kind === 'danger'
        ? () => h('span', { style: { color: themeVars.value.errorColor } }, actionLabel(action))
        : actionLabel(action)
  }))
);

function actionLabel(action: TableAction<R>) {
  if (action.label) return action.label;
  if (action.i18nKey) return $t(action.i18nKey);
  return action.key;
}

function actionDisabled(action: TableAction<R>) {
  return Boolean(action.disabled?.(props.row));
}

function disabledReason(action: TableAction<R>) {
  return actionDisabled(action) ? action.disabledReason?.(props.row) || '' : '';
}

function buttonType(action: TableAction<R>) {
  if (action.kind === 'primary') return 'primary';
  if (action.kind === 'danger') return 'error';
  return 'default';
}

function confirmContent(action: TableAction<R>) {
  if (action.confirm?.content) return action.confirm.content;
  if (action.confirm?.i18nKey) return $t(action.confirm.i18nKey);
  return $t('common.confirmDelete');
}

function confirmPositiveText(action: TableAction<R>) {
  return action.confirm?.positiveText ?? $t('common.delete');
}

function confirmNegativeText(action: TableAction<R>) {
  return action.confirm?.negativeText ?? $t('common.cancel');
}

function runAction(action: TableAction<R>) {
  if (actionDisabled(action)) return;
  action.onClick(props.row);
}

function toggleDropdown() {
  pendingDanger.value = null;
  dropdownShow.value = !dropdownShow.value;
}

function handleSelect(key: string | number) {
  dropdownShow.value = false;
  const action = layout.value.overflow.find(item => item.key === key);
  if (!action || actionDisabled(action)) return;
  if (action.kind === 'danger') {
    pendingDanger.value = action;
    return;
  }
  action.onClick(props.row);
}

function confirmPendingDanger() {
  const action = pendingDanger.value;
  pendingDanger.value = null;
  if (action) runAction(action);
}

function cancelPendingDanger() {
  pendingDanger.value = null;
}
</script>

<template>
  <div v-if="visibleActions.length" class="table-actions">
    <template v-for="(action, index) in layout.inline" :key="action.key">
      <span v-if="index > 0" class="table-actions__divider" />
      <NTooltip :disabled="!disabledReason(action)">
        <template #trigger>
          <span class="table-actions__item" :tabindex="disabledReason(action) ? 0 : undefined">
            <NPopconfirm
              v-if="action.kind === 'danger'"
              :positive-text="confirmPositiveText(action)"
              :negative-text="confirmNegativeText(action)"
              :positive-button-props="{ type: 'error' }"
              @positive-click="runAction(action)"
            >
              <template #trigger>
                <NButton text :type="buttonType(action)" :disabled="actionDisabled(action)" class="table-actions__link">
                  {{ actionLabel(action) }}
                </NButton>
              </template>
              <div v-if="action.confirm?.title" class="table-actions__confirm-title">{{ action.confirm.title }}</div>
              {{ confirmContent(action) }}
            </NPopconfirm>
            <NButton
              v-else
              text
              :type="buttonType(action)"
              :disabled="actionDisabled(action)"
              class="table-actions__link"
              @click="runAction(action)"
            >
              {{ actionLabel(action) }}
            </NButton>
          </span>
        </template>
        {{ disabledReason(action) }}
      </NTooltip>
    </template>
    <template v-if="layout.overflow.length">
      <span v-if="layout.inline.length" class="table-actions__divider" />
      <NPopconfirm
        :show="overflowConfirmShow"
        trigger="manual"
        :positive-text="pendingDanger ? confirmPositiveText(pendingDanger) : ''"
        :negative-text="pendingDanger ? confirmNegativeText(pendingDanger) : ''"
        :positive-button-props="{ type: 'error' }"
        @positive-click="confirmPendingDanger"
        @negative-click="cancelPendingDanger"
        @clickoutside="cancelPendingDanger"
      >
        <template #trigger>
          <span class="table-actions__more-trigger">
            <NDropdown
              trigger="manual"
              :show="dropdownShow"
              :options="dropdownOptions"
              @select="handleSelect"
              @clickoutside="dropdownShow = false"
            >
              <NButton
                text
                class="table-actions__link table-actions__more"
                :aria-label="$t('common.more')"
                @click="toggleDropdown"
              >
                <SvgIcon icon="mdi:dots-horizontal" />
              </NButton>
            </NDropdown>
          </span>
        </template>
        <template v-if="pendingDanger">
          <div v-if="pendingDanger.confirm?.title" class="table-actions__confirm-title">
            {{ pendingDanger.confirm.title }}
          </div>
          {{ confirmContent(pendingDanger) }}
        </template>
      </NPopconfirm>
    </template>
  </div>
</template>

<style scoped>
.table-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}
.table-actions__divider {
  flex-shrink: 0;
  width: 1px;
  height: 14px;
  background-color: v-bind('themeVars.dividerColor');
}
.table-actions__item,
.table-actions__more-trigger {
  display: inline-flex;
  align-items: center;
}
.table-actions__confirm-title {
  font-weight: 500;
  margin-bottom: 4px;
}
.table-actions :deep(.n-button:focus-visible) {
  outline: 2px solid v-bind('themeVars.primaryColor');
  outline-offset: 2px;
  border-radius: 2px;
}
</style>
