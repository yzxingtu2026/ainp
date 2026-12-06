// @vitest-environment happy-dom

import { mount } from '@vue/test-utils';
import { describe, expect, it, vi } from 'vitest';
import ReasoningPanel from './reasoning-panel.vue';

vi.mock('@/locales', () => ({ $t: (key: string) => key }));

describe('ReasoningPanel', () => {
  it('expands during reasoning, folds when the answer starts, and lets history reopen', async () => {
    const wrapper = mount(ReasoningPanel, { props: { text: '先分析', live: true } });
    expect(wrapper.text()).toContain('先分析');
    await wrapper.setProps({ live: false });
    expect(wrapper.text()).not.toContain('先分析');
    expect(wrapper.text()).toContain('chat.reasoningComplete');
    await wrapper.get('button').trigger('click');
    expect(wrapper.text()).toContain('先分析');
    wrapper.unmount();

    const history = mount(ReasoningPanel, { props: { text: '历史思考' } });
    expect(history.text()).not.toContain('历史思考');
    history.unmount();
  });
});
