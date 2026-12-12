import { mount } from '@vue/test-utils';
import { NTooltip } from 'naive-ui';
import { describe, expect, it, vi } from 'vitest';
import NodeCardFields from '@/views/ai/workflow-editor/node-card-fields.vue';
import OutputSchemaTree from '@/views/ai/workflow-editor/output-schema-tree.vue';
import WorkflowNode from '@/views/ai/workflow-editor/workflow-node.vue';
import type { CardInputRow, CardOutputRow } from '@/views/ai/workflow-editor/card-fields';

vi.mock('@/locales', () => ({
  $t: (key: string, named?: Record<string, unknown>) => (named ? key + ':' + String(named.count) : key)
}));
vi.mock('@iconify/vue', () => ({ Icon: { render: () => null } }));
vi.mock('@xyflow/vue', () => ({
  Handle: { props: ['id', 'type'], template: '<i class="handle" :data-id="id" />' },
  NodeToolbar: { template: '<div><slot /></div>' },
  Position: { Left: 'left', Right: 'right' }
}));
vi.mock('@/components/common/code-tag.vue', () => ({ default: { render: () => null } }));

const global = { components: { NTooltip } };
const inputs: CardInputRow[] = Array.from({ length: 7 }, (_, index) => ({
  key: 'f' + index,
  label: '字段' + index,
  required: index === 0,
  ...(index === 1 ? { binding: { path: '$nodes/start/data', label: '手动触发 · 数据' } } : {}),
  ...(index === 2 ? { badge: '{…}' } : {}),
  ...(index === 3 ? { preview: 'Alice' } : {})
}));
const outputs: CardOutputRow[] = [
  { key: 'ok', label: '是否成功', type: 'boolean', path: '$nodes/echo/ok', help: 'ok · boolean' }
];

describe('node card fields', () => {
  it('caps input rows at five with a +N more entry and emits locate for hidden fields', async () => {
    const wrapper = mount(NodeCardFields, { global, props: { inputs, outputs } });
    const rows = wrapper.findAll('.field-row');
    expect(rows).toHaveLength(5);
    expect(wrapper.get('.field-more').text()).toBe('workflow.cardMore:2');
    expect(wrapper.get('.binding-chip').text()).toBe('手动触发 · 数据');
    expect(wrapper.get('.type-badge').text()).toBe('{…}');
    expect(wrapper.text()).toContain('Alice');
    expect(wrapper.text()).toContain('workflow.unset');
    await rows[0].trigger('click');
    expect(wrapper.emitted('locate')?.at(-1)).toEqual(['f0']);
    await wrapper.get('.field-more').trigger('click');
    expect(wrapper.emitted('locate')?.at(-1)).toEqual(['f5']);
  });
  it('emits copy with the value path when an output row is clicked', async () => {
    const wrapper = mount(NodeCardFields, { global, props: { inputs: [], outputs } });
    expect(wrapper.find('.card-inputs').exists()).toBe(false);
    expect(wrapper.get('.output-name').text()).toBe('是否成功');
    await wrapper.get('.output-row').trigger('click');
    expect(wrapper.emitted('copy')).toEqual([['$nodes/echo/ok']]);
  });
  it('shows a generic output label without a schema', () => {
    const wrapper = mount(NodeCardFields, {
      global,
      props: { inputs: [], outputs: [{ key: '', label: '', type: 'any', path: '$nodes/gate' }] }
    });
    expect(wrapper.get('.output-name').text()).toBe('workflow.cardOutput');
  });
  it('marks broken bindings, emits fix/unbind/bind and starts drag from the output port', async () => {
    const rows: CardInputRow[] = [
      {
        key: 'text',
        label: '文本',
        required: true,
        bindable: true,
        binding: { path: '$nodes/echo/gone', label: '回声 · gone', issue: 'workflow.bindingFieldMissing' }
      },
      { key: 'note', label: '备注', required: false, bindable: true }
    ];
    const wrapper = mount(NodeCardFields, {
      global,
      props: { inputs: rows, outputs, nodeId: 'sink', editable: true }
    });
    const chip = wrapper.get('.binding-chip');
    expect(chip.classes()).toContain('error');
    expect(chip.attributes('title')).toBe('workflow.bindingFieldMissing');
    expect(wrapper.get('.field-row').attributes('data-bind-node')).toBe('sink');
    expect(wrapper.get('.field-row').attributes('data-bind-key')).toBe('text');
    const actions = wrapper.findAll('.row-action');
    expect(actions).toHaveLength(3);
    await actions[0].trigger('click');
    expect(wrapper.emitted('bind')?.at(-1)?.[0]).toBe('text');
    await actions[1].trigger('click');
    expect(wrapper.emitted('unbind')).toEqual([['text']]);
    await actions[2].trigger('click');
    expect(wrapper.emitted('bind')?.at(-1)?.[0]).toBe('note');
    expect(wrapper.emitted('locate')).toBeUndefined();
    await wrapper.get('.port-dot').trigger('pointerdown');
    expect(wrapper.emitted('bindStart')?.at(-1)?.[0]).toBe('$nodes/echo/ok');
    expect(wrapper.emitted('copy')).toBeUndefined();
  });
  it('highlights valid and forbidden drop targets and hides binding actions when read-only', async () => {
    const rows: CardInputRow[] = [{ key: 'text', label: '文本', required: true, bindable: true }];
    const wrapper = mount(NodeCardFields, {
      global,
      props: {
        inputs: rows,
        outputs,
        nodeId: 'sink',
        editable: true,
        dragActive: true,
        dropTarget: { key: 'text', valid: true }
      }
    });
    expect(wrapper.get('.field-row').classes()).toContain('drop-ok');
    await wrapper.setProps({ dropTarget: { key: 'text', valid: false } });
    expect(wrapper.get('.field-row').classes()).toContain('drop-bad');
    await wrapper.setProps({ editable: false, dragActive: false, dropTarget: null });
    expect(wrapper.findAll('.row-action')).toHaveLength(0);
    expect(wrapper.get('.port-dot').classes()).not.toContain('draggable');
  });
});

