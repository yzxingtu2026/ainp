import { mount } from '@vue/test-utils';
import { NButton, NForm, NFormItem, NInput, NInputNumber, NSwitch, NTag } from 'naive-ui';
import { describe, expect, it, vi } from 'vitest';
import SchemaForm from '@/views/ai/workflow-editor/schema-form.vue';
import EndPanel from '@/views/ai/workflow-editor/end-panel.vue';
import AppSelect from '@/components/common/app-select.vue';
import NodeSnapshot from '@/views/ai/workflow-editor/node-snapshot.vue';

vi.mock('@/locales', () => ({ $t: (key: string) => key }));
vi.mock('@iconify/vue', () => ({ Icon: { render: () => null } }));
const global = { components: { NButton, NForm, NFormItem, NInput, NInputNumber, NSwitch, NTag } };
describe('workflow schema rendering', () => {
  it('renders schema controls, Chinese titles, structured complex editors and emits exact integer input', async () => {
    const form = mount(SchemaForm, {
      global,
      props: {
        value: {},
        schema: {
          properties: {
            name: { type: 'string', title: '联系人' },
            amount: { type: 'integer', description: 'Item count' },
            flag: { type: 'boolean' },
            mode: { enum: ['a', 'b'] },
            options: { type: 'object' },
            tags: { type: 'array' }
          }
        }
      }
    });
    expect(form.text()).toContain('联系人');
    expect(form.text()).toContain('amount');
    expect(form.text()).toContain('Item count');
    expect(form.findAll('textarea')).toHaveLength(0);
    expect(form.findAll('.complex')).toHaveLength(2);
    expect(form.text()).toContain('workflow.structured');
    await form.find('input[inputmode="numeric"]').setValue('9007199254740993');
    expect(form.emitted('change')?.at(-1)).toEqual([{ amount: 9007199254740993n }]);
  });
  it('keeps bound fields out of value editing and marks required missing fields', () => {
    const form = mount(SchemaForm, {
      global,
      props: {
        value: {},
        mapping: { payload: '$nodes/a/output' },
        sources: [{ label: 'a.output', value: '$nodes/a/output' }],
        schema: {
          properties: { payload: { type: 'object' }, name: { type: 'string' } },
          required: ['name']
        }
      }
    });
    expect(form.findAll('.complex')).toHaveLength(0);
    const items = form.findAllComponents(NFormItem);
    expect(items.find(item => item.props('label') === 'name')?.props('validationStatus')).toBe('error');
    expect(items.find(item => item.props('label') === 'payload')?.props('validationStatus')).toBeUndefined();
  });
  it('shows binding chips with issue state and emits bind/unbind while keeping the source select', async () => {
    const form = mount(SchemaForm, {
      global,
      props: {
        value: {},
        mapping: { payload: '$nodes/a/gone', name: '$input/name' },
        bindings: {
          payload: { label: 'A · gone', issue: 'workflow.bindingFieldMissing' },
          name: { label: '$input · name' }
        },
        sources: [{ label: 'a.gone', value: '$nodes/a/gone' }],
        schema: { properties: { payload: { type: 'object' }, name: { type: 'string' } } },
        nodeId: 'sink'
      }
    });
    const chips = form.findAllComponents(NTag);
    expect(chips).toHaveLength(2);
    expect(chips[0].props('type')).toBe('error');
    expect(chips[0].text()).toBe('A · gone');
    expect(chips[1].props('type')).toBe('info');
    expect(form.findAll('.source-select')).toHaveLength(2);
    expect(form.get('[data-field-key="payload"] [data-bind-node]').attributes('data-bind-node')).toBe('sink');
    const buttons = form.findAllComponents(NButton);
    const fix = buttons.find(button => button.text() === 'workflow.bindFix');
    expect(fix).toBeDefined();
    await fix!.trigger('click');
    expect(form.emitted('bind')?.at(-1)?.[0]).toBe('payload');
    const unbinds = buttons.filter(button => button.text() === 'workflow.unbind');
    expect(unbinds).toHaveLength(2);
    await unbinds[0].trigger('click');
    expect(form.emitted('unbind')).toEqual([['payload']]);
    const binds = buttons.filter(button => button.text() === 'workflow.bind');
    expect(binds).toHaveLength(2);
    await binds[1].trigger('click');
    expect(form.emitted('bind')?.at(-1)?.[0]).toBe('name');
  });
  it('highlights drawer drop targets and disables binding actions in read-only mode', async () => {
    const form = mount(SchemaForm, {
      global,
      props: {
        value: {},
        mapping: { name: '$input/name' },
        bindings: { name: { label: '$input · name' } },
        sources: [{ label: '$input', value: '$input' }],
        schema: { properties: { name: { type: 'string' } } },
        nodeId: 'sink',
        dragActive: true,
        dropTarget: { key: 'name', valid: false }
      }
    });
    expect(form.get('.field-drop').classes()).toContain('drop-bad');
    await form.setProps({ dropTarget: { key: 'name', valid: true } });
    expect(form.get('.field-drop').classes()).toContain('drop-ok');
    await form.setProps({ disabled: true, dragActive: false, dropTarget: null });
    expect(form.findAllComponents(NButton).every(button => button.props('disabled'))).toBe(true);
  });
  it('edits output field names and sources and disables changes in read-only mode', async () => {
    const props = {
      value: { mapping: { total: '$input/total' } },
      sources: [{ label: 'Price', value: '$nodes/price' }]
    };
    const panel = mount(EndPanel, { global, props });
    await panel.get('input').setValue('amount');
    expect(panel.emitted('change')?.at(-1)).toEqual([{ mapping: { amount: '$input/total' } }]);
    await panel.setProps({ value: { mapping: { amount: '$input/total' } } });
    panel.getComponent(AppSelect).vm.$emit('update:value', '$nodes/price', null);
    expect(panel.emitted('change')?.at(-1)).toEqual([{ mapping: { amount: '$nodes/price' } }]);
    await panel.setProps({ disabled: true });
    expect(panel.get('input').element.disabled).toBe(true);
    expect(panel.findAllComponents(NButton).every(button => button.props('disabled'))).toBe(true);
  });
  it('renders output titles and falls back to the original field key', () => {
    const view = mount(NodeSnapshot, {
      props: {
        record: {
          id: 'r',
          node_id: 'n',
          status: 'succeeded',
          started_at: '',
          input_json: {},
          output_json: { amount: 1, other: 2 }
        },
        output: { properties: { amount: { title: '金额' }, other: { description: 'Legacy output' } } }
      },
      global: {
        stubs: {
          CodeTag: true,
          NAlert: true,
          NSpace: { template: '<div><slot /></div>' },
          NTag: true,
          NButton: { template: '<button><slot /></button>' }
        }
      }
    });
    expect(view.findAll('.tree-name').map(x => x.text())).toEqual(['金额', 'other']);
    expect(view.findAll('.tree-label').map(el => el.attributes('title'))).toContain('Legacy output');
  });
});
