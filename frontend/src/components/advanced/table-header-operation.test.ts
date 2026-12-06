import { mount } from '@vue/test-utils';
import { describe, expect, it } from 'vitest';
import TableColumnSetting from './table-column-setting.vue';
import TableHeaderOperation from './table-header-operation.vue';

describe('table header operation', () => {
  it('keeps column settings available when default actions are hidden', () => {
    const wrapper = mount(TableHeaderOperation, {
      props: { showDefaultActions: false, showRefresh: false, columns: [] },
      global: {
        components: {
          NSpace: { template: '<div><slot /></div>' }
        },
        stubs: {
          NButton: true,
          NPopconfirm: true,
          NDropdown: true,
          NPopover: true,
          'icon-ic-round-plus': true,
          'icon-ic-round-delete': true,
          'icon-mdi-refresh': true,
          'icon-ant-design-setting-outlined': true
        }
      }
    });

    expect(wrapper.findComponent(TableColumnSetting).exists()).toBe(true);
    expect(wrapper.findAll('nbutton-stub')).toHaveLength(0);
  });
});
