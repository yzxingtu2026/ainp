import { computed, h } from 'vue';
import type { Component, ComputedRef, VNode } from 'vue';
import type { DataTableBaseColumn } from 'naive-ui';
import { $t } from '@/locales';
import { useAuthStore } from '@/store/modules/auth';
import TableActionsComponent from '@/components/common/table-actions.vue';
import { TABLE_ACTIONS_MAX_VISIBLE, hasTableActionPermission } from '@/components/common/table-actions';
import type { TableAction } from '@/components/common/table-actions';

export type { TableAction, TableActionConfirm, TableActionKind } from '@/components/common/table-actions';
export { TABLE_ACTIONS_MAX_VISIBLE } from '@/components/common/table-actions';

export interface UseTableActionsOptions {
  maxVisible?: number;
  hideWhenEmpty?: boolean;
  width?: number;
}

export interface UseTableActionsResult<R> {
  column: DataTableBaseColumn<R> & { key: 'actions' };
  render: (row: R) => VNode;
  isEmpty: ComputedRef<boolean>;
}

export function useTableActions<R>(
  actions: TableAction<R>[],
  options: UseTableActionsOptions = {}
): UseTableActionsResult<R> {
  const authStore = useAuthStore();
  const maxVisible = options.maxVisible ?? TABLE_ACTIONS_MAX_VISIBLE;
  const hideWhenEmpty = options.hideWhenEmpty ?? true;

  const isEmpty = computed(
    () => hideWhenEmpty && !actions.some(action => hasTableActionPermission(action, authStore.userInfo.buttons))
  );

  function render(row: R): VNode {
    return h(TableActionsComponent as Component, { row, actions, maxVisible });
  }

  const column: DataTableBaseColumn<R> & { key: 'actions' } = {
    key: 'actions',
    get title() {
      return $t('common.operate');
    },
    fixed: 'right',
    width: options.width ?? 180,
    align: 'left',
    render
  };

  return { column, render, isEmpty };
}
