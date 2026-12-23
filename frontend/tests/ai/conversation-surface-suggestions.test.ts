// @vitest-environment happy-dom

import { flushPromises, mount } from '@vue/test-utils';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ref } from 'vue';
import AiConversationSurface from '@/components/ai/ai-conversation-surface.vue';

vi.mock('@/locales', () => ({
  $t: (key: string) => key
}));

vi.mock('@/store/modules/auth', () => ({
  useAuthStore: () => ({ userInfo: { userId: 'u-1', userName: '杨总' } })
}));

vi.mock('@vueuse/core', () => ({
  useOnline: () => ref(true)
}));

const personalSuggestions = ref<Api.AI.PersonalizationSuggestion[]>([]);
vi.mock('@/composables/use-assistant-personalization', () => ({
  useAssistantPersonalization: () => ({
    suggestions: personalSuggestions,
    greeting: ref('杨总，随时为您效劳。'),
    load: vi.fn(),
    freeze: vi.fn(),
    consumePrompt: () => ''
  })
}));

function controllerStub() {
  const fn = vi.fn();
  return {
    activeRunId: ref(''),
    attachments: ref([]),
    busy: ref(false),
    canRetryFailedRun: ref(false),
    canSend: ref(false),
    confirmations: ref([]),
    contextUsedTokens: ref(0),
    conversation: ref(null),
    displayStreamingText: ref(''),
    error: ref(''),
    failedRunId: ref(''),
    input: ref(''),
    interjectQueuedMessage: fn,
    mascotState: ref('idle'),
    messages: ref([]),
    modelOptions: {
      modelAlias: ref(''),
      toolPermissionMode: ref(''),
      reasoningEffort: ref(''),
      models: ref([])
    },
    onConfirmationResolved: fn,
    queuedMessages: ref([]),
    reasoningActive: ref(false),
    reasoningText: ref(''),
    retrying: ref(false),
    send: fn,
    slot: ref(null),
    status: ref('idle'),
    stop: fn,
    temporary: ref(false),
    thinkingHint: ref({ icon: 'mdi:brain-outline', text: '' }),
    withdrawQueuedMessage: fn,
    messageListEl: ref(null),
    capturingPage: ref(false),
    compacting: ref(false),
    attachSurface: () => () => {},
    initialize: async () => {},
    inspectRun: fn,
    retryRun: fn
  };
}

let lastController: ReturnType<typeof controllerStub> | null = null;
vi.mock('@/views/ai/workspace/use-workspace', () => ({
  useAiConversationController: () => {
    lastController = controllerStub();
    return lastController;
  }
}));

const mounted: Array<ReturnType<typeof mount>> = [];

afterEach(() => {
  mounted.splice(0).forEach(wrapper => wrapper.unmount());
  vi.clearAllMocks();
  personalSuggestions.value = [];
});

function mountSurface(density: 'workspace' | 'sidebar') {
  const wrapper = mount(AiConversationSurface, {
    props: { density },
    global: {
      stubs: {
        AiMascot: true,
        ChatMessageList: true,
        WorkspaceComposer: true,
        NAlert: true,
        NSpin: true,
        SvgIcon: true
      }
    }
  });
  mounted.push(wrapper);
  return wrapper;
}

describe('conversation surface suggestion density', () => {
  it('shows all personalized suggestions in the sidebar instead of capping at three', async () => {
    personalSuggestions.value = [1, 2, 3, 4].map(index => ({
      title: `建议${index}`,
      prompt: `帮我处理第${index}件事`,
      source_type: 'recent_work',
      target_ref: null
    }));
    const wrapper = mountSurface('sidebar');
    await flushPromises();
    expect(wrapper.findAll('.ai-suggestion-card')).toHaveLength(4);
    expect(wrapper.text()).toContain('帮我处理第4件事');
  });

  it('shows all four fallback suggestions in the sidebar when personalization is empty', async () => {
    const wrapper = mountSurface('sidebar');
    await flushPromises();
    expect(wrapper.findAll('.ai-suggestion-card')).toHaveLength(4);
  });

  it('keeps showing all personalized suggestions in the workspace density', async () => {
    personalSuggestions.value = [1, 2, 3, 4].map(index => ({
      title: `建议${index}`,
      prompt: `帮我处理第${index}件事`,
      source_type: 'general',
      target_ref: null
    }));
    const wrapper = mountSurface('workspace');
    await flushPromises();
    expect(wrapper.findAll('.ai-suggestion-card')).toHaveLength(4);
  });

  it('truncates card preview to 20 characters but sends the full brief on click', async () => {
    const brief = `刚确认FTP客户端文章已入库无需重复写入，请继续核查知识库中剩余待处理的文章链接，先调用工具读取库内现有文档列表和摄取状态。`;
    personalSuggestions.value = [{ title: '继续核查其他文章入库', prompt: brief, source_type: 'recent_conversation', target_ref: null }];
    const wrapper = mountSurface('sidebar');
    await flushPromises();
    const preview = wrapper.get('.ai-suggestion-card__prompt');
    expect(preview.text()).toBe(`${Array.from(brief).slice(0, 20).join('')}…`);
    expect(preview.text()).not.toContain('先调用工具');
    await wrapper.get('.ai-suggestion-card').trigger('click');
    expect(lastController?.input.value).toBe(brief);
  });
});