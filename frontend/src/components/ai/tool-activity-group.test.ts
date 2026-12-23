// @vitest-environment happy-dom

import { mount } from '@vue/test-utils';
import { describe, expect, it, vi } from 'vitest';
import ToolActivityGroup from './tool-activity-group.vue';
import type { ToolOperation } from './tool-activity';

vi.mock('@/locales', () => ({
  $t: (key: string) => key
}));

const operation: ToolOperation = {
  toolCallId: 'call-1',
  toolName: 'action:demo.read',
  request: {},
  result: { status: 'completed' },
  hasResult: true
};

function mountGroup() {
  return mount(ToolActivityGroup, {
    props: { operations: [operation], active: false },
    global: {
      stubs: {
        SvgIcon: { props: ['icon'], template: '<i :data-icon="icon" />' },
        ToolCallCard: true,
        NavigationResultCard: true
      }
    }
  });
}

describe('tool activity group chevron', () => {
  it('summary chevron reflects the expand state instead of a fixed glyph', async () => {
    const wrapper = mountGroup();
    const summary = wrapper.find('.tool-activity__summary');
    const chevron = () => summary.find('.tool-activity__summary-chevron').attributes('data-icon');
    expect(chevron()).toBe('mdi:chevron-right');
    expect(wrapper.find('.tool-activity__items').exists()).toBe(false);
    await summary.trigger('click');
    expect(chevron()).toBe('mdi:chevron-down');
    expect(wrapper.find('.tool-activity__items').exists()).toBe(true);
    await summary.trigger('click');
    expect(chevron()).toBe('mdi:chevron-right');
    expect(wrapper.find('.tool-activity__items').exists()).toBe(false);
  });
});