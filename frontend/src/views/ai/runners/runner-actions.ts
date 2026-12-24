import { ref } from 'vue';
import type { TableAction } from '@/hooks/common/table-actions';
import { $t } from '@/locales';
import { deleteRunner, forceOffline } from '@/service/api/runners';
import type { Runner } from '@/service/api/runners';
import { generateIdempotencyKey } from '@/utils/idempotency';

export function useRunnerActions(
  afterDisconnect: (id: string) => void | Promise<void>,
  afterDelete: (id: string) => void | Promise<void>
): TableAction<Runner>[] {
  async function disconnect(id: string) {
    const { error } = await forceOffline(id);
    if (!error) await afterDisconnect(id);
  }
  const deleting = ref(new Set<string>());
  async function removeRunner(row: Runner) {
    if (row.status === 'online' || deleting.value.has(row.id)) return;
    deleting.value.add(row.id);
    try {
      const { error } = await deleteRunner(
        row.id,
        generateIdempotencyKey('operations.runner_delete', { id: row.id, intent: crypto.randomUUID() })
      );
      if (error) return;
      await afterDelete(row.id);
    } finally {
      deleting.value.delete(row.id);
    }
  }
  return [
    {
      key: 'disconnect',
      i18nKey: 'runners.disconnect',
      kind: 'danger',
      permission: 'operations.runner_force_offline',
      visible: row => !row.revoked_at,
      confirm: {
        i18nKey: 'runners.disconnectConfirm',
        get positiveText() {
          return $t('common.confirm');
        }
      },
      onClick: row => {
        void disconnect(row.id);
      }
    },
    {
      key: 'delete',
      i18nKey: 'common.delete',
      kind: 'danger',
      permission: 'operations.runner_delete',
      disabled: row => row.status === 'online' || deleting.value.has(row.id),
      disabledReason: row => (row.status === 'online' ? $t('runners.deleteOnlineHint') : ''),
      confirm: { i18nKey: 'runners.deleteConfirm' },
      onClick: row => {
        void removeRunner(row);
      }
    }
  ];
}
