import { afterEach, describe, expect, it, vi } from 'vitest';
import { flushPromises } from '@vue/test-utils';

const testState = vi.hoisted(() => {
  const subscriptions: Array<{
    runId: string;
    cursor: number;
    signal: AbortSignal;
    emit: (event: Api.AI.AgentRunEvent) => void;
  }> = [];
  return {
    subscriptions,
    queue: [] as Api.AI.ConversationMessage[],
    createMessage: vi.fn(),
    startRun: vi.fn(),
    cancelMessage: vi.fn(),
    interjectMessage: vi.fn(),
    cancelRun: vi.fn(),
    download: vi.fn(),
    snapshots: vi.fn(),
    runDetails: {} as Record<string, Api.AI.AgentRunDetail>,
    backgroundTasks: [] as Array<Pick<Api.AI.BackgroundTask, 'id' | 'status' | 'followup_run_id' | 'followup_status'>>,
    latestRuns: {} as Record<string, Array<{ id: string; status: string }>>
  };
});

vi.mock('@/service/api/ai', () => ({ fetchAvailableChatModels: async () => ({ data: [] }) }));
vi.mock('@/locales', () => ({ $t: (key: string) => key }));
vi.mock('@/service/api', () => ({
  fetchAIAgentSlot: async () => ({ data: { healthy: true } }),
  fetchAIConversations: async ({ status }: { status: string }) => ({
    data: { items: status === 'active' ? [{ id: 'conversation-1' }, { id: 'conversation-2' }] : [] }
  }),
  fetchAIMessages: async (_id: string, _after: number, _limit: number, status: string) => ({
    data: { items: status === 'queued' ? testState.queue : [], next_sequence: 0, has_more: false }
  }),
  createAIMessage: testState.createMessage,
  startAIAgentRun: testState.startRun,
  cancelAIQueuedMessage: testState.cancelMessage,
  interjectAIQueuedMessage: testState.interjectMessage,
  cancelAIAgentRun: testState.cancelRun,
  prepareAttachmentDownload: testState.download,
  fetchAIToolConfirmations: async () => ({ data: [] }),
  fetchAIBackgroundTasks: async () => ({ data: testState.backgroundTasks }),
  fetchAIAgentRuns: async ({ conversation_id }: { conversation_id: string }) => ({
    data: { items: testState.latestRuns[conversation_id] || [{ id: `run-${conversation_id.at(-1)}`, status: 'running' }] }
  }),
  fetchAIAgentRun: async (runId: string) => ({
    data: testState.runDetails[runId] || { run: { id: runId, conversation_id: `conversation-${runId.at(-1)}`, status: 'running' }, steps: [] }
  })
}));
vi.mock('@/service/ai-run-stream', async importOriginal => {
  const original = await importOriginal<typeof import('@/service/ai-run-stream')>();
  return {
    ...original,
    createAgentRunWatcher: (options: Parameters<typeof original.createAgentRunWatcher>[0]) =>
      original.createAgentRunWatcher({
        ...options,
        onSnapshot: async (runId, signal) => {
          testState.snapshots();
          return options.onSnapshot(runId, signal);
        },
        subscribe: (runId, cursor, signal, emit) => {
          testState.subscriptions.push({ runId, cursor, signal, emit });
          return new Promise<void>(resolve => signal.addEventListener('abort', () => resolve(), { once: true }));
        }
      })
  };
});

import { useAiConversationController } from './use-workspace';

afterEach(() => {
  useAiConversationController().reset();
  testState.subscriptions.length = 0;
  testState.runDetails = {};
  testState.queue = [];
  testState.backgroundTasks = [];
  testState.latestRuns = {};
  vi.clearAllMocks();
  window.sessionStorage.clear();
});

describe('shared conversation surface lifecycle', () => {
  it('stops only after the last surface exits, resumes from the cursor, and switches conversations', async () => {
    window.sessionStorage.setItem('ainp:ai-assistant:conversation-id', 'conversation-1');
    const controller = useAiConversationController();
    const detachSidebar = controller.attachSurface();
    await controller.initialize();
    await flushPromises();
    expect(testState.subscriptions.map(item => [item.runId, item.cursor])).toEqual([['run-1', 0]]);

    const first = testState.subscriptions[0];
    first.emit({
      id: 'event-1',
      run_id: 'run-1',
      sequence: 1,
      type: 'run.delta',
      payload: { delta: '你' },
      created_at: ''
    });
    first.emit({
      id: 'event-2',
      run_id: 'run-1',
      sequence: 2,
      type: 'run.compaction_started',
      payload: { estimated_tokens: 8500 },
      created_at: ''
    });
    expect(controller.compacting.value).toBe(true);
    expect(controller.thinkingHint.value.text).toBe('chat.thinkingCompaction');
    first.emit({
      id: 'event-3',
      run_id: 'run-1',
      sequence: 3,
      type: 'run.compaction_completed',
      payload: { after_estimated_tokens: 2400 },
      created_at: ''
    });
    expect(controller.compacting.value).toBe(false);
    expect(controller.contextUsedTokens.value).toBe(2400);
    detachSidebar();
    await flushPromises();
    expect(first.signal.aborted).toBe(true);
    expect(testState.snapshots).not.toHaveBeenCalled();

    const detachReopenedSidebar = controller.attachSurface();
    await flushPromises();
    expect(testState.subscriptions.map(item => [item.runId, item.cursor])).toEqual([
      ['run-1', 0],
      ['run-1', 3]
    ]);
    expect(testState.subscriptions[1].signal.aborted).toBe(false);

    const detachWorkspace = controller.attachSurface();
    detachReopenedSidebar();
    expect(testState.subscriptions[1].signal.aborted).toBe(false);

    await controller.selectConversation({ id: 'conversation-2' } as Api.AI.Conversation);
    await flushPromises();
    expect(testState.subscriptions[1].signal.aborted).toBe(true);
    expect(testState.subscriptions[2].runId).toBe('run-2');
    expect(testState.subscriptions[2].cursor).toBe(0);
    detachWorkspace();
    await flushPromises();
    expect(testState.subscriptions[2].signal.aborted).toBe(true);
  });
});

