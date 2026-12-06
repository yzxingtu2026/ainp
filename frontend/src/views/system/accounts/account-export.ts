export function buildAccountExportParams(
  query: Api.Account.ListParams,
  columns: NaiveUI.TableColumnCheck[],
  format: string
): Api.Account.ListParams & { format: string; visible_columns: string[] } {
  return {
    ...query,
    format,
    visible_columns: columns.filter(column => column.checked && column.visible).map(column => column.key)
  };
}
