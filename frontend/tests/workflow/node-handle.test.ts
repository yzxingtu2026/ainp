import { mount } from '@vue/test-utils';
import { describe, expect, it, vi } from 'vitest';
import WorkflowNode from '@/views/ai/workflow-editor/workflow-node.vue';

vi.mock('@/locales', () => ({ $t: (key: string) => key }));
vi.mock('@iconify/vue', () => ({
  Icon: { props: ['icon'], template: '<i class="icon-stub" :data-icon="icon" />' }
}));
vi.mock('@xyflow/vue', () => ({
  Handle: {
    props: ['id', 'type', 'position', 'isConnectable'],
    template: '<div class="vue-flow__handle" :data-handleid="id" :data-handletype="type"><slot /></div>'
  },
  NodeToolbar: { template: '<div><slot /></div>' },
  Position: { Left: 'left', Right: 'right', Top: 'top', Bottom: 'bottom' }
}));

const base = { kind: 'branch', title: '分支', selected: false, editable: true };

describe('workflow node handles', () => {
  it('renders hover plus handles with a localized aria-label on every connectable port', () => {
    const wrapper = mount(WorkflowNode, { props: base });
    expect(wrapper.get('article').classes()).toContain('connectable');
    const handles = wrapper.findAll('.vue-flow__handle');
    expect(handles.map(handle => handle.attributes('data-handleid'))).toEqual(['input', 'true', 'false']);
    for (const handle of handles) {
      expect(handle.attributes('aria-label')).toBe('workflow.handleQuickAdd');
      expect(handle.find('.handle-plus').exists()).toBe(true);
      expect(handle.get('.handle-plus').attributes('data-icon')).toBe('mdi:plus');
    }
  });

  it('emits quickAdd with the clicked handle id, type and anchor coordinates', async () => {
    const wrapper = mount(WorkflowNode, { props: base });
    await wrapper.get('[data-handleid="true"]').trigger('pointerdown', { clientX: 10, clientY: 10 });
    await wrapper.get('[data-handleid="true"]').trigger('click', { clientX: 11, clientY: 11 });
    await wrapper.get('[data-handleid="input"]').trigger('click', { clientX: 0, clientY: 0 });
    const events = wrapper.emitted('quickAdd') ?? [];
    expect(events).toHaveLength(2);
    expect(events[0][0]).toMatchObject({ handle: 'true', type: 'source' });
    expect(events[1][0]).toMatchObject({ handle: 'input', type: 'target' });
    expect(typeof (events[0][0] as { x: number }).x).toBe('number');
    expect(typeof (events[0][0] as { y: number }).y).toBe('number');
  });

  it('keeps the default source handle semantics for plain nodes and omits unreachable ports', async () => {
    const action = mount(WorkflowNode, { props: { ...base, kind: 'http' } });
    await action.get('[data-handleid="default"]').trigger('click', { clientX: 0, clientY: 0 });
    expect(action.emitted('quickAdd')?.[0][0]).toMatchObject({ handle: 'default', type: 'source' });
    const trigger = mount(WorkflowNode, { props: { ...base, kind: 'trigger.manual' } });
    expect(trigger.find('[data-handleid="input"]').exists()).toBe(false);
    const end = mount(WorkflowNode, { props: { ...base, kind: 'end' } });
    expect(end.find('[data-handletype="source"]').exists()).toBe(false);
  });

  it('suppresses the plus affordance while a connection drag is in progress', async () => {
    const wrapper = mount(WorkflowNode, { props: { ...base, connecting: true } });
    expect(wrapper.get('article').classes()).not.toContain('connectable');
    await wrapper.get('[data-handleid="true"]').trigger('click', { clientX: 0, clientY: 0 });
    expect(wrapper.emitted('quickAdd')).toBeUndefined();
  });

  it('offers no plus and no popover entry point in read-only mode', async () => {
    const wrapper = mount(WorkflowNode, { props: { ...base, editable: false } });
    expect(wrapper.get('article').classes()).not.toContain('connectable');
    expect(wrapper.find('.handle-plus').exists()).toBe(false);
    await wrapper.get('[data-handleid="true"]').trigger('click', { clientX: 0, clientY: 0 });
    expect(wrapper.emitted('quickAdd')).toBeUndefined();
  });

  it('hides debug controls from the selected read-only node toolbar', () => {
    const wrapper = mount(WorkflowNode, { props: { ...base, selected: true, editable: false } });
    expect(wrapper.find('.node-tools .inspect').exists()).toBe(true);
    expect(wrapper.find('.node-tools .debug').exists()).toBe(false);
  });

  it('ignores clicks that end a connection drag instead of a plain click', async () => {
    const wrapper = mount(WorkflowNode, { props: base });
    const handle = wrapper.get('[data-handleid="false"]');
    await handle.trigger('pointerdown', { clientX: 0, clientY: 0 });
    await handle.trigger('click', { clientX: 40, clientY: 24 });
    expect(wrapper.emitted('quickAdd')).toBeUndefined();
  });
});

it('gives the container a separate body entry and renders loop controls without outgoing handles', () => {
  const loop = mount(WorkflowNode, { props: { ...base, kind: 'iteration' } });
  expect(loop.get('[data-handleid="body-entry"]').attributes('data-handletype')).toBe('source');
  expect(loop.find('[data-handleid="default"]').exists()).toBe(true);
  for (const kind of ['iteration.break', 'iteration.continue']) {
    const wrapper = mount(WorkflowNode, { props: { ...base, kind } });
    expect(wrapper.findAll('[data-handletype="source"]')).toHaveLength(0);
    expect(wrapper.find('[data-handleid="input"]').exists()).toBe(true);
  }
});

it('gives the body entry the same plus affordance and quick-add payload as other handles', async () => {
  const loop = mount(WorkflowNode, { props: { ...base, kind: 'iteration' } });
  const entry = loop.get('[data-handleid="body-entry"]');
  expect(entry.attributes('aria-label')).toBe('workflow.handleQuickAdd');
  expect(entry.get('.handle-plus').attributes('data-icon')).toBe('mdi:plus');
  await entry.trigger('pointerdown', { clientX: 5, clientY: 5 });
  await entry.trigger('click', { clientX: 6, clientY: 6 });
  expect(loop.emitted('quickAdd')?.[0][0]).toMatchObject({ handle: 'body-entry', type: 'source' });
  const readonly = mount(WorkflowNode, { props: { ...base, kind: 'iteration', editable: false } });
  expect(readonly.get('[data-handleid="body-entry"]').find('.handle-plus').exists()).toBe(false);
  await readonly.get('[data-handleid="body-entry"]').trigger('click', { clientX: 0, clientY: 0 });
  expect(readonly.emitted('quickAdd')).toBeUndefined();
});

it('shows the focus toolbar action only on iteration containers and emits focusBody', async () => {
  const loop = mount(WorkflowNode, { props: { ...base, kind: 'iteration', selected: true } });
  const focus = loop.get('.node-tools .focusBody');
  expect(focus.attributes('aria-label')).toBe('workflow.iterationFocus');
  expect(focus.get('.icon-stub').attributes('data-icon')).toBe('mdi:arrow-expand-all');
  await focus.trigger('click');
  expect(loop.emitted('focusBody')).toHaveLength(1);
  const plain = mount(WorkflowNode, { props: { ...base, selected: true } });
  expect(plain.find('.node-tools .focusBody').exists()).toBe(false);
});