describe('compaction usage recovery', () => {
  it('restores the persisted post-summary usage after reopening the conversation', async () => {
    const controller = useAiConversationController();
    testState.runDetails['run-1'] = {
      run: { id: 'run-1', conversation_id: 'conversation-1', status: 'completed' } as Api.AI.AgentRun,
      steps: [{
        id: 'step-1', run_id: 'run-1', step_index: 1, type: 'context_assemble', status: 'completed',
        input_summary: {}, output_summary: { estimated_tokens: 1020 }, created_at: ''
      }],
      context_used_tokens: 288
    };
    await controller.selectConversation({ id: 'conversation-1' } as Api.AI.Conversation);
    expect(controller.contextUsedTokens.value).toBe(288);
    controller.newConversation();
    expect(controller.contextUsedTokens.value).toBe(0);
    await controller.selectConversation({ id: 'conversation-1' } as Api.AI.Conversation);
    expect(controller.contextUsedTokens.value).toBe(288);
  });
});

describe('detached background task follow-up pickup', () => {
  it('watches the server-initiated follow-up run once the task settles', async () => {
    const controller = useAiConversationController();
    const detach = controller.attachSurface();
    testState.backgroundTasks = [{ id: 'task-1', status: 'running' }];
    await controller.selectConversation({ id: 'conversation-1' } as Api.AI.Conversation);
    await flushPromises();
    expect(testState.subscriptions.map(item => item.runId)).toEqual(['run-1']);

    testState.runDetails['run-2'] = {
      run: { id: 'run-2', conversation_id: 'conversation-1', status: 'running' } as Api.AI.AgentRun,
      steps: []
    };
    testState.backgroundTasks = [{ id: 'task-1', status: 'completed', followup_run_id: 'run-2', followup_status: 'running' }];
    await controller.refreshBackgroundTasks();
    await flushPromises();

    expect(testState.subscriptions.map(item => item.runId)).toEqual(['run-1', 'run-2']);
    expect(controller.runDetail.value?.run.id).toBe('run-2');
    detach();
  });

  it('pulls the finished follow-up reply when the run already settled before pickup', async () => {
    const controller = useAiConversationController();
    const detach = controller.attachSurface();
    testState.backgroundTasks = [{ id: 'task-1', status: 'running' }];
    await controller.selectConversation({ id: 'conversation-1' } as Api.AI.Conversation);
    await flushPromises();

    testState.runDetails['run-2'] = {
      run: { id: 'run-2', conversation_id: 'conversation-1', status: 'completed' } as Api.AI.AgentRun,
      steps: []
    };
    testState.backgroundTasks = [{ id: 'task-1', status: 'completed', followup_run_id: 'run-2', followup_status: 'completed' }];
    await controller.refreshBackgroundTasks();
    await flushPromises();

    expect(controller.runDetail.value?.run.id).toBe('run-2');
    expect(testState.subscriptions.map(item => item.runId)).toEqual(['run-1']);
    detach();
  });

  it('picks up a follow-up born after the task terminal tick', async () => {
    const controller = useAiConversationController();
    const detach = controller.attachSurface();
    testState.backgroundTasks = [{ id: 'task-1', status: 'completed' }];
    await controller.selectConversation({ id: 'conversation-1' } as Api.AI.Conversation);
    await flushPromises();
    expect(testState.subscriptions.map(item => item.runId)).toEqual(['run-1']);

    testState.runDetails['run-2'] = {
      run: { id: 'run-2', conversation_id: 'conversation-1', status: 'running' } as Api.AI.AgentRun,
      steps: []
    };
    testState.backgroundTasks = [{ id: 'task-1', status: 'completed', followup_run_id: 'run-2', followup_status: 'running' }];
    await controller.refreshBackgroundTasks();
    await flushPromises();

    expect(testState.subscriptions.map(item => item.runId)).toEqual(['run-1', 'run-2']);
    expect(controller.runDetail.value?.run.id).toBe('run-2');
    detach();
  });
});

