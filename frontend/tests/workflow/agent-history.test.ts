import { mount } from '@vue/test-utils';
import { expect, it, vi } from 'vitest';
import AgentHistory from '@/views/ai/workflow-editor/agent-history.vue';

vi.mock('@/locales', () => ({
  $t: (key: string, values?: Record<string, unknown>) => (values ? JSON.stringify(values) : key)
}));

it('distinguishes missing meters from a reported zero and renders only public fields', async () => {
  const call = { id: 'one', alias: 'chat', status: 'completed', started_at: '2026-12-15T08:00:00Z', input_tokens: 0 };
  const agent = {
    id: 'analysis-run',
    status: 'completed',
    compactions: 0,
    models: [call],
    steps: [{ index: 1, type: 'tool_execute' as const, status: 'completed', tool_id: 'lookup', arguments: 'PRIVATE' }]
  };
  const wrapper = mount(AgentHistory, { props: { agent }, global: { stubs: { CodeTag: true } } });
  try {
    expect(wrapper.get('details summary').text()).toContain('(1)');
    expect(wrapper.text()).toContain('"input":0');
    expect(wrapper.text()).toContain('"output":"workflow.agentUnknown"');
    expect(wrapper.text()).toContain('"cost":"workflow.agentUnknown"');
    expect(wrapper.text()).toContain('lookup');
    expect(wrapper.text()).not.toContain('PRIVATE');
    await wrapper.setProps({ agent: { id: 'other', status: 'running', compactions: 0 } });
    expect(wrapper.find('details').exists()).toBe(false);
    expect(wrapper.text()).not.toContain('lookup');
  } finally {
    wrapper.unmount();
  }
});
