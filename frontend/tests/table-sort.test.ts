import { describe, expect, it } from 'vitest';
import { ref } from 'vue';
import { toListPageQuery, useTableSort } from '../src/hooks/common/table';

describe('remote table sorting', () => {
  it('cycles through ascending, descending and default order', async () => {
    const columns = ref<NaiveUI.TableColumn<{ username: string }>[]>([
      { key: 'username', title: 'Username', sortField: 'username' }
    ]);
    const received: ReturnType<typeof toListPageQuery>[] = [];
    const { sortableColumns, onUpdateSorter } = useTableSort(columns, sort => {
      received.push(toListPageQuery({ page: 1, pageSize: 20 }, sort));
    });

    expect(sortableColumns.value[0]).toMatchObject({ sorter: 'default', sortOrder: false });
    await onUpdateSorter({ columnKey: 'username', order: 'ascend' });
    expect(sortableColumns.value[0]).toMatchObject({ sortOrder: 'ascend' });
    await onUpdateSorter({ columnKey: 'username', order: 'descend' });
    expect(sortableColumns.value[0]).toMatchObject({ sortOrder: 'descend' });
    await onUpdateSorter({ columnKey: 'username', order: false });
    expect(sortableColumns.value[0]).toMatchObject({ sortOrder: false });
    expect(received).toEqual([
      { page: 1, page_size: 20, sort_by: 'username', sort_dir: 'asc' },
      { page: 1, page_size: 20, sort_by: 'username', sort_dir: 'desc' },
      { page: 1, page_size: 20 }
    ]);
  });
});