describe('conversation message queue', () => {
  const item = { id: 'file', sha256: 'revision', status: 'ready', content_type: 'text/plain', original_name: 'note.txt' } as Api.Attachment.Item;
  const queued = {
    id: 'q1', conversation_id: 'conversation-1', role: 'user', status: 'queued', sequence: 3,
    content: [{ type: 'input_text', text: 'draft' }, { type: 'input_file', file_attachment_id: item.id, attachment_revision: item.sha256 }]
  } as Api.AI.ConversationMessage;

  it('queues during confirmation and withdraws the persisted text and attachment for editing', async () => {
    const controller = useAiConversationController();
    testState.runDetails['run-1'] = { run: { id: 'run-1', conversation_id: 'conversation-1', status: 'waiting_confirmation' } as Api.AI.AgentRun, steps: [] };
    await controller.selectConversation({ id: 'conversation-1' } as Api.AI.Conversation);
    controller.slot.value = { healthy: true } as Api.AI.AgentSlotResolution;
    controller.input.value = 'draft';
    controller.attachments.value = [item];
    testState.createMessage.mockImplementation(async () => {
      testState.queue = [queued];
      return { data: queued };
    });
    await controller.send();
    expect(controller.queuedMessages.value).toEqual([queued]);
    expect(controller.messages.value).toEqual([]);
    expect(controller.activeRunId.value).toBe('run-1');
    expect(testState.startRun).not.toHaveBeenCalled();
    await controller.selectConversation({ id: 'conversation-1' } as Api.AI.Conversation);
    expect(controller.queuedMessages.value).toEqual([queued]);
    testState.download.mockResolvedValue({ data: { attachment: item } });
    testState.cancelMessage.mockResolvedValue({ data: { ...queued, status: 'cancelled' } });
    await controller.withdrawQueuedMessage(queued, true);
    expect(testState.cancelMessage).toHaveBeenCalledWith('q1');
    expect(controller.input.value).toBe('draft');
    expect(controller.attachments.value).toEqual([item]);
    expect(controller.queuedMessages.value).toEqual([]);
  });

  it('marks a queued message for interjection once and resyncs when it was already consumed', async () => {
    const controller = useAiConversationController();
    testState.queue = [queued];
    await controller.selectConversation({ id: 'conversation-1' } as Api.AI.Conversation);
    expect(controller.queuedMessages.value).toEqual([queued]);
    testState.interjectMessage.mockResolvedValue({ data: { ...queued, interject: true } });
    await controller.interjectQueuedMessage(controller.queuedMessages.value[0]);
    expect(testState.interjectMessage).toHaveBeenCalledWith('q1');
    expect(controller.queuedMessages.value[0].interject).toBe(true);
    await controller.interjectQueuedMessage(controller.queuedMessages.value[0]);
    expect(testState.interjectMessage).toHaveBeenCalledTimes(1);
    testState.queue = [];
    testState.interjectMessage.mockResolvedValue({ data: undefined });
    await controller.interjectQueuedMessage({ ...queued, interject: false });
    expect(controller.queuedMessages.value).toEqual([]);
  });

  it('follows the stop response even when there is no live stream in confirmation', async () => {
    const controller = useAiConversationController();
    const detach = controller.attachSurface();
    testState.runDetails['run-1'] = { run: { id: 'run-1', conversation_id: 'conversation-1', status: 'waiting_confirmation', revision: 4 } as Api.AI.AgentRun, steps: [] };
    testState.runDetails.next = { run: { id: 'next', conversation_id: 'conversation-1', status: 'queued' } as Api.AI.AgentRun, steps: [] };
    testState.cancelRun.mockResolvedValue({ data: { run: { ...testState.runDetails['run-1'].run, status: 'cancelled' }, steps: [], follow_up_run_id: 'next' } });
    await controller.selectConversation({ id: 'conversation-1' } as Api.AI.Conversation);
    await controller.stop();
    expect(testState.cancelRun).toHaveBeenCalledWith('run-1', 4);
    expect(testState.subscriptions.map(sub => sub.runId)).toEqual(['next']);
    detach();
  });

  it('consumes by ID and hands the watcher to the run named in the terminal event', async () => {
    const controller = useAiConversationController();
    const detach = controller.attachSurface();
    testState.queue = [queued];
    await controller.selectConversation({ id: 'conversation-1' } as Api.AI.Conversation);
    const subscription = testState.subscriptions[0];
    testState.queue = [];
    subscription.emit({ id: 'e1', run_id: 'run-1', type: 'queue.consumed', sequence: 1, payload: { message_ids: ['q1'] }, created_at: '' });
    expect(controller.queuedMessages.value).toEqual([]);
    testState.runDetails.next = { run: { id: 'next', conversation_id: 'conversation-1', status: 'queued' } as Api.AI.AgentRun, steps: [] };
    subscription.emit({ id: 'e2', run_id: 'run-1', type: 'run.cancelled', sequence: 2, payload: { follow_up_run_id: 'next' }, created_at: '' });
    await flushPromises();
    expect(testState.subscriptions.map(sub => sub.runId)).toEqual(['run-1', 'next']);
    expect(subscription.signal.aborted).toBe(true);
    detach();
  });
});
