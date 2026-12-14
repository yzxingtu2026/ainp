import { nextTick } from 'vue';
import { mount } from '@vue/test-utils';
import { NButton, NForm, NFormItem, NInput, NInputNumber, NPopover, NSwitch, NTag, NTooltip } from 'naive-ui';
import { describe, expect, it, vi } from 'vitest';
import SchemaForm from '@/views/ai/workflow-editor/schema-form.vue';
import EndPanel from '@/views/ai/workflow-editor/end-panel.vue';
import NodeSnapshot from '@/views/ai/workflow-editor/node-snapshot.vue';
import SmartField from '@/views/ai/workflow-editor/smart-field.vue';
import SourceCascade from '@/views/ai/workflow-editor/source-cascade.vue';
import SourceSelect from '@/views/ai/workflow-editor/source-select.vue';

vi.mock('@/locales', () => ({ $t: (key: string) => key }));
vi.mock('@iconify/vue', () => ({ Icon: { render: () => null } }));
const global = { components: { NButton, NForm, NFormItem, NInput, NInputNumber, NPopover, NSwitch, NTag, NTooltip } };
const sources = [
  { key: '$input', label: '运行输入', type: 'object' },
  {
    key: '$nodes/a',
    label: '采集',
    type: 'object',
    children: [{ key: '$nodes/a/output', label: '结果', type: 'string' }]
  }
];
function tooltipContent(form: ReturnType<typeof mount>) {
  const tooltip = form.findComponent(NTooltip);
  return (tooltip.vm.$slots.default?.() ?? []).map(vnode => String(vnode.children)).join('');
}
function edit(form: ReturnType<typeof mount>, value: string, data?: string) {
  const editor = form.get('.template-editor').element;
  editor.textContent = value;
  editor.dispatchEvent(new InputEvent('input', { bubbles: true, data }));
  return nextTick();
}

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
        sources,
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
  it('replaces the three-piece binding controls with one smart row per field', async () => {
    const form = mount(SchemaForm, {
      global,
      props: {
        value: {},
        sources,
        schema: { properties: { name: { type: 'string' } } },
        nodeId: 'sink'
      }
    });
    expect(form.findAll('.binding-line')).toHaveLength(0);
    expect(form.findAll('.source-line')).toHaveLength(0);
    expect(form.findAllComponents(SmartField)).toHaveLength(1);
    expect(form.get('[data-field-key="name"] [data-bind-node]').attributes('data-bind-node')).toBe('sink');
    await edit(form, '你好');
    expect(form.emitted('change')?.at(-1)).toEqual([{ name: '你好' }]);
    await form.get('.smart-pick').trigger('click');
    const cascade = form.findComponent(SourceCascade);
    expect(cascade.exists()).toBe(true);
    expect(cascade.props('options')).toEqual(sources);
    cascade.vm.$emit('select', '$nodes/a/output');
    expect(form.emitted('bind')?.at(-1)).toEqual(['name', '$nodes/a/output']);
  });
  it.each(['@', 'button'])('inserts at the caret via %s, round-trips, and deletes a whole chip', async trigger => {
    const form = mount(SchemaForm, {
      attachTo: document.body,
      global,
      props: { value: { name: '前后' }, sources, schema: { properties: { name: { type: 'string' } } }, nodeId: 'sink' }
    });
    await nextTick();
    const input = form.get<HTMLElement>('.template-editor');
    const element = input.element;
    element.focus();
    if (trigger === '@') element.textContent = '前@后';
    window.getSelection()!.collapse(element.firstChild!, trigger === '@' ? 2 : 1);
    if (trigger === '@') {
      element.dispatchEvent(new InputEvent('input', { data: '@', bubbles: true }));
      await nextTick();
    } else await form.get('.smart-insert').trigger('click');
    form.getComponent(SourceCascade).vm.$emit('select', '$nodes/a/output');
    await nextTick();
    expect(form.emitted('change')?.at(-1)).toEqual([{ name: '前${$nodes/a/output}后' }]);
    expect(form.emitted('bind')).toBeUndefined();
    await form.setProps({ value: { name: '前${$nodes/a/output}后' } });
    expect(element.textContent).toBe('前采集 · 结果后');
    expect(input.get('.template-chip').attributes('contenteditable')).toBe('false');
    expect(input.html()).not.toContain('$nodes');
    await input.trigger('keydown', { key: 'Backspace' });
    expect(form.emitted('change')?.at(-1)).toEqual([{ name: '前后' }]);
    expect(input.find('.template-chip').exists()).toBe(false);
    form.unmount();
  });
  it('canonicalizes typed paths and templates without creating a mapping', async () => {
    const form = mount(SchemaForm, {
      global,
      props: { value: {}, sources, schema: { properties: { name: { type: 'string' } } } }
    });
    await edit(form, '$nodes/采集/output');
    expect(form.emitted('change')).toBeUndefined();
    await form.get('.template-editor').trigger('focusout');
    expect(form.emitted('change')?.at(-1)).toEqual([{ name: '${$nodes/a/output}' }]);
    await edit(form, '结果为${$nodes/采集/output}');
    expect(form.emitted('change')?.at(-1)).toEqual([{ name: '结果为${$nodes/a/output}' }]);
    expect(form.emitted('convert')).toBeUndefined();
    await form.setProps({ value: { name: '失效${$nodes/gone/name}' } });
    expect(form.find('.template-chip.issue').exists()).toBe(true);
    expect(form.text()).toContain('workflow.bindingPathInvalid');
  });
  it('guides unresolved or ambiguous typed paths instead of silently storing them', async () => {
    const form = mount(SchemaForm, {
      global,
      props: { value: {}, sources, schema: { properties: { name: { type: 'string' } } }, nodeId: 'sink' }
    });
    const input = form.get('.template-editor');
    await edit(form, '$nodes/采集/gone');
    await input.trigger('focusout');
    expect(form.text()).toContain('workflow.pathGuidance');
    expect(form.emitted('change')).toBeUndefined();
    expect(form.emitted('convert')).toBeUndefined();
    await edit(form, '你好');
    expect(form.text()).not.toContain('workflow.pathGuidance');
    expect(form.emitted('change')?.at(-1)).toEqual([{ name: '你好' }]);
    const duplicated = [
      ...sources,
      {
        key: '$nodes/b',
        label: '采集',
        type: 'object',
        children: [{ key: '$nodes/b/output', label: '结果', type: 'string' }]
      }
    ];
    await form.setProps({ sources: duplicated });
    await edit(form, '$nodes/采集/output');
    await input.trigger('focusout');
    expect(form.text()).toContain('workflow.pathGuidance');
    expect(form.emitted('convert')).toBeUndefined();
  });
  it('keeps literal path strings unchanged on fields without binding sources', async () => {
    const form = mount(SchemaForm, {
      global,
      props: { value: {}, schema: { properties: { name: { type: 'string' } } } }
    });
    await form.get('input').setValue('$nodes/采集/output');
    expect(form.emitted('change')?.at(-1)).toEqual([{ name: '$nodes/采集/output' }]);
    expect(form.emitted('convert')).toBeUndefined();
  });
  it('keeps the typed @ literal when the cascade closes with Esc', async () => {
    const form = mount(SchemaForm, {
      global,
      props: { value: {}, sources, schema: { properties: { name: { type: 'string' } } }, nodeId: 'sink' }
    });
    const element = form.get('.template-editor').element;
    await edit(form, '@', '@');
    await form.setProps({ value: { name: '@' } });
    const cascade = form.findComponent(SourceCascade);
    expect(cascade.exists()).toBe(true);
    await cascade.trigger('keydown.esc');
    expect(form.findComponent(NPopover).props('show')).toBe(false);
    expect(element.textContent).toBe('@');
    expect(form.emitted('bind')).toBeUndefined();
  });
  it('shows a bound chip with type icon, raw-path tooltip and unbind restoring the literal', async () => {
    const form = mount(SchemaForm, {
      global,
      props: {
        value: { name: '字面值' },
        mapping: { name: '$nodes/a/output' },
        bindings: { name: { label: '采集 · 结果', path: '$nodes/a/output', type: 'string' } },
        sources,
        schema: { properties: { name: { type: 'string' } } },
        nodeId: 'sink'
      }
    });
    expect(form.get('.smart-chip').text()).toBe('采集 · 结果');
    expect(form.find('.smart-editor').exists()).toBe(false);
    expect(tooltipContent(form)).toContain('$nodes/a/output');
    await form.get('.smart-unbind').trigger('click');
    expect(form.emitted('unbind')).toEqual([['name']]);
    await form.setProps({ mapping: {}, bindings: {} });
    expect(form.get('.template-editor').text()).toBe('字面值');
  });
  it('keeps a binding until a second variable is chosen, then converts both in one edit', async () => {
    const form = mount(SchemaForm, {
      global,
      props: {
        value: { name: 'old' },
        mapping: { name: '$nodes/a/output' },
        sources,
        schema: { properties: { name: { type: 'string' } } }
      }
    });
    expect(form.find('.smart-insert').exists()).toBe(false);
    await form.get('.smart-chip').trigger('keydown', { key: '@' });
    expect(form.emitted('unbind')).toBeUndefined();
    form.getComponent(SourceCascade).vm.$emit('select', '$input');
    expect(form.emitted('toTemplate')).toEqual([['name', '${$nodes/a/output}${$input}']]);
  });
  it('limits template controls to string values, including nested fields and HTTP request data', async () => {
    const form = mount(SchemaForm, {
      global,
      props: {
        value: { headers: { Accept: 'type' }, query: { key: 'value' } },
        templateKeys: ['url', 'body', 'headers', 'query'],
        sources,
        schema: {
          properties: {
            url: { type: 'string' },
            body: {},
            method: { type: 'string' },
            headers: { type: 'object' },
            query: { type: 'object' },
            retries: { type: 'integer' }
          }
        }
      }
    });
    expect(form.findAll('.smart-insert')).toHaveLength(4);
    expect(form.find('.smart-pick').exists()).toBe(false);
    await form.setProps({ value: { body: { nested: 'hello ${$nodes/a/output}' } } });
    expect(form.get('[data-field-key="body"] .template-chip').text()).toBe('采集 · 结果');
    await form.setProps({ sources: [] });
    expect(form.find('.smart-insert').exists()).toBe(false);
    const path = mount(SmartField, {
      global,
      props: { value: '', referenceOnly: true, options: sources, spec: { type: 'string' } }
    });
    expect(path.find('.smart-insert').exists()).toBe(false);
    await path.get('input').setValue('$nodes/采集/output');
    await path.get('input').trigger('keydown.enter');
    expect(path.emitted('convert')).toEqual([['$nodes/a/output']]);
  });
  it('warns on binding issues with a localized reason and offers rebind', async () => {
    const form = mount(SchemaForm, {
      global,
      props: {
        value: {},
        mapping: { name: '$nodes/a/gone' },
        bindings: {
          name: { label: '采集 · gone', path: '$nodes/a/gone', type: 'any', issue: 'workflow.bindingFieldMissing' }
        },
        sources,
        schema: { properties: { name: { type: 'string' } } },
        nodeId: 'sink'
      }
    });
    expect(form.get('.smart-bound').classes()).toContain('issue');
    expect(tooltipContent(form)).toContain('workflow.bindingFieldMissing');
    const fix = form.findAllComponents(NButton).find(button => button.text() === 'workflow.bindFix');
    expect(fix).toBeDefined();
    await fix!.trigger('click');
    const cascade = form.findComponent(SourceCascade);
    expect(cascade.exists()).toBe(true);
    cascade.vm.$emit('select', '$nodes/a/output');
    expect(form.emitted('bind')?.at(-1)).toEqual(['name', '$nodes/a/output']);
  });
  it('highlights drawer drop targets and disables binding actions in read-only mode', async () => {
    const form = mount(SchemaForm, {
      global,
      props: {
        value: {},
        mapping: { name: '$input/name' },
        bindings: { name: { label: '运行输入 · name', path: '$input/name', type: 'any' } },
        sources,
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
      sources: [{ key: '$nodes/price', label: '价格', type: 'object' }]
    };
    const panel = mount(EndPanel, { global, props });
    await panel.get('input').setValue('amount');
    expect(panel.emitted('change')?.at(-1)).toEqual([{ mapping: { amount: '$input/total' } }]);
    await panel.setProps({ value: { mapping: { amount: '$input/total' } } });
    expect(panel.get('.source-text').text()).toBe('workflow.bindingPathInvalid');
    panel.getComponent(SourceSelect).vm.$emit('update:value', '$nodes/price');
    expect(panel.emitted('change')?.at(-1)).toEqual([{ mapping: { amount: '$nodes/price' } }]);
    await panel.setProps({ value: { mapping: { amount: '$nodes/price' } } });
    expect(panel.get('.source-text').text()).toBe('价格');
    await panel.setProps({ disabled: true });
    expect(panel.get('input').element.disabled).toBe(true);
    expect((panel.get('.source-trigger').element as HTMLButtonElement).disabled).toBe(true);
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
  it('removes an end mapping row when its source is cleared', () => {
    const panel = mount(EndPanel, {
      global,
      props: {
        value: { mapping: { total: '$input/total' } },
        sources: [{ key: '$input', label: '运行输入', type: 'object' }]
      }
    });
    panel.getComponent(SourceSelect).vm.$emit('update:value', null);
    expect(panel.emitted('change')?.at(-1)).toEqual([{ mapping: {} }]);
  });
  it('groups output fields into cards with icon delete and inline validation', async () => {
    const panel = mount(EndPanel, {
      global,
      props: {
        value: { mapping: { total: '$input/total', amount: '' } },
        sources: [{ key: '$input', label: '运行输入', type: 'object' }],
        invalidFields: ['amount']
      }
    });
    const cards = panel.findAll('.field-card');
    expect(cards).toHaveLength(2);
    expect(cards[0].text()).toContain('workflow.fieldReference');
    expect(cards[0].classes()).not.toContain('invalid');
    expect(cards[1].classes()).toContain('invalid');
    expect(cards[1].get('[role="alert"]').text()).toBe('workflow.iterationOutputInvalid');
    await cards[0].get('input').setValue('amount');
    expect(panel.emitted('change')).toBeUndefined();
    expect(panel.findAll('.field-card')[0].classes()).toContain('invalid');
    expect(panel.findAll('.field-card')[0].get('[role="alert"]').text()).toBe('workflow.eventKeyDuplicate');
    await panel.findAll('.field-card')[0].get('input').setValue('sum');
    expect(panel.emitted('change')?.at(-1)).toEqual([{ mapping: { sum: '$input/total', amount: '' } }]);
    expect(panel.findAll('.field-card')[0].classes()).not.toContain('invalid');
    const remove = panel.findAll('.field-card-head button')[0];
    expect(remove.attributes('aria-label')).toBe('common.delete');
    expect(remove.attributes('title')).toBe('common.delete');
    await remove.trigger('click');
    expect(panel.emitted('change')?.at(-1)).toEqual([{ mapping: { amount: '' } }]);
  });
});
