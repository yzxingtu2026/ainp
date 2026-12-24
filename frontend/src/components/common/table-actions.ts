export type TableActionKind = 'primary' | 'default' | 'danger';

export interface TableActionConfirm {
  title?: string;
  content?: string;
  i18nKey?: App.I18n.I18nKey;
  positiveText?: string;
  negativeText?: string;
}

export interface TableAction<R> {
  key: string;
  label?: string;
  i18nKey?: App.I18n.I18nKey;
  onClick: (row: R) => void;
  permission?: string;
  kind?: TableActionKind;
  confirm?: TableActionConfirm;
  visible?: (row: R) => boolean;
  disabled?: (row: R) => boolean;
  disabledReason?: (row: R) => string;
}

export const TABLE_ACTIONS_MAX_VISIBLE = 3;

export function hasTableActionPermission<R>(action: TableAction<R>, buttons: string[]) {
  if (!action.permission) return true;
  return buttons.includes(action.permission) || buttons.includes('*');
}

export function filterTableActions<R>(actions: TableAction<R>[], row: R, buttons: string[]) {
  return actions.filter(
    action => hasTableActionPermission(action, buttons) && (!action.visible || action.visible(row))
  );
}

export function splitTableActions<R>(actions: TableAction<R>[], maxVisible: number) {
  if (actions.length <= maxVisible) {
    return { inline: actions, overflow: [] as TableAction<R>[] };
  }
  const inlineCount = Math.max(maxVisible - 1, 0);
  return { inline: actions.slice(0, inlineCount), overflow: actions.slice(inlineCount) };
}
