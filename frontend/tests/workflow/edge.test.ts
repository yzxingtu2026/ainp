import { defineComponent, h, nextTick } from 'vue';
import { mount } from '@vue/test-utils';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Position } from '@xyflow/vue';
import WorkflowEdge from '@/views/ai/workflow-editor/workflow-edge.vue';

vi.mock('@/locales', () => ({ $t: (key: string) => key }));
vi.mock('@xyflow/vue', () => ({
  BaseEdge: {
    props: ['id', 'path', 'interactionWidth', 'markerEnd'],
    template: '<path :id="id" :d="path" :marker-end="markerEnd" class="vue-flow__edge-path" />'
  },
  EdgeLabelRenderer: { template: '<div class="edge-labels"><slot /></div>' },
  getBezierPath: ({
    sourceX,
    sourceY,
    targetX,
    targetY
  }: {
    sourceX: number;
    sourceY: number;
    targetX: number;
    targetY: number;
  }) => [
    `M ${sourceX},${sourceY} C ${sourceX},${sourceY} ${targetX},${targetY} ${targetX},${targetY}`,
    (sourceX + targetX) / 2,
    (sourceY + targetY) / 2
  ],
  Position: { Left: 'left', Right: 'right', Top: 'top', Bottom: 'bottom' }
}));

const base = {
  id: 'edge-0',
  sourceX: 0,
  sourceY: 0,
  targetX: 100,
  targetY: 40,
  sourcePosition: Position.Right,
  targetPosition: Position.Left,
  editable: true
};

describe('workflow edge', () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it('stays plain until hovered, then thickens and reveals the midpoint remove button', async () => {
    const wrapper = mount(WorkflowEdge, { props: base });
    expect(wrapper.find('.edge-remove').exists()).toBe(false);
    expect(wrapper.get('path').classes()).not.toContain('active');
    await wrapper.get('g').trigger('pointerenter');
    expect(wrapper.get('path').classes()).toContain('active');
    const button = wrapper.get('.edge-remove');
    expect(button.attributes('title')).toBe('workflow.edgeRemove');
    expect(button.attributes('aria-label')).toBe('workflow.edgeRemove');
    expect(button.attributes('style')).toContain('translate(50px, 20px)');
    expect(button.text()).toBe('×');
  });

  it('points a state-colored arrow at the target and retracts the path so the handle dot stays visible', async () => {
    const wrapper = mount(WorkflowEdge, { props: base });
    const path = wrapper.get('path');
    expect(path.attributes('marker-end')).toBe('url(#wf-arrow)');
    expect(path.attributes('d')).toContain('90,40');
    await wrapper.get('g').trigger('pointerenter');
    expect(wrapper.get('path').attributes('marker-end')).toBe('url(#wf-arrow-active)');
    const readonly = mount(WorkflowEdge, { props: { ...base, editable: false } });
    expect(readonly.get('path').attributes('marker-end')).toBe('url(#wf-arrow)');
  });

  it('keeps the midpoint remove button on the full-geometry midpoint despite the retracted path', async () => {
    const wrapper = mount(WorkflowEdge, { props: { ...base, selected: true } });
    expect(wrapper.get('path').attributes('d')).toContain('90,40');
    expect(wrapper.get('.edge-remove').attributes('style')).toContain('translate(50px, 20px)');
    expect(wrapper.get('path').attributes('marker-end')).toBe('url(#wf-arrow-active)');
  });

  it('gives the running gradient flow path its own arrow marker', () => {
    const wrapper = mount(WorkflowEdge, { props: { ...base, activeFlow: true } });
    const flow = wrapper.get('.wf-edge-flow');
    expect(flow.attributes('marker-end')).toBe('url(#wf-arrow-flow)');
    expect(flow.attributes('d')).toContain('90,40');
    expect(flow.attributes('stroke')).toBe('url(#wf-edge-grad-edge-0)');
  });

  it('marks a selected edge active with the remove button', () => {
    const wrapper = mount(WorkflowEdge, { props: { ...base, selected: true } });
    expect(wrapper.get('path').classes()).toContain('active');
    expect(wrapper.find('.edge-remove').exists()).toBe(true);
  });

  it('never offers the button when read-only or while connecting', async () => {
    const readonly = mount(WorkflowEdge, { props: { ...base, editable: false, selected: true } });
    await readonly.get('g').trigger('pointerenter');
    expect(readonly.find('.edge-remove').exists()).toBe(false);
    expect(readonly.get('path').classes()).toContain('active');
    const connecting = mount(WorkflowEdge, { props: { ...base, connecting: true, selected: true } });
    expect(connecting.find('.edge-remove').exists()).toBe(false);
  });

  it('emits remove without letting the click or pointerdown reach the canvas', async () => {
    const canvasClick = vi.fn();
    const canvasPointerdown = vi.fn();
    const remove = vi.fn();
    const host = defineComponent({
      setup: () => () =>
        h('div', { onClick: canvasClick, onPointerdown: canvasPointerdown }, [
          h(WorkflowEdge, { ...base, selected: true, onRemove: remove })
        ])
    });
    const wrapper = mount(host);
    const button = wrapper.get('.edge-remove');
    await button.trigger('pointerdown');
    await button.trigger('click');
    expect(remove).toHaveBeenCalledWith('edge-0');
    expect(canvasClick).not.toHaveBeenCalled();
    expect(canvasPointerdown).not.toHaveBeenCalled();
  });

  it('keeps the button alive while the pointer travels from the path to the button', async () => {
    vi.useFakeTimers();
    const wrapper = mount(WorkflowEdge, { props: base });
    await wrapper.get('g').trigger('pointerenter');
    await wrapper.get('g').trigger('pointerleave');
    await wrapper.get('.edge-remove').trigger('pointerenter');
    vi.advanceTimersByTime(200);
    await nextTick();
    expect(wrapper.find('.edge-remove').exists()).toBe(true);
    await wrapper.get('.edge-remove').trigger('pointerleave');
    vi.advanceTimersByTime(200);
    await nextTick();
    expect(wrapper.find('.edge-remove').exists()).toBe(false);
    expect(wrapper.get('path').classes()).not.toContain('active');
  });
});
