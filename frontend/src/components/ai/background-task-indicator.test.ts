// @vitest-environment happy-dom
import { ref } from 'vue';
import { mount } from '@vue/test-utils';
import { describe, expect, it, vi } from 'vitest';
import BackgroundTaskIndicator from './background-task-indicator.vue';

const backgroundTasks = ref<Api.AI.BackgroundTask[]>([]);
const cancelBackgroundTask = vi.fn();
const locateRunMessage = vi.fn();

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key, te: () => true }) }));
vi.mock('@/views/ai/workspace/use-workspace', () => ({
  useAiConversationController: () => ({ backgroundTasks, cancelBackgroundTask, locateRunMessage })
}));
vi.mock('@/service/api', () => ({ fetchAttachment: vi.fn(async () => ({ data: null })) }));
vi.mock('@/hooks/business/attachment', () => ({ useAttachmentGridThumbs: () => ({ urls: {} }) }));

const base: Api.AI.BackgroundTask = {
  id: 'task-1', kind: 'executed', task_type: 'ai.image_generation', delivery_mode: 'detached',
  status: 'running', progress: 30, deadline_at: '', created_at: '', updated_at: ''
};

const global = {
  stubs: {
    NPopover: { template: '<div><slot name="trigger" /><slot /></div>' },
    NProgress: { template: '<div class="progress" />' },
    NButton: { template: '<button @click="$emit(\'click\')"><slot /></button>' },
    SvgIcon: { template: '<i />' }
  }
};

describe('background task indicator', () => {
  it('stays hidden without tasks and shows a running badge with cancel', async () => {
    backgroundTasks.value = [];
    const wrapper = mount(BackgroundTaskIndicator, { global });
    expect(wrapper.find('.background-task-indicator').exists()).toBe(false);
    backgroundTasks.value = [base];
    await wrapper.vm.$nextTick();
    expect(wrapper.find('.background-task-indicator__badge').text()).toBe('1');
    expect(wrapper.find('.progress').exists()).toBe(true);
    await wrapper.find('.background-task-panel__row-head button').trigger('click');
    expect(cancelBackgroundTask).toHaveBeenCalledWith('task-1');
    wrapper.unmount();
  });

  it('renders the localized failure reason and locates completed results', async () => {
    backgroundTasks.value = [
      { ...base, id: 'task-2', status: 'failed', error_category: 'provider_unavailable' },
      { ...base, id: 'task-4', status: 'failed', error_category: 'invalid_request', safe_summary: 'Seedance 2.5 首帧生视频仅支持 ratio=adaptive。' },
      { ...base, id: 'task-3', status: 'completed', progress: 100, result_ref: 'attachment:att-1', run_id: 'run-1' }
    ];
    const wrapper = mount(BackgroundTaskIndicator, { global });
    expect(wrapper.find('.background-task-panel__error').text()).toBe('page.aiWorkspace.taskError.provider_unavailable');
    expect(wrapper.findAll('.background-task-panel__error')[1].text()).toBe('Seedance 2.5 首帧生视频仅支持 ratio=adaptive。');
    expect(wrapper.find('.background-task-indicator__dot').exists()).toBe(true);
    const locateButtons = wrapper.findAll('.background-task-panel__result button');
    await locateButtons[0].trigger('click');
    expect(locateRunMessage).toHaveBeenCalledWith('run-1');
    wrapper.unmount();
  });
});