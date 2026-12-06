import { describe, expect, it } from 'vitest';
import { mount, flushPromises } from '@vue/test-utils';
import { NConfigProvider, NDataTable } from 'naive-ui';
import { defineComponent, h, ref } from 'vue';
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
    const wrapper = mount(
      defineComponent({
        render: () =>
          h(NConfigProvider, null, {
            default: () =>
              h(NDataTable, {
                columns: sortableColumns.value,
                data: [{ username: 'alice' }],
                remote: true,
                'onUpdate:sorter': onUpdateSorter
              })
          })
      })
    );
    const header = wrapper.get('th.n-data-table-th--sortable');

    expect(sortableColumns.value[0]).toMatchObject({ sorter: 'default', sortOrder: false });
    await header.trigger('click');
    await flushPromises();
    expect(sortableColumns.value[0]).toMatchObject({ sortOrder: 'ascend' });
    await header.trigger('click');
    await flushPromises();
    expect(sortableColumns.value[0]).toMatchObject({ sortOrder: 'descend' });
    await header.trigger('click');
    await flushPromises();
    expect(sortableColumns.value[0]).toMatchObject({ sortOrder: false });
    expect(received).toEqual([
      { page: 1, page_size: 20, sort_by: 'username', sort_dir: 'asc' },
      { page: 1, page_size: 20, sort_by: 'username', sort_dir: 'desc' },
      { page: 1, page_size: 20 }
    ]);
    wrapper.unmount();
  });
});