describe('output schema tree', () => {
  const schema = {
    type: 'object',
    properties: {
      data: {
        title: '数据',
        type: 'object',
        properties: { 'a/b': { title: '结果', type: 'integer' } }
      },
      ok: { type: 'boolean' }
    }
  };
  it('expands nested fields and copies their value paths', async () => {
    const wrapper = mount(OutputSchemaTree, { global, props: { schema, nodeId: 'echo' } });
    expect(wrapper.findAll('.tree-row')).toHaveLength(2);
    expect(wrapper.text()).toContain('数据');
    await wrapper.get('.tree-toggle').trigger('click');
    expect(wrapper.findAll('.tree-row')).toHaveLength(3);
    const nested = wrapper.findAll('.tree-label')[1];
    expect(nested.text()).toContain('结果');
    await nested.trigger('click');
    expect(wrapper.emitted('copy')).toEqual([['$nodes/echo/data/a~1b']]);
    await wrapper.get('.tree-toggle').trigger('click');
    expect(wrapper.findAll('.tree-row')).toHaveLength(2);
  });
  it('renders a generic row without a schema and reserves the binding action slot', () => {
    const wrapper = mount(OutputSchemaTree, {
      global,
      props: { schema: null, nodeId: 'gate' },
      slots: { action: '<em class="bind-slot">bind</em>' }
    });
    expect(wrapper.findAll('.tree-row')).toHaveLength(1);
    expect(wrapper.get('.tree-name').text()).toBe('workflow.cardOutput');
    expect(wrapper.get('.bind-slot').text()).toBe('bind');
  });
});

