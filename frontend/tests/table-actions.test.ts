import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { mount } from '@vue/test-utils';
import type { VueWrapper } from '@vue/test-utils';
import { nextTick } from 'vue';
import { NButton, NDropdown, NPopconfirm } from 'naive-ui';
import TableActions from '@/components/common/table-actions.vue';
import { useTableActions } from '@/hooks/common/table-actions';
import type { TableAction } from '@/hooks/common/table-actions';
import { useAuthStore } from '@/store/modules/auth';

vi.mock('@/locales', () => ({ $t: (key: string) => key.split('.').pop() }));
vi.mock('@/store/modules/auth', async () => {
  const { reactive } = await import('vue');
  const authState = reactive({ userInfo: { buttons: [] as string[] } });
  return { useAuthStore: () => authState };
});

interface Row {
  id: string;
  status: string;
}

const row: Row = { id: 'r1', status: 'enabled' };
const mounted: VueWrapper[] = [];

const TypedTableActions = TableActions as unknown as new () => {
  $props: { row: Row; actions: TableAction<Row>[]; maxVisible?: number };
};

function mountActions(actions: TableAction<Row>[], props: Record<string, unknown> = {}) {
  const wrapper = mount(TypedTableActions, {
    props: { row, actions, ...props },
    global: { stubs: { SvgIcon: true } }
  });
  mounted.push(wrapper);
  return wrapper;
}

beforeEach(() => {
  useAuthStore().userInfo.buttons = ['*'];
});

afterEach(() => {
  mounted.splice(0).forEach(wrapper => wrapper.unmount());
});

describe('permission gate', () => {
  it('does not render actions whose permission is missing', () => {
    useAuthStore().userInfo.buttons = ['model:update'];
    const wrapper = mountActions([
      { key: 'edit', label: '编辑', permission: 'model:update', onClick: vi.fn() },
      { key: 'delete', label: '删除', permission: 'model:delete', onClick: vi.fn() },
      { key: 'view', label: '查看', onClick: vi.fn() }
    ]);
    const labels = wrapper.findAllComponents(NButton).map(button => button.text());
    expect(labels).toEqual(['编辑', '查看']);
  });

  it('supports the wildcard permission and reacts to auth changes', async () => {
    useAuthStore().userInfo.buttons = [];
    const wrapper = mountActions([{ key: 'edit', label: '编辑', permission: 'model:update', onClick: vi.fn() }]);
    expect(wrapper.find('.table-actions').exists()).toBe(false);
    useAuthStore().userInfo.buttons = ['*'];
    await nextTick();
    expect(wrapper.findAllComponents(NButton)).toHaveLength(1);
  });
});

describe('row-level visibility', () => {
  it('filters actions with visible(row) per row', () => {
    const wrapper = mountActions([
      { key: 'disable', label: '停用', visible: current => current.status === 'enabled', onClick: vi.fn() },
      { key: 'enable', label: '启用', visible: current => current.status !== 'enabled', onClick: vi.fn() }
    ]);
    expect(wrapper.findAllComponents(NButton).map(button => button.text())).toEqual(['停用']);
  });

  it('renders nothing when every action is filtered out for the row', () => {
    const wrapper = mountActions([{ key: 'edit', label: '编辑', visible: () => false, onClick: vi.fn() }]);
    expect(wrapper.find('.table-actions').exists()).toBe(false);
  });
});

