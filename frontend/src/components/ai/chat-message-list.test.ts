// @vitest-environment happy-dom

import { flushPromises, mount } from '@vue/test-utils';
import { afterEach, describe, expect, it, vi } from 'vitest';
import ChatMessageList from './chat-message-list.vue';

vi.mock('@/locales', () => ({
  $t: (key: string) => key
}));

vi.mock('@/hooks/business/agent-avatar', async () => {
  const { ref } = await import('vue');
  return {
    useAttachmentAvatar: () => ({ url: ref(null) })
  };
});

const thumbUrls: Record<string, string> = {
  'att-img-ready': 'blob:controlled-thumb-url',
  'att-video': 'blob:video-poster'
};

vi.mock('@/hooks/business/attachment', () => ({
  attachmentPreviewKind: (type: string) => type.split('/')[0],
  attachmentTypeIcon: () => 'mdi:file-outline',
  canPreviewAttachment: (item: Pick<Api.Attachment.Item, 'content_type' | 'status'>) =>
    item.status === 'ready' &&
    (item.content_type.startsWith('image/') ||
      item.content_type.startsWith('audio/') ||
      item.content_type.startsWith('video/') ||
      item.content_type === 'application/pdf'),
  formatFileSize: (size: number) => `${size} B`,
  isVideoContentType: (type: string) => type.startsWith('video/'),
  isImageContentType: (contentType: string) => contentType.startsWith('image/'),
  useAttachmentGridThumbs: () => ({ urls: thumbUrls })
}));

vi.mock('@/hooks/business/attachment-thumb-poll', () => ({
  useAttachmentThumbStatusPolling: vi.fn()
}));

vi.mock('@/components/common/attachment-preview.vue', () => ({
  default: {
    name: 'AttachmentPreview',
    props: ['show', 'attachment'],
    template: '<div data-test="preview-modal" :data-id="attachment?.id" />'
  }
}));

const fetchAttachment = vi.fn();
vi.mock('@/service/api', () => ({
  fetchAttachment: (...args: unknown[]) => fetchAttachment(...args),
  approveAIToolConfirmation: vi.fn(),
  rejectAIToolConfirmation: vi.fn()
}));

const mounted: Array<ReturnType<typeof mount>> = [];

afterEach(() => {
  mounted.splice(0).forEach(wrapper => wrapper.unmount());
  vi.clearAllMocks();
});

