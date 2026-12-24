import { describe, expect, it } from 'vitest';
import { buildAccountExportParams } from './account-export';

describe('account export column selection', () => {
  it('omits an unchecked display name from the export request', () => {
    const columns: NaiveUI.TableColumnCheck[] = [
      { key: 'username', title: '用户名', checked: true, visible: true, fixed: 'unFixed' },
      { key: 'display_name', title: '显示名', checked: true, visible: true, fixed: 'unFixed' },
      { key: 'actions', title: '操作', checked: true, visible: false, fixed: 'right' }
    ];
    columns[1].checked = false;

    const params = buildAccountExportParams({ page: 1, page_size: 20, keyword: 'user01' }, columns, 'csv');
    expect(params).toMatchObject({ keyword: 'user01', format: 'csv', visible_columns: ['username'] });
    expect(params.visible_columns).not.toContain('display_name');
    expect(params.visible_columns).not.toContain('actions');
  });
});
