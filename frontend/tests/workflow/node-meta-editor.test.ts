import { mount } from '@vue/test-utils';
import { NButton, NFormItem, NInput } from 'naive-ui';
import { describe, expect, it, vi } from 'vitest';
import NodeMetaEditor from '@/views/ai/workflow-editor/node-meta-editor.vue';
import { nodeDescriptionLimit, nodeNameLimit } from '@/utils/workflow/graph';

vi.mock('@/locales', () => ({ $t: (key: string) => key }));
vi.mock('@iconify/vue', () => ({ Icon: { render: () => null } }));

const NPopover = {
  props: ['show'],
  template:
    '<div class="popover-stub"><slot name="trigger" /><div v-if="show" class="popover-body"><slot /></div></div>'
};
const NTooltip = { template: '<div><slot name="trigger" /><slot /></div>' };
const global = { components: { NButton, NFormItem, NInput, NPopover, NTooltip } };
const props = { nodeId: 'n1', name: '', description: '', fallback: '生成图片' };

describe('node meta editor', () => {
  it('renders a pencil trigger with an accessible edit label and keeps the form closed', () => {
    const wrapper = mount(NodeMetaEditor, { global, props });
    const trigger = wrapper.get('.meta-edit');
    expect(trigger.attributes('aria-label')).toBe('workflow.editNodeMeta');
    expect(wrapper.text()).toContain('workflow.editNodeMeta');
    expect(wrapper.find('.popover-body').exists()).toBe(false);
  });
  it('opens via openDescription, focuses the description textarea and forwards edits with grapheme limits', async () => {
    const wrapper = mount(NodeMetaEditor, { global, props, attachTo: document.body });
    try {
      await wrapper.vm.openDescription!();
      expect(wrapper.find('.popover-body').exists()).toBe(true);
      expect(document.activeElement).toBe(wrapper.get('textarea').element);
      const inputs = wrapper.findAllComponents(NInput);
      expect(inputs[0].props('maxlength')).toBe(nodeNameLimit);
      expect(inputs[0].props('placeholder')).toBe('生成图片');
      expect(inputs[1].props('maxlength')).toBe(nodeDescriptionLimit);
      expect(inputs[0].props('countGraphemes')!('😀')).toBe(1);
      await wrapper.get('.popover-body input').setValue('接单节点');
      expect(wrapper.emitted('update:name')?.at(-1)).toEqual(['接单节点']);
      await wrapper.get('textarea').setValue('接收订单');
      expect(wrapper.emitted('update:description')?.at(-1)).toEqual(['接收订单']);
    } finally {
      wrapper.unmount();
    }
  });
  it('closes on Esc and when the selected node changes', async () => {
    const wrapper = mount(NodeMetaEditor, { global, props });
    await wrapper.vm.openDescription!();
    await wrapper.get('.meta-form').trigger('keydown.esc');
    expect(wrapper.find('.popover-body').exists()).toBe(false);
    await wrapper.vm.openDescription!();
    await wrapper.setProps({ nodeId: 'n2' });
    expect(wrapper.find('.popover-body').exists()).toBe(false);
  });
});