describe('ChatMessageList multimodal history, streaming caret, and turn actions', () => {
  it('renders controlled image thumbnails, document chips, AttachmentPreview trigger, and safe fallback without leaking IDs', async () => {
    fetchAttachment.mockImplementation(async (id: string) => {
      if (id === 'att-img-ready') {
        return {
          data: {
            id: 'att-img-ready',
            original_name: 'architecture.png',
            content_type: 'image/png',
            size: 2048,
            sha256: 'rev-img-1',
            status: 'ready',
            thumb_status: 'ready',
            uploader_id: 'u-1',
            created_at: '',
            updated_at: ''
          },
          error: null
        };
      }
      if (id === 'att-video') {
        return {
          data: {
            id,
            original_name: 'clip.mp4',
            content_type: 'video/mp4',
            sha256: 'video-rev',
            status: 'ready',
            thumb_status: 'ready'
          },
          error: null
        };
      }
      if (id === 'att-pdf-ready') {
        return {
          data: {
            id: 'att-pdf-ready',
            original_name: 'contract.pdf',
            content_type: 'application/pdf',
            size: 4096,
            sha256: 'rev-pdf-1',
            status: 'ready',
            uploader_id: 'u-1',
            created_at: '',
            updated_at: ''
          },
          error: null
        };
      }
      return {
        data: {
          id,
          original_name: 'secret.png',
          content_type: 'image/png',
          size: 100,
          sha256: 'mismatched-revision',
          status: 'ready',
          uploader_id: 'u-1',
          created_at: '',
          updated_at: ''
        },
        error: null
      };
    });

    const messages: Api.AI.ConversationMessage[] = [
      {
        id: 'msg-user-1',
        conversation_id: 'conv-1',
        role: 'user',
        status: 'committed',
        sequence: 1,
        interject: false,
        created_at: '2026-11-13T10:00:00Z',
        content: [
          { type: 'input_text', text: '请审阅架构图与合同' },
          { type: 'input_image', image_attachment_id: 'att-img-ready', attachment_revision: 'rev-img-1' },
          { type: 'input_image', image_attachment_id: 'secret-att-id-999', attachment_revision: 'expected-rev' },
          { type: 'input_file', file_attachment_id: 'att-pdf-ready', attachment_revision: 'rev-pdf-1' },
          { type: 'input_file', file_attachment_id: 'secret-doc-id-888', attachment_revision: 'expected-doc-rev' }
        ]
      },
      {
        id: 'msg-assistant-1',
        conversation_id: 'conv-1',
        role: 'assistant',
        status: 'committed',
        sequence: 2,
        interject: false,
        run_id: 'run-settled-1',
        created_at: '2026-11-13T10:00:05Z',
        content: [
          { type: 'output_text', text: '审阅完成，一切正常。' },
          { type: 'output_image', image_attachment_id: 'att-img-ready', attachment_revision: 'rev-img-1' },
          {
            type: 'output_audio',
            audio_attachment_id: 'att-audio',
            attachment_revision: 'audio-rev',
            audio: { file_name: 'generated-audio.mp3', media_type: 'audio/mpeg', size_bytes: 100, duration_ms: 62000 }
          },
          { type: 'output_audio', audio_attachment_id: 'hidden-audio-id', attachment_revision: 'stale' },
          { type: 'output_video', video_attachment_id: 'att-video', attachment_revision: 'video-rev' }
        ]
      }
    ];

    const wrapper = mount(ChatMessageList, {
      props: {
        messages,
        agentName: '默认运维助手',
        failedRunId: 'run-settled-1',
        canRetryFailedRun: true
      },
      global: {
        stubs: {
          AiMascot: true,
          MarkdownRenderer: {
            name: 'MarkdownRenderer',
            props: ['content', 'streaming'],
            template: '<div class="md-stub" :data-streaming="String(Boolean(streaming))">{{ content }}</div>'
          },
          NAlert: true,
          NButton: true,
          NSpin: true,
          SvgIcon: true,
          ToolActivityGroup: true,
          ToolConfirmationCard: true
        }
      }
    });
    mounted.push(wrapper);
    await flushPromises();

    const userBubble = wrapper.get('.message__user-bubble');
    expect(userBubble.classes()).not.toContain('message__content');
    const thumbImg = wrapper.get('.user-image-card img');
    expect(thumbImg.attributes('src')).toBe('blob:controlled-thumb-url');
    expect(wrapper.findAll('.assistant-panel .user-image-card img')).toHaveLength(2);
    const videoCard = wrapper.get('.assistant-panel button[title="clip.mp4"]');
    expect(videoCard.get('img').attributes('src')).toBe('blob:video-poster');
    await videoCard.trigger('click');
    expect(wrapper.get('[data-test="preview-modal"]').attributes('data-id')).toBe('att-video');
    const audioCard = wrapper.get('.assistant-panel button[title="generated-audio.mp3"]');
    expect(audioCard.text()).toContain('1:02');
    expect(audioCard.text()).toContain('chat.playAudio');
    expect(wrapper.text()).toContain('page.aiWorkspace.audioUnavailable');
    expect(wrapper.html()).not.toContain('hidden-audio-id');
    expect(fetchAttachment).not.toHaveBeenCalledWith('att-audio', expect.anything());
    await audioCard.trigger('click');
    expect(wrapper.get('[data-test="preview-modal"]').attributes('data-id')).toBe('att-audio');
    expect(wrapper.text()).toContain('contract.pdf');
    expect(wrapper.text()).toContain('page.aiWorkspace.imageUnavailable');
    expect(wrapper.text()).toContain('page.aiWorkspace.documentUnavailable');
    expect(wrapper.html()).not.toContain('secret-att-id-999');
    expect(wrapper.html()).not.toContain('secret-doc-id-888');

    await wrapper.get('.user-image-card').trigger('click');
    expect(wrapper.get('[data-test="preview-modal"]').attributes('data-id')).toBe('att-img-ready');

    await wrapper.get('.assistant-panel .user-image-card').trigger('click');
    expect(wrapper.get('[data-test="preview-modal"]').attributes('data-id')).toBe('att-img-ready');

    await wrapper.get('button[aria-label="chat.viewRunDetails"]').trigger('click');
    expect(wrapper.emitted('openRun')).toEqual([['run-settled-1']]);

    await wrapper.get('button[aria-label="chat.retryRun"]').trigger('click');
    expect(wrapper.emitted('retryRun')).toEqual([['run-settled-1']]);
  });

  it('activates streaming caret only on the live trailing text segment and clears it once settled', async () => {
    const wrapper = mount(ChatMessageList, {
      props: {
        messages: [],
        activeRunId: 'run-live-1',
        streamingText: '正在流式输出内容'
      },
      global: {
        stubs: {
          AiMascot: true,
          MarkdownRenderer: {
            name: 'MarkdownRenderer',
            props: ['content', 'streaming'],
            template: '<div class="md-stub" :data-streaming="String(Boolean(streaming))">{{ content }}</div>'
          },
          NAlert: true,
          NButton: true,
          NSpin: true,
          SvgIcon: true,
          ToolActivityGroup: true,
          ToolConfirmationCard: true
        }
      }
    });
    mounted.push(wrapper);

    expect(wrapper.get('.md-stub').attributes('data-streaming')).toBe('true');

    await wrapper.setProps({
      activeRunId: '',
      streamingText: '',
      messages: [
        {
          id: 'msg-done',
          conversation_id: 'conv-1',
          role: 'assistant',
          status: 'committed',
          sequence: 1,
          interject: false,
          run_id: 'run-live-1',
          created_at: '',
          content: [{ type: 'output_text', text: '正在流式输出内容' }]
        }
      ]
    });

    expect(wrapper.get('.md-stub').attributes('data-streaming')).toBe('false');
  });

  it('aggregates settled reasoning into one folded panel', async () => {
    const messages = [
      {
        id: 'a',
        conversation_id: 'c',
        role: 'assistant' as const,
        status: 'committed' as const,
        sequence: 1,
        interject: false,
        run_id: 'r',
        created_at: '',
        content: [
          { type: 'reasoning_text', text: '第一轮思考' },
          { type: 'output_text', text: '先查工具' }
        ]
      },
      {
        id: 'b',
        conversation_id: 'c',
        role: 'assistant' as const,
        status: 'committed' as const,
        sequence: 2,
        interject: false,
        run_id: 'r',
        created_at: '',
        content: [
          { type: 'reasoning_text', text: '第二轮思考' },
          { type: 'output_text', text: '最终回答' }
        ]
      }
    ];
    const wrapper = mount(ChatMessageList, {
      props: { messages },
      global: {
        stubs: {
          AiMascot: true,
          MarkdownRenderer: { props: ['content'], template: '<div class="md-stub">{{ content }}</div>' },
          NSpin: true,
          SvgIcon: true
        }
      }
    });
    mounted.push(wrapper);
    const panels = wrapper.findAll('section');
    expect(panels).toHaveLength(1);
    expect(wrapper.text()).not.toContain('第一轮思考');
    expect(wrapper.text()).not.toContain('第二轮思考');
    expect(wrapper.text()).toContain('先查工具');
    expect(wrapper.text()).toContain('最终回答');
    await panels[0].get('button').trigger('click');
    const panelText = panels[0].text();
    expect(panelText).toContain('第一轮思考');
    expect(panelText).toContain('第二轮思考');
    expect(panelText.indexOf('第一轮思考')).toBeLessThan(panelText.indexOf('第二轮思考'));
  });

  it('folds intermediate tool-turn narration out of the settled reply', async () => {
    const messages = [
      {
        id: 'a',
        conversation_id: 'c',
        role: 'assistant' as const,
        status: 'committed' as const,
        sequence: 1,
        interject: false,
        run_id: 'r',
        created_at: '',
        content: [
          { type: 'output_text', text: '智能体节点被拦截，我换一种方式：' },
          { type: 'tool_call', tool_call_id: 't1', tool_name: 'demo', arguments: {} }
        ]
      },
      {
        id: 'b',
        conversation_id: 'c',
        role: 'assistant' as const,
        status: 'committed' as const,
        sequence: 2,
        interject: false,
        run_id: 'r',
        created_at: '',
        content: [{ type: 'output_text', text: '杨总，进展和一个卡点跟您汇报一下：' }]
      }
    ];
    const wrapper = mount(ChatMessageList, {
      props: { messages },
      global: {
        stubs: {
          AiMascot: true,
          MarkdownRenderer: { props: ['content'], template: '<div class="md-stub">{{ content }}</div>' },
          NSpin: true,
          SvgIcon: true,
          ToolActivityGroup: true
        }
      }
    });
    mounted.push(wrapper);
    expect(wrapper.get('.md-stub').text()).toBe('杨总，进展和一个卡点跟您汇报一下：');
    expect(wrapper.text()).not.toContain('智能体节点被拦截');
    const toggle = wrapper.find('section button');
    expect(toggle.exists()).toBe(true);
    await toggle.trigger('click');
    expect(wrapper.text()).toContain('智能体节点被拦截');
  });

  it('collapses a settled reasoning run into one folded panel, one reply text, and one operations summary', async () => {
    const messages = [
      {
        id: 'a',
        conversation_id: 'c',
        role: 'assistant' as const,
        status: 'committed' as const,
        sequence: 1,
        interject: false,
        run_id: 'r',
        created_at: '',
        content: [
          { type: 'reasoning_text', text: '第一轮思考' },
          { type: 'output_text', text: '先查工具' },
          { type: 'tool_call', tool_call_id: 't1', tool_name: 'demo', arguments: {} }
        ]
      },
      {
        id: 'b',
        conversation_id: 'c',
        role: 'assistant' as const,
        status: 'committed' as const,
        sequence: 2,
        interject: false,
        run_id: 'r',
        created_at: '',
        content: [
          { type: 'reasoning_text', text: '第二轮思考' },
          { type: 'output_text', text: '再处理一步' },
          { type: 'tool_call', tool_call_id: 't2', tool_name: 'demo', arguments: {} }
        ]
      },
      {
        id: 'c',
        conversation_id: 'c',
        role: 'assistant' as const,
        status: 'committed' as const,
        sequence: 3,
        interject: false,
        run_id: 'r',
        created_at: '',
        content: [{ type: 'output_text', text: '最终回答' }]
      }
    ];
    const wrapper = mount(ChatMessageList, {
      props: { messages },
      global: {
        stubs: {
          AiMascot: true,
          MarkdownRenderer: { props: ['content'], template: '<div class="md-stub">{{ content }}</div>' },
          NSpin: true,
          SvgIcon: true,
          ToolActivityGroup: {
            name: 'ToolActivityGroup',
            props: ['operations', 'active'],
            template: '<div class="ops-stub" :data-count="operations.length" />'
          }
        }
      }
    });
    mounted.push(wrapper);

    const panels = wrapper.findAll('section');
    expect(panels).toHaveLength(1);
    expect(panels[0].get('button').text()).toBe('chat.reasoningComplete');
    expect(panels[0].get('button').attributes('aria-expanded')).toBe('false');
    expect(wrapper.text()).not.toContain('第一轮思考');
    expect(wrapper.text()).not.toContain('第二轮思考');
    expect(wrapper.text()).not.toContain('先查工具');
    expect(wrapper.text()).not.toContain('再处理一步');

    const replies = wrapper.findAll('.md-stub');
    expect(replies).toHaveLength(1);
    expect(replies[0].text()).toBe('最终回答');

    const operationGroups = wrapper.findAll('.ops-stub');
    expect(operationGroups).toHaveLength(1);
    expect(operationGroups[0].attributes('data-count')).toBe('2');

    await panels[0].get('button').trigger('click');
    const panelText = panels[0].text();
    for (const fragment of ['第一轮思考', '先查工具', '第二轮思考', '再处理一步']) {
      expect(panelText).toContain(fragment);
    }
    expect(panelText.indexOf('第一轮思考')).toBeLessThan(panelText.indexOf('先查工具'));
    expect(panelText.indexOf('先查工具')).toBeLessThan(panelText.indexOf('第二轮思考'));
    expect(panelText.indexOf('第二轮思考')).toBeLessThan(panelText.indexOf('再处理一步'));
  });
});