describe('danger confirmation', () => {
  it('requires Popconfirm confirmation before running a danger action', async () => {
    const onClick = vi.fn();
    const wrapper = mountActions([{ key: 'delete', label: '删除', kind: 'danger', onClick }]);
    const button = wrapper.findComponent(NButton);
    expect(button.props('text')).toBe(true);
    expect(button.props('type')).toBe('error');

    await button.trigger('click');
    expect(onClick).not.toHaveBeenCalled();

    const popconfirm = wrapper.findComponent(NPopconfirm);
    expect(popconfirm.props('positiveButtonProps')).toMatchObject({ type: 'error' });
    popconfirm.vm.$emit('positive-click');
    expect(onClick).toHaveBeenCalledWith(row);
  });

  it('does not run the danger action on negative click', async () => {
    const onClick = vi.fn();
    const wrapper = mountActions([{ key: 'delete', label: '删除', kind: 'danger', onClick }]);
    await wrapper.findComponent(NButton).trigger('click');
    wrapper.findComponent(NPopconfirm).vm.$emit('negative-click');
    expect(onClick).not.toHaveBeenCalled();
  });

  it('supports confirm content overrides and i18n defaults', async () => {
    const wrapper = mountActions([
      { key: 'delete', label: '删除', kind: 'danger', confirm: { i18nKey: 'aiModel.deleteConfirm' }, onClick: vi.fn() }
    ]);
    const popconfirm = wrapper.findComponent(NPopconfirm);
    expect(popconfirm.props('positiveText')).toBe('delete');
    expect(popconfirm.props('negativeText')).toBe('cancel');
    await wrapper.findComponent(NButton).trigger('click');
    await nextTick();
    expect(document.body.textContent).toContain('deleteConfirm');
  });
});

describe('overflow threshold', () => {
  function fourActions(deleteClick = vi.fn(), aliasClick = vi.fn()) {
    const actions: TableAction<Row>[] = [
      { key: 'edit', label: '编辑', onClick: vi.fn() },
      { key: 'alias', label: '绑定别名', onClick: aliasClick },
      { key: 'toggle', label: '停用', onClick: vi.fn() },
      { key: 'delete', label: '删除', kind: 'danger', onClick: deleteClick }
    ];
    return { actions, deleteClick, aliasClick };
  }

  it('keeps all actions inline when count equals maxVisible', () => {
    const wrapper = mountActions(fourActions().actions.slice(0, 3));
    expect(wrapper.findAllComponents(NButton)).toHaveLength(3);
    expect(wrapper.findComponent(NDropdown).exists()).toBe(false);
  });

  it('collapses overflow into the more dropdown beyond maxVisible', () => {
    const wrapper = mountActions(fourActions().actions);
    const buttons = wrapper.findAllComponents(NButton);
    expect(buttons.map(button => button.text())).toEqual(['编辑', '绑定别名', '']);
    const dropdown = wrapper.findComponent(NDropdown);
    expect(dropdown.exists()).toBe(true);
    const options = dropdown.props('options') as Array<{ key: string }>;
    expect(options.map(option => option.key)).toEqual(['toggle', 'delete']);
  });

  it('respects a custom maxVisible threshold', () => {
    const wrapper = mountActions(fourActions().actions, { maxVisible: 4 });
    expect(wrapper.findAllComponents(NButton)).toHaveLength(4);
    expect(wrapper.findComponent(NDropdown).exists()).toBe(false);
  });

  it('runs normal overflow actions directly on select', async () => {
    const { actions, aliasClick } = fourActions();
    actions.splice(0, 1);
    const wrapper = mountActions([
      { key: 'edit', label: '编辑', onClick: vi.fn() },
      { key: 'alias', label: '绑定别名', onClick: aliasClick },
      { key: 'toggle', label: '停用', onClick: vi.fn() },
      { key: 'detail', label: '详情', onClick: aliasClick }
    ]);
    const dropdown = wrapper.findComponent(NDropdown);
    dropdown.vm.$emit('select', 'detail');
    expect(aliasClick).toHaveBeenCalledWith(row);
  });

  it('wraps the overflow trigger in a DOM element so the confirm popover anchors to it', () => {
    const { actions } = fourActions();
    const wrapper = mountActions(actions);
    expect(wrapper.find('.table-actions__more-trigger .table-actions__more').exists()).toBe(true);
  });

  it('renders overflow danger options in red and confirms before running', async () => {
    const { actions, deleteClick } = fourActions();
    const wrapper = mountActions(actions);
    const dropdown = wrapper.findComponent(NDropdown);
    const options = dropdown.props('options') as Array<{ key: string; label: unknown }>;
    const dangerOption = options.find(option => option.key === 'delete');
    expect(typeof dangerOption?.label).toBe('function');
    const labelVNode = (dangerOption!.label as () => { props?: { style?: { color?: string } } })();
    expect(labelVNode.props?.style?.color).toBeTruthy();

    dropdown.vm.$emit('select', 'delete');
    await nextTick();
    expect(deleteClick).not.toHaveBeenCalled();
    const popconfirm = wrapper.findComponent(NPopconfirm);
    expect(popconfirm.props('show')).toBe(true);

    popconfirm.vm.$emit('positive-click');
    expect(deleteClick).toHaveBeenCalledWith(row);
    await nextTick();
    expect(popconfirm.props('show')).toBe(false);
  });

  it('cancels the overflow danger confirmation without running', async () => {
    const { actions, deleteClick } = fourActions();
    const wrapper = mountActions(actions);
    wrapper.findComponent(NDropdown).vm.$emit('select', 'delete');
    await nextTick();
    const popconfirm = wrapper.findComponent(NPopconfirm);
    popconfirm.vm.$emit('negative-click');
    await nextTick();
    expect(deleteClick).not.toHaveBeenCalled();
    expect(popconfirm.props('show')).toBe(false);
  });
});

