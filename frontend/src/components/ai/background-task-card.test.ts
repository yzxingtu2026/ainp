// @vitest-environment happy-dom
import { mount } from '@vue/test-utils';
import { describe, expect, it, vi } from 'vitest';
import BackgroundTaskCard from './background-task-card.vue';

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }));

const task: Api.AI.BackgroundTask = {
  id: 'task-1', kind: 'executed', task_type: 'fake.long', delivery_mode: 'detached',
  status: 'running', progress: 30, deadline_at: '', created_at: '', updated_at: ''
};

describe('background task card', () => {
  it('shows progress and allows cancellation only while active', async () => {
    const wrapper = mount(BackgroundTaskCard, { props: { task }, global: { stubs: { NProgress: { template: '<div class="progress" />' }, NButton: { props: ['tag','href'], template: '<a v-if="tag === \'a\'" :href="href"><slot /></a><button v-else @click="$emit(\'click\')"><slot /></button>' } } } });
    expect(wrapper.find('.progress').exists()).toBe(true);
    await wrapper.find('button').trigger('click');
    expect(wrapper.emitted('cancel')?.[0]).toEqual(['task-1']);
    await wrapper.setProps({ task: { ...task, status: 'completed', progress: 100, result_ref: 'attachment:att-1' } });
    expect(wrapper.find('.progress').exists()).toBe(false);
    expect(wrapper.find('a[href="/system/attachments?download=att-1"]').exists()).toBe(true);
    wrapper.unmount();
  });
});
