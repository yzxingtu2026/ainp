import { afterEach, describe, expect, it, vi } from 'vitest';
import { effectScope, nextTick, ref } from 'vue';
import { mount } from '@vue/test-utils';
import { useRunModelOptions } from '../src/composables/use-run-model-options';
import RunModelOptions from '../src/components/ai/run-model-options.vue';

vi.mock('@/locales', () => ({ $t: (key: string) => key.split('.').pop() }));

const models: Api.AI.AvailableChatModel[] = [
  {
    code: 'default',
    display_name: '中文模型',
    context_window: 128000,
    supports_reasoning: true,
    available_efforts: ['off', 'low', 'medium', 'high']
  },
  { code: 'simple', display_name: '基础模型', context_window: 32000, supports_reasoning: false, available_efforts: [] }
];

function mountOptions(props: Record<string, unknown> = {}) {
  return mount(RunModelOptions, {
    props: { models, defaultAlias: 'default', modelAlias: '', reasoningEffort: '', ...props },
    global: {
      stubs: {
        SvgIcon: true,
        NPopover: {
          props: ['show'],
          emits: ['update:show'],
          template:
            '<div><div @click="$emit(\'update:show\', !show)"><slot name="trigger" /></div><div v-if="show"><slot /></div></div>'
        }
      }
    }
  });
}

vi.mock('../src/service/api/ai', () => ({
  fetchAvailableChatModels: vi.fn(async () => ({
    data: [
      {
        code: 'default',
        display_name: 'Default',
        supports_reasoning: true,
        available_efforts: ['off', 'low', 'medium', 'high']
      },
      { code: 'simple', display_name: 'Simple', supports_reasoning: false, available_efforts: [] }
    ]
  }))
}));

afterEach(() => window.sessionStorage.clear());

describe('run model options', () => {
  it('keeps default requests unchanged and restores selections per conversation', async () => {
    const scope = effectScope();
    const conversation = ref('conversation-a');
    const options = scope.run(() => useRunModelOptions(conversation, ref('default')))!;
    await options.load();
    expect(options.requestOptions()).toEqual({});

    options.reasoningEffort.value = 'high';
    await nextTick();
    expect(options.requestOptions()).toEqual({ reasoning_effort: 'high' });

    conversation.value = 'conversation-b';
    await nextTick();
    expect(options.requestOptions()).toEqual({});
    options.modelAlias.value = 'simple';
    options.reasoningEffort.value = 'medium';
    await nextTick();
    expect(options.requestOptions()).toEqual({ model_alias: 'simple' });

    conversation.value = 'conversation-a';
    await nextTick();
    expect(options.requestOptions()).toEqual({ reasoning_effort: 'high' });
    scope.stop();
  });

  it('shows display names, updates the effort through the slider, and resets unsupported effort on model change', async () => {
    const wrapper = mountOptions({ reasoningEffort: 'high' });
    expect(wrapper.get('.run-model-options__name').text()).toBe('中文模型');

    await wrapper.get('.run-model-options__effort').trigger('click');
    expect(wrapper.get('[role="dialog"] .run-model-options__current').text()).toBe('effortHigh');
    expect(wrapper.findAll('.run-model-options__tick')).toHaveLength(5);
    await wrapper.get('input[type="range"]').setValue('2');
    expect(wrapper.emitted('update:reasoningEffort')?.at(-1)).toEqual(['low']);

    await wrapper.get('.run-model-options__model').trigger('click');
    expect(wrapper.findAll('[role="option"]')).toHaveLength(2);
    await wrapper.findAll('[role="option"]')[1].trigger('click');
    expect(wrapper.emitted('update:modelAlias')?.at(-1)).toEqual(['simple']);
    expect(wrapper.emitted('update:reasoningEffort')?.at(-1)).toEqual(['']);

    await wrapper.setProps({ modelAlias: 'simple', reasoningEffort: '' });
    await wrapper.get('.run-model-options__effort').trigger('click');
    expect(wrapper.find('input[type="range"]').exists()).toBe(false);
    expect(wrapper.get('.run-model-options__hint').text()).toBe('reasoningUnavailable');
    wrapper.unmount();
  });

  it('keeps a missing default Alias selectable and disables both controls while active', async () => {
    const wrapper = mountOptions({ defaultAlias: 'missing' });
    expect(wrapper.get('.run-model-options__name').text()).toBe('missing');
    await wrapper.get('.run-model-options__model').trigger('click');
    expect(wrapper.findAll('[role="option"]')[0].text()).toBe('missing');
    await wrapper.setProps({ disabled: true });
    expect(wrapper.find('[role="listbox"]').exists()).toBe(false);
    expect(wrapper.get('.run-model-options__model').attributes('disabled')).toBeDefined();
    expect(wrapper.get('.run-model-options__effort').attributes('disabled')).toBeDefined();
    wrapper.unmount();
  });
});
