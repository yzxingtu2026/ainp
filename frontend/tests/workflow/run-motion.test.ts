import { mount } from '@vue/test-utils';
import { Position } from '@xyflow/vue';
import { expect, it, vi } from 'vitest';
import WorkflowNode from '@/views/ai/workflow-editor/workflow-node.vue';
import WorkflowEdge from '@/views/ai/workflow-editor/workflow-edge.vue';

vi.mock('@xyflow/vue', () => ({
  Handle: { template: '<i />' },
  NodeToolbar: { template: '<div><slot /></div>' },
  EdgeLabelRenderer: { template: '<div><slot /></div>' },
  Position: { Left: 'left', Right: 'right', Top: 'top', Bottom: 'bottom' },
  BaseEdge: { props: ['id', 'path', 'markerEnd'], template: '<path class="base-edge" :d="path" />' },
  getBezierPath: () => ['M0,0 C10,0 10,10 20,10', 10, 5]
}));
vi.mock('@iconify/vue', () => ({ Icon: { props: ['icon'], template: '<svg :data-icon="icon" />' } }));
vi.mock('@/locales', () => ({ $t: (key: string) => key }));

const base = { kind: 'action', title: 'Step', summary: '', selected: false, editable: true };

it('renders motion badges with status classes, hover title and the inspect shortcut', async () => {
  const cases = [
    ['running', '.wf-spinner'],
    ['queued', '.wf-dot'],
    ['succeeded', '[data-icon="mdi:check"]'],
    ['failed', '[data-icon="mdi:close"]'],
    ['skipped', '[data-icon="mdi:slash-forward"]'],
    ['cancelled', '[data-icon="mdi:minus"]']
  ] as const;
  for (const [motion, marker] of cases) {
    const wrapper = mount(WorkflowNode, { props: { ...base, motion, duration: 1234 } });
    expect(wrapper.find('.workflow-node').classes()).toContain('wf-' + motion);
    const badge = wrapper.get('.wf-badge');
    expect(badge.classes()).toContain(motion);
    expect(badge.find(marker).exists()).toBe(true);
    expect(badge.attributes('title')).toContain('workflow.status' + motion[0].toUpperCase() + motion.slice(1));
    await badge.trigger('click');
    expect(wrapper.emitted('inspect')).toHaveLength(1);
    wrapper.unmount();
  }
  const succeeded = mount(WorkflowNode, { props: { ...base, motion: 'succeeded', duration: 1234 } });
  expect(succeeded.get('.wf-badge').attributes('title')).toBe('workflow.statusSucceeded · 1.2 s');
  succeeded.unmount();
  const idle = mount(WorkflowNode, { props: base });
  expect(idle.find('.wf-badge').exists()).toBe(false);
  expect(idle.find('.workflow-node').classes().some(name => name.startsWith('wf-'))).toBe(false);
  idle.unmount();
});

it('overlays an animated gradient dash only on active edges', () => {
  const props = {
    id: 'e1',
    sourceX: 0,
    sourceY: 0,
    targetX: 100,
    targetY: 50,
    sourcePosition: Position.Right,
    targetPosition: Position.Left
  };
  const active = mount(WorkflowEdge, { props: { ...props, activeFlow: true } });
  expect(active.get('.wf-edge-flow').attributes('stroke')).toBe('url(#wf-edge-grad-e1)');
  expect(active.get('linearGradient').attributes('id')).toBe('wf-edge-grad-e1');
  expect(active.findAll('stop')).toHaveLength(2);
  active.unmount();
  const idle = mount(WorkflowEdge, { props });
  expect(idle.find('.wf-edge-flow').exists()).toBe(false);
  expect(idle.find('.base-edge').exists()).toBe(true);
  idle.unmount();
});