describe('workflow node card', () => {
  const props = { kind: 'action', title: '回声', description: '执行回声', selected: false, editable: true };
  it('commits an inline title with Enter and cancels with Escape', async () => {
    const wrapper = mount(WorkflowNode, { props });
    await wrapper.get('.node-title').trigger('dblclick');
    const input = wrapper.get('input');
    expect(input.attributes('maxlength')).toBe('80');
    await input.setValue('已重命名');
    await input.trigger('keydown.enter');
    expect(wrapper.emitted('rename')).toEqual([['已重命名']]);
    await wrapper.get('.node-title').trigger('dblclick');
    await wrapper.get('input').setValue('取消此更改');
    await wrapper.get('input').trigger('keydown.esc');
    expect(wrapper.emitted('rename')).toHaveLength(1);
    expect(wrapper.find('input').exists()).toBe(false);
    await wrapper.setProps({ editable: false });
    await wrapper.get('.node-title').trigger('dblclick');
    expect(wrapper.find('input').exists()).toBe(false);
  });
  it('selects the right-clicked card and shares commands with the five toolbar buttons', async () => {
    const dropdown = {
      props: ['options'],
      emits: ['select'],
      template: `<ul><li v-for="o in options" :key="o.key"><button :disabled="o.disabled" @click="$emit('select', o.key)">{{ o.label }}</button></li></ul>`
    };
    const wrapper = mount(WorkflowNode, { props, global: { stubs: { NDropdown: dropdown } } });
    expect(wrapper.find('[role="toolbar"]').exists()).toBe(false);
    await wrapper.get('article').trigger('contextmenu');
    expect(wrapper.emitted('select')).toHaveLength(1);
    await wrapper.setProps({ selected: true });
    const items = wrapper.findAll('li button');
    expect(items.at(-1)!.text()).toMatch(/workflow.deleteNode.*Delete/);
    expect(items[2].text()).toContain('⌘D');
    await items[2].trigger('click');
    expect(wrapper.emitted('duplicate')).toHaveLength(1);
    const buttons = wrapper.findAll('[role="toolbar"] button');
    expect(buttons).toHaveLength(5);
    await buttons[1].trigger('click');
    await buttons[2].trigger('click');
    await buttons[3].trigger('click');
    expect(wrapper.emitted('debug')).toHaveLength(1);
    expect(wrapper.emitted('duplicate')).toHaveLength(2);
    expect(wrapper.emitted('remove')).toHaveLength(1);
    await buttons[4].trigger('click');
    expect(wrapper.findAll('li button').map(b => b.text())).toEqual([
      'workflow.renameNode',
      'workflow.editDescription',
      'workflow.copyNodeId'
    ]);
    await wrapper.findAll('li button')[2].trigger('click');
    expect(wrapper.emitted('copyId')).toHaveLength(1);
  });
  it('renders the fields slot inside the default card and widens it', () => {
    const wrapper = mount(WorkflowNode, {
      props: { ...props, wide: true },
      slots: { fields: '<div class="rows">rows</div>' }
    });
    expect(wrapper.get('article').classes()).toContain('wide');
    expect(wrapper.get('header').text()).toContain('回声');
    expect(wrapper.get('.rows').text()).toBe('rows');
  });
  it('keeps custom cards untouched and branch handles intact', () => {
    const custom = mount(WorkflowNode, {
      props,
      slots: { default: '<strong class="custom">custom</strong>', fields: '<div class="rows">rows</div>' }
    });
    expect(custom.find('header').exists()).toBe(false);
    expect(custom.get('.custom').text()).toBe('custom');
    expect(custom.get('article').classes()).not.toContain('wide');
    const branch = mount(WorkflowNode, { props: { ...props, kind: 'branch' } });
    expect(branch.get('.port.yes').text()).toBe('workflow.branchMatch');
    expect(branch.get('.port.no').text()).toBe('workflow.branchNoMatch');
    expect(branch.findAll('.handle').map(handle => handle.attributes('data-id'))).toEqual(['input', 'true', 'false']);
  });
  it('exposes the inspector entry on default and custom cards', async () => {
    const wrapper = mount(WorkflowNode, { props: { ...props, selected: true } });
    await wrapper.get('.inspect').trigger('click');
    expect(wrapper.emitted('inspect')).toHaveLength(1);
    const custom = mount(WorkflowNode, {
      props: { ...props, selected: true },
      slots: { default: '<strong class="custom">custom</strong>' }
    });
    await custom.get('.inspect').trigger('click');
    expect(custom.emitted('inspect')).toHaveLength(1);
  });
});