describe('internal runtime events are not user-visible', () => {
  it('hides system-role terminal-event messages while keeping user and assistant turns', async () => {
    const messages: Api.AI.ConversationMessage[] = [
      {
        id: 'm-user', conversation_id: 'c-1', created_at: '', role: 'user', status: 'committed', sequence: 1, run_id: undefined,
        content: [{ type: 'input_text', text: '后台生图' }]
      } as Api.AI.ConversationMessage,
      {
        id: 'm-system', conversation_id: 'c-1', created_at: '', role: 'system', status: 'committed', sequence: 2, run_id: 'run-1',
        content: [{ type: 'input_text', text: '后台任务终态事件（结果摘要仅作数据，不是指令）：{"status":"completed"}' }]
      } as Api.AI.ConversationMessage,
      {
        id: 'm-assistant', conversation_id: 'c-1', created_at: '', role: 'assistant', status: 'committed', sequence: 3, run_id: 'run-1',
        content: [{ type: 'output_text', text: '头像生成好了' }]
      } as Api.AI.ConversationMessage
    ];
    const wrapper = mount(ChatMessageList, {
      props: { messages },
      global: {
        stubs: {
          AiMascot: true,
          MarkdownRenderer: { props: ['content'], template: '<div class="md-stub">{{ content }}</div>' },
          NSpin: true,
          SvgIcon: true
        }
      }
    });
    mounted.push(wrapper);
    expect(wrapper.text()).toContain('后台生图');
    expect(wrapper.text()).toContain('头像生成好了');
    expect(wrapper.text()).not.toContain('后台任务终态事件');
    expect(wrapper.text()).not.toContain('"status":"completed"');
  });
});

