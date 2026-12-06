// @vitest-environment happy-dom

import { mount } from '@vue/test-utils';
import { describe, expect, it, vi } from 'vitest';
import ContextUsageGauge from '../src/components/ai/context-usage-gauge.vue';

vi.mock('@/locales', () => ({ $t: (key: string) => key }));

const popover = {
  props: ['show'],
  emits: ['update:show'],
  template:
    '<div><div @click="$emit(\'update:show\', !show)"><slot name="trigger" /></div><div v-if="show"><slot /></div></div>'
};

describe('ContextUsageGauge', () => {
  it('shows the estimated percentage, warns at 85%, and closes details with Escape', async () => {
    const wrapper = mount(ContextUsageGauge, {
      props: { usedTokens: 3700, contextWindow: 10000 },
      global: { stubs: { NPopover: popover } }
    });
    expect(wrapper.get('button').text()).toBe('37%');
    expect(wrapper.get('button').classes()).not.toContain('context-gauge--warning');
    await wrapper.setProps({ usedTokens: 8500 });
    expect(wrapper.get('button').text()).toBe('85%');
    expect(wrapper.get('button').classes()).toContain('context-gauge--warning');
    await wrapper.get('button').trigger('click');
    expect(wrapper.text()).toContain('chat.contextThreshold');
    await wrapper.get('button').trigger('keydown', { key: 'Escape' });
    expect(wrapper.get('button').attributes('aria-expanded')).toBe('false');
    wrapper.unmount();
  });

  it('stays at zero when the window is unavailable', () => {
    const wrapper = mount(ContextUsageGauge, {
      props: { usedTokens: 1000, contextWindow: 0 },
      global: { stubs: { NPopover: popover } }
    });
    expect(wrapper.get('button').text()).toBe('0%');
    wrapper.unmount();
  });
});