describe('labels and disabled', () => {
  it('resolves i18nKey labels and prefers explicit label', () => {
    const wrapper = mountActions([
      { key: 'edit', i18nKey: 'common.edit', onClick: vi.fn() },
      { key: 'custom', label: '自定义', i18nKey: 'common.edit', onClick: vi.fn() },
      { key: 'fallback', onClick: vi.fn() }
    ]);
    expect(wrapper.findAllComponents(NButton).map(button => button.text())).toEqual(['edit', '自定义', 'fallback']);
  });

  it('disables inline actions per row and blocks clicks', async () => {
    const onClick = vi.fn();
    const wrapper = mountActions([{ key: 'edit', label: '编辑', disabled: current => current.id === 'r1', onClick }]);
    const button = wrapper.findComponent(NButton);
    expect(button.props('disabled')).toBe(true);
    await button.trigger('click');
    expect(onClick).not.toHaveBeenCalled();
  });

  it('disables overflow options per row and blocks select', () => {
    const onClick = vi.fn();
    const wrapper = mountActions([
      { key: 'edit', label: '编辑', onClick: vi.fn() },
      { key: 'alias', label: '绑定别名', onClick: vi.fn() },
      { key: 'toggle', label: '停用', onClick: vi.fn() },
      { key: 'detail', label: '详情', disabled: () => true, onClick }
    ]);
    const dropdown = wrapper.findComponent(NDropdown);
    const options = dropdown.props('options') as Array<{ key: string; disabled: boolean }>;
    expect(options.find(option => option.key === 'detail')?.disabled).toBe(true);
    dropdown.vm.$emit('select', 'detail');
    expect(onClick).not.toHaveBeenCalled();
  });
});

describe('useTableActions column factory', () => {
  it('produces the standard actions column contract', () => {
    const { column, render } = useTableActions<Row>([{ key: 'edit', label: '编辑', onClick: vi.fn() }]);
    expect(column).toMatchObject({ key: 'actions', fixed: 'right', width: 180, align: 'left' });
    expect((column as { title: string }).title).toBe('operate');
    expect(render(row)).toBeTruthy();
  });

  it('hides the column when no action passes the permission gate by default', async () => {
    useAuthStore().userInfo.buttons = [];
    const { isEmpty } = useTableActions<Row>([
      { key: 'edit', label: '编辑', permission: 'model:update', onClick: vi.fn() }
    ]);
    expect(isEmpty.value).toBe(true);
    useAuthStore().userInfo.buttons = ['model:update'];
    await nextTick();
    expect(isEmpty.value).toBe(false);
  });

  it('keeps an empty placeholder column when hideWhenEmpty is false', () => {
    useAuthStore().userInfo.buttons = [];
    const { isEmpty } = useTableActions<Row>(
      [{ key: 'edit', label: '编辑', permission: 'model:update', onClick: vi.fn() }],
      { hideWhenEmpty: false }
    );
    expect(isEmpty.value).toBe(false);
  });

  it('ignores row-level visibility for column emptiness and honors width option', () => {
    const { column, isEmpty } = useTableActions<Row>(
      [{ key: 'edit', label: '编辑', visible: () => false, onClick: vi.fn() }],
      { width: 240 }
    );
    expect(isEmpty.value).toBe(false);
    expect((column as { width: number }).width).toBe(240);
  });
});