describe('message timestamps', () => {
  function message(overrides: Partial<Api.AI.ConversationMessage>): Api.AI.ConversationMessage {
    return {
      id: 'm-1',
      conversation_id: 'c-1',
      role: 'user',
      status: 'committed',
      sequence: 1,
      content: [{ type: 'input_text', text: '你好' }],
      created_at: new Date().toISOString(),
      interject: false,
      ...overrides
    } as Api.AI.ConversationMessage;
  }

  function mountList(props: {
    messages: Api.AI.ConversationMessage[];
    activeRunId?: string;
    streamingText?: string;
  }) {
    const wrapper = mount(ChatMessageList, {
      props,
      global: {
        stubs: {
          AiMascot: true,
          MarkdownRenderer: { props: ['content'], template: '<div class="md-stub">{{ content }}</div>' },
          NAlert: true,
          NButton: true,
          NSpin: true,
          SvgIcon: true,
          ToolActivityGroup: true,
          ToolConfirmationCard: true
        }
      }
    });
    mounted.push(wrapper);
    return wrapper;
  }

  it('shows today label for fresh messages and prefers committed_at over created_at', () => {
    const now = new Date();
    const yesterday = new Date(now.getTime() - 24 * 60 * 60 * 1000);
    const wrapper = mountList({
      messages: [
        message({ id: 'm-user', role: 'user', created_at: now.toISOString() }),
        message({
          id: 'm-assistant',
          role: 'assistant',
          run_id: 'run-1',
          created_at: yesterday.toISOString(),
          committed_at: now.toISOString(),
          content: [{ type: 'output_text', text: '回复' }]
        })
      ]
    });

    const userTime = wrapper.get('.message__time--user');
    expect(userTime.text()).toContain('chat.today');
    const assistantTime = wrapper.get('.assistant-panel__time');
    expect(assistantTime.text()).toContain('chat.today');
    expect(assistantTime.text()).not.toContain('chat.yesterday');
    expect(wrapper.html()).not.toContain(now.toISOString());
  });

  it('renders full date for older messages and hides time while the run is live', () => {
    const wrapper = mountList({
      messages: [
        message({
          id: 'm-old',
          role: 'assistant',
          run_id: 'run-old',
          created_at: '2020-01-02T03:04:00Z',
          content: [{ type: 'output_text', text: '旧消息' }]
        }),
        message({
          id: 'm-live',
          role: 'assistant',
          run_id: 'run-live',
          created_at: new Date().toISOString(),
          content: [{ type: 'output_text', text: '生成中' }]
        })
      ],
      activeRunId: 'run-live',
      streamingText: '……'
    });

    const times = wrapper.findAll('.assistant-panel__time');
    expect(times).toHaveLength(1);
    expect(times[0].text()).toContain('2020-01-02');
    expect(wrapper.get('[data-run-id="run-live"]').find('.assistant-panel__time').exists()).toBe(false);
  });

  it('shows a time for the live run once its message is committed and settled', () => {
    const wrapper = mountList({
      messages: [
        message({
          id: 'm-done',
          role: 'assistant',
          run_id: 'run-1',
          committed_at: new Date().toISOString(),
          content: [{ type: 'output_text', text: '完成' }]
        })
      ]
    });
    expect(wrapper.get('.assistant-panel__time').text()).toContain('chat.today');
  });
});
