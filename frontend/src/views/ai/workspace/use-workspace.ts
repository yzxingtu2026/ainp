import { computed, nextTick, reactive, ref, watch } from 'vue';
import {
  archiveAIConversation,
  cancelAIAgentRun,
  cancelAIQueuedMessage,
  prepareAttachmentDownload,
  cancelAIBackgroundTask,
  createAIConversationForSlot,
  createAIMessage,
  fetchAIAgentRun,
  fetchAIAgentRunEvents,
  fetchAIAgentRuns,
  fetchAIAgentSlot,
  fetchAIBackgroundTasks,
  fetchAIConversations,
  fetchAIMessages,
  fetchAIToolConfirmations,
  interjectAIQueuedMessage,
  restoreAIConversation,
  resumeAIAgentRun,
  retryAIAgentRun,
  startAIAgentRun,
  submitAIPageCapture,
  updateAIConversation
} from '@/service/api';
import {
  agentRunEventDelta,
  agentRunEventReasoningDelta,
  createAgentRunWatcher,
  createSmoothTextBuffer,
  uncommittedRunText
} from '@/service/ai-run-stream';
import { createSmoothScrollFollower } from '@/service/ai-scroll';
import { $t } from '@/locales';
import { capturePageContext, preparePageContextRun } from '@/composables/page-context';
import { router } from '@/router';
import { getStandaloneErrorMessage, isRequestError } from '@/service/request';
import { runFailurePresentation } from '@/components/ai/run-failure-message';
import { runTerminalNotice } from '@/components/ai/run-terminal-notice';
import { latestContextTokens } from '@/components/ai/context-usage';
import { createLatestRequestGate, loadAllCursorPages } from './modules/message-sync';
import { createConversationListStore } from './modules/conversation-list';
import { isWorkspaceDocument } from './modules/document-attachment';
import {
  PAGE_CAPTURE_EVENT_REQUESTED,
  PAGE_CAPTURE_EVENT_SETTLED,
  parsePageCaptureRequestEvent
} from './modules/page-capture';
import { renderBusinessMainContentFile, uploadCapturedPageImage } from './modules/page-capture-render';
import { useRunModelOptions } from '@/composables/use-run-model-options';

export type WorkspaceStatus =
  | 'idle'
  | 'loading'
  | 'running'
  | 'reconnecting'
  | 'waiting_confirmation'
  | 'completed'
  | 'failed'
  | 'cancelled';

const activeConversationStorageKey = 'ainp:ai-assistant:conversation-id';

function storedConversationId() {
  return window.sessionStorage.getItem(activeConversationStorageKey) || '';
}

function storeConversationId(id?: string) {
  if (id) window.sessionStorage.setItem(activeConversationStorageKey, id);
  else window.sessionStorage.removeItem(activeConversationStorageKey);
}

function idempotencyKey(prefix: string) {
  return `${prefix}-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`;
}

function isRunTerminal(status: Api.AI.AgentRunStatus) {
  return status === 'completed' || status === 'failed' || status === 'cancelled';
}

function diagnosticMessage(issue: Api.AI.AgentDiagnosticIssue) {
  if (issue.code === 'model.context_window_missing') return $t('page.aiWorkspace.diagnosticContextWindow');
  if (issue.code === 'model.context_budget_invalid') return $t('page.aiWorkspace.diagnosticContextBudgetInvalid');
  if (issue.code === 'tool.vision_required') return $t('page.aiWorkspace.diagnosticPageCaptureVisionRequired');
  if (issue.code === 'tool.surface_not_projected') return $t('page.aiWorkspace.diagnosticToolSurfaceNotProjected');
  return issue.message;
}

function runFailureMessage(detail: Api.AI.AgentRunDetail) {
  if (detail.run.terminal_message_id) return '';
  const presentation = runFailurePresentation(detail);
  const notice = runTerminalNotice(detail.run) || 'unknown';
  let message = $t(`page.aiRun.terminal.${notice}` as App.I18n.I18nKey);
  if ((detail.run.completed_operation_count || 0) > 0 || presentation.completedToolOperation) {
    message += ` ${$t('page.aiWorkspace.completedToolsPreserved')}`;
  }
  return message;
}

function createAiConversationController() {
  const status = ref<WorkspaceStatus>('loading');
  const error = ref('');
  const slot = ref<Api.AI.AgentSlotResolution | null>(null);
  const activeConversationList = reactive(
    createConversationListStore({
      fetchPage: async (page, pageSize) => {
        const { data } = await fetchAIConversations({
          page,
          page_size: pageSize,
          purpose: 'workspace',
          status: 'active'
        });
        return data;
      }
    })
  );
  const archivedConversationList = reactive(
    createConversationListStore({
      fetchPage: async (page, pageSize) => {
        const { data } = await fetchAIConversations({
          page,
          page_size: pageSize,
          purpose: 'workspace',
          status: 'archived'
        });
        return data;
      }
    })
  );
  const activeConversations = computed(() => activeConversationList.items);
  const archivedConversations = computed(() => archivedConversationList.items);
  const temporaryDraft = ref(false);
  const temporary = computed(() => conversation.value?.temporary ?? temporaryDraft.value);
  const conversation = ref<Api.AI.Conversation | null>(null);
  const runOptions = useRunModelOptions(
    computed(() => conversation.value?.id || ''),
    computed(() => slot.value?.agent_version?.model_alias || '')
  );
  const messages = ref<Api.AI.ConversationMessage[]>([]);
  const queuedMessages = ref<Api.AI.ConversationMessage[]>([]);
  const queueRefreshGate = createLatestRequestGate();
  const backgroundTasks = ref<Api.AI.BackgroundTask[]>([]);
  const confirmations = ref<Api.AI.ToolConfirmation[]>([]);
  const runDetail = ref<Api.AI.AgentRunDetail | null>(null);
  const followUpRunId = computed(() => runDetail.value?.follow_up_run_id);
  const streamingText = ref('');
  const reasoningText = ref('');
  const reasoningActive = ref(false);
  const compacting = ref(false);
  const postCompactionTokens = ref<number | null>(null);
  const contextUsedTokens = computed(
    () =>
      postCompactionTokens.value ??
      runDetail.value?.context_used_tokens ??
      latestContextTokens(runDetail.value?.steps || [])
  );
  const input = ref('');
  const attachments = ref<Api.Attachment.Item[]>([]);
  const busy = ref(false);
  const retrying = ref(false);
  const capturingPage = ref(false);
  const messageListEl = ref<HTMLElement | null>(null);
  const scrollFollower = createSmoothScrollFollower();
  const streamBuffer = createSmoothTextBuffer(delta => {
    streamingText.value += delta;
    void scrollToBottom();
  });
  const reasoningBuffer = createSmoothTextBuffer(delta => {
    reasoningText.value += delta;
    void scrollToBottom();
  });

  function clearStreamingText() {
    streamBuffer.clear();
    reasoningBuffer.clear();
    streamingText.value = '';
    reasoningText.value = '';
    reasoningActive.value = false;
    compacting.value = false;
  }

  let eventCursor = 0;
  let visibleSurfaces = 0;
  let initialized = false;
  let initializePromise: Promise<void> | null = null;
  const handledCaptureRequestIds = new Set<string>();
  const activeCaptureRequestIds = new Set<string>();
  let identityGeneration = 0;
  let pageRun:
    | { id: string; receive: NonNullable<ReturnType<typeof preparePageContextRun>>; seen: Set<string> }
    | undefined;
  const messageRefreshGate = createLatestRequestGate();

  const canSend = computed(() =>
    Boolean(slot.value?.healthy && !busy.value && (input.value.trim() || attachments.value.length > 0))
  );

  const mascotState = computed<'idle' | 'thinking' | 'working' | 'error'>(() => {
    if (status.value === 'failed' || (slot.value && !slot.value.healthy)) return 'error';
    if (capturingPage.value || status.value === 'running' || status.value === 'reconnecting') return 'working';
    if (status.value === 'waiting_confirmation') return 'thinking';
    return 'idle';
  });

  /**
   * 扣除已落库部分后的流式文本。
   * 模型每轮输出会一边发 run.delta（累积为 streamingText）一边在本轮结束后将同文本落库为 assistant 消息，
   * refreshMessages 拉回后若不清理会造成重复渲染；这里减去已落库前缀，
   * 只保留尚未落库的当前轮输出（工具执行等待期间为空，配合思考动画占位）。
   */
  const displayStreamingText = computed(() =>
    uncommittedRunText(streamingText.value, messages.value, runDetail.value?.run.id)
  );

  /** 当前正在运行的 run ID（未运行时为空串），供消息列表标记活跃 run 分组 */
  const activeRunId = computed(() => {
    const run = runDetail.value?.run;
    return run && !isRunTerminal(run.status) ? run.id : '';
  });

  const failedRunId = computed(() => {
    const run = runDetail.value?.run;
    return run?.status === 'failed' ? run.id : '';
  });

  const canRetryFailedRun = computed(() => {
    const run = runDetail.value?.run;
    return Boolean(run && run.status === 'failed' && (run.retryable ?? true) && !busy.value && !retrying.value);
  });

  /** 步骤感知的思考占位提示：根据当前运行中的 step 动态映射图标与文案 */
  const thinkingHint = computed<{ icon: string; text: string; toolName?: string }>(() => {
    if (compacting.value) return { icon: 'mdi:text-box-compress-outline', text: $t('chat.thinkingCompaction') };
    if (capturingPage.value) {
      return { icon: 'mdi:monitor-screenshot', text: $t('chat.thinkingPageCapture') };
    }
    const steps = runDetail.value?.steps || [];
    const running = [...steps].reverse().find(step => step.status === 'running' || step.status === 'waiting');
    if (!running) return { icon: 'mdi:brain-outline', text: $t('chat.thinkingThinking') };
    if (running.type === 'context_assemble') return { icon: 'mdi:file-tree-outline', text: $t('chat.thinkingContext') };
    if (running.type === 'tool_search') return { icon: 'mdi:magnify', text: $t('chat.thinkingToolSearch') };
    if (running.type === 'tool_load') return { icon: 'mdi:package-variant-outline', text: $t('chat.thinkingToolLoad') };
    if (running.type === 'tool_execute') {
      const toolName = typeof running.input_summary?.tool_name === 'string' ? running.input_summary.tool_name : '';
      if (toolName === 'builtin__page_capture') {
        return { icon: 'mdi:monitor-screenshot', text: $t('chat.thinkingPageCapture') };
      }
      return { icon: 'mdi:api', text: $t('chat.thinkingToolExecute'), toolName };
    }
    if (running.type === 'finalize')
      return { icon: 'mdi:message-processing-outline', text: $t('chat.thinkingFinalize') };
    return { icon: 'mdi:brain-outline', text: $t('chat.thinkingThinking') };
  });

  async function scrollToBottom(force = false) {
    const before = messageListEl.value;
    const follow = scrollFollower.shouldFollow(before, force);
    await nextTick();
    scrollFollower.scroll(messageListEl.value, follow);
  }

  async function loadConversations() {
    activeConversationList.reset();
    archivedConversationList.reset();
    await Promise.all([activeConversationList.loadMore(), archivedConversationList.loadMore()]);
  }

  function loadMoreConversations(listStatus: 'active' | 'archived') {
    const list = listStatus === 'archived' ? archivedConversationList : activeConversationList;
    return list.loadMore();
  }

  async function refreshMessages() {
    streamBuffer.flush();
    const currentConversation = conversation.value;
    if (!currentConversation) return false;
    const requestVersion = messageRefreshGate.begin();
    let nextMessages: Api.AI.ConversationMessage[];
    try {
      nextMessages = await loadAllCursorPages<Api.AI.ConversationMessage>(async afterSequence => {
        const { data, error: fetchError } = await fetchAIMessages(currentConversation.id, afterSequence, 100);
        if (fetchError) throw fetchError;
        return data || { items: [], next_sequence: afterSequence, has_more: false };
      });
    } catch {
      return false;
    }
    if (!messageRefreshGate.isCurrent(requestVersion) || conversation.value?.id !== currentConversation.id)
      return false;
    messages.value = nextMessages;
    if (pageRun) {
      const calls = new Map<string, string>();
      for (const message of nextMessages) {
        if (message.run_id !== pageRun.id || message.status !== 'committed') continue;
        for (const part of message.content) {
          const id = part.tool_call_id;
          if (!id) continue;
          if (message.role === 'assistant' && part.type === 'tool_call' && part.tool_name)
            calls.set(id, part.tool_name);
          if (message.role === 'tool' && part.type === 'tool_result' && calls.has(id) && !pageRun.seen.has(id)) {
            pageRun.seen.add(id);
            pageRun.receive(calls.get(id)!, part.result);
          }
        }
      }
    }
    await scrollToBottom();
    return true;
  }

  async function refreshQueue() {
    const id = conversation.value?.id;
    if (!id) return;
    const version = queueRefreshGate.begin();
    try {
      const rows = await loadAllCursorPages<Api.AI.ConversationMessage>(async cursor => {
        const { data, error: fetchError } = await fetchAIMessages(id, cursor, 100, 'queued');
        if (fetchError || !data) throw fetchError;
        return data;
      });
      if (queueRefreshGate.isCurrent(version) && conversation.value?.id === id) queuedMessages.value = rows;
    } catch {
      // Keep the last persisted queue visible until the next successful refresh.
    }
  }

  async function withdrawQueuedMessage(message: Api.AI.ConversationMessage, edit = false) {
    if (busy.value || conversation.value?.id !== message.conversation_id) return;
    busy.value = true;
    try {
      const restored: Api.Attachment.Item[] = [];
      if (edit) {
        for (const part of message.content) {
          const id = part.image_attachment_id || part.file_attachment_id;
          if (!id) continue;
          const { data } = await prepareAttachmentDownload(id);
          if (!data || data.attachment.sha256 !== part.attachment_revision) {
            window.$message?.warning($t('page.aiWorkspace.queueAttachmentUnavailable'));
            return;
          }
          restored.push(data.attachment);
        }
        if (attachments.value.length + restored.length > 4) {
          window.$message?.warning($t('page.aiWorkspace.attachmentLimit'));
          return;
        }
      }
      if (conversation.value?.id !== message.conversation_id) return;
      const { data } = await cancelAIQueuedMessage(message.id);
      if (conversation.value?.id !== message.conversation_id) return;
      if (data?.status === 'cancelled') {
        queueRefreshGate.invalidate();
        queuedMessages.value = queuedMessages.value.filter(item => item.id !== message.id);
        if (edit) {
          const text = message.content
            .filter(part => part.type === 'input_text')
            .map(part => part.text)
            .join('\n');
          input.value = [text, input.value].filter(Boolean).join('\n');
          attachments.value = [...restored, ...attachments.value];
        }
      } else {
        await refreshQueue();
      }
    } finally {
      busy.value = false;
    }
  }

  async function interjectQueuedMessage(message: Api.AI.ConversationMessage) {
    if (busy.value || message.interject || conversation.value?.id !== message.conversation_id) return;
    busy.value = true;
    try {
      const { data } = await interjectAIQueuedMessage(message.id);
      if (conversation.value?.id !== message.conversation_id) return;
      if (data?.status === 'queued' && data.interject) {
        queuedMessages.value = queuedMessages.value.map(item => (item.id === message.id ? data : item));
      } else {
        await refreshQueue();
      }
    } finally {
      busy.value = false;
    }
  }

  async function refreshConfirmations() {
    const { data } = await fetchAIToolConfirmations();
    confirmations.value = (data || []).filter(item => item.status === 'pending');
  }

  function applyRunStatus(run: Api.AI.AgentRun) {
    if (run.status === 'paused' && (capturingPage.value || runDetail.value?.waiting_background_task))
      status.value = 'running';
    else if (run.status === 'waiting_confirmation' || run.status === 'paused') status.value = 'waiting_confirmation';
    else if (run.status === 'completed') status.value = 'completed';
    else if (run.status === 'failed') status.value = 'failed';
    else if (run.status === 'cancelled') status.value = 'cancelled';
    else status.value = 'running';
  }
  function isWaitingBackgroundTask() {
    return Boolean(runDetail.value?.waiting_background_task);
  }

  async function fulfillPageCapture(runId: string, captureRequestId: string) {
    if (
      !captureRequestId ||
      handledCaptureRequestIds.has(captureRequestId) ||
      activeCaptureRequestIds.has(captureRequestId)
    ) {
      return;
    }
    activeCaptureRequestIds.add(captureRequestId);
    capturingPage.value = true;
    status.value = 'running';
    try {
      let file: File;
      try {
        file = await renderBusinessMainContentFile(captureRequestId);
      } catch {
        await submitAIPageCapture(
          {
            capture_request_id: captureRequestId,
            status: 'failed',
            failure_reason: 'render_failed'
          },
          { errorMode: 'silent' }
        );
        return;
      }
      let uploaded: Api.Attachment.Item;
      try {
        uploaded = await uploadCapturedPageImage(file);
      } catch {
        await submitAIPageCapture(
          {
            capture_request_id: captureRequestId,
            status: 'failed',
            failure_reason: 'upload_failed'
          },
          { errorMode: 'silent' }
        );
        return;
      }
      await submitAIPageCapture(
        {
          capture_request_id: captureRequestId,
          status: 'completed',
          attachment_id: uploaded.id,
          attachment_revision: uploaded.sha256
        },
        { errorMode: 'silent' }
      );
    } finally {
      handledCaptureRequestIds.add(captureRequestId);
      activeCaptureRequestIds.delete(captureRequestId);
      capturingPage.value = activeCaptureRequestIds.size > 0;
      const activeRun = runDetail.value?.run;
      if (activeRun && activeRun.id === runId && activeRun.status !== 'cancelled') {
        void watchRun(runId, eventCursor);
      }
    }
  }

  async function inspectPendingCaptureEvents(runId: string) {
    const { data } = await fetchAIAgentRunEvents(runId, 0, 200);
    if (!data?.items?.length) return false;
    const settledIds = new Set<string>();
    const requested: string[] = [];
    for (const item of data.items) {
      eventCursor = Math.max(eventCursor, item.sequence || 0);
      if (item.type === PAGE_CAPTURE_EVENT_SETTLED && typeof item.payload?.capture_request_id === 'string') {
        settledIds.add(item.payload.capture_request_id);
      }
      const parsed = parsePageCaptureRequestEvent(item);
      if (parsed) {
        if (
          parsed.expiresAt &&
          Number.isFinite(Date.parse(parsed.expiresAt)) &&
          Date.parse(parsed.expiresAt) <= Date.now()
        ) {
          settledIds.add(parsed.captureRequestId);
        } else {
          requested.push(parsed.captureRequestId);
        }
      }
    }
    const pendingId = [...requested].reverse().find(id => !settledIds.has(id) && !handledCaptureRequestIds.has(id));
    if (!pendingId) return false;
    void fulfillPageCapture(runId, pendingId);
    return true;
  }

  async function refreshRun(runId: string, refreshContent = false, signal?: AbortSignal, switchRun = false) {
    const { data } = await fetchAIAgentRun(runId);
    if (
      !data ||
      signal?.aborted ||
      !conversation.value ||
      data.run.conversation_id !== conversation.value.id ||
      (runDetail.value && runDetail.value.run.id !== runId && !switchRun)
    )
      return null;
    runDetail.value = data;
    if (data.context_used_tokens === postCompactionTokens.value) postCompactionTokens.value = null;
    if (isRunTerminal(data.run.status)) compacting.value = false;
    applyRunStatus(data.run);
    if (isRunTerminal(data.run.status)) {
      activeCaptureRequestIds.clear();
      capturingPage.value = false;
    }
    if (data.run.status === 'failed' || data.run.status === 'cancelled') error.value = runFailureMessage(data);
    else if (isRunTerminal(data.run.status)) error.value = '';
    if (
      data.run.status === 'waiting_confirmation' ||
      (data.run.status === 'paused' && !capturingPage.value && !data.waiting_background_task)
    ) {
      await refreshConfirmations();
    }
    if (refreshContent || isRunTerminal(data.run.status)) {
      const refreshed = await refreshMessages();
      if (isRunTerminal(data.run.status) && refreshed && !signal?.aborted && runDetail.value?.run.id === runId)
        clearStreamingText();
    }
    return data.run;
  }

  async function followQueueRun(sourceId: string, nextId: string) {
    if (runDetail.value?.run.id !== sourceId) return;
    runWatcher.stop();
    clearStreamingText();
    error.value = '';
    const next = await refreshRun(nextId, true, undefined, true);
    if (!next || runDetail.value?.run.id !== nextId) return;
    eventCursor = 0;
    if (followUpRunId.value) {
      await followQueueRun(nextId, followUpRunId.value);
    } else if (next.status === 'paused' && !isWaitingBackgroundTask()) {
      await inspectPendingCaptureEvents(nextId);
    } else if (!isRunTerminal(next.status) && next.status !== 'waiting_confirmation') {
      void watchRun(nextId);
    }
  }

  function handleEvent(runId: string, event: Api.AI.AgentRunEvent) {
    eventCursor = Math.max(eventCursor, event.sequence || 0);
    if (status.value === 'reconnecting') {
      status.value = 'running';
      error.value = '';
    }
    if (event.type === 'queue.consumed') {
      const ids = event.payload?.message_ids;
      if (Array.isArray(ids)) {
        queueRefreshGate.invalidate();
        queuedMessages.value = queuedMessages.value.filter(message => !ids.includes(message.id));
      }
      void refreshMessages();
      void refreshQueue();
      return;
    }
    if (event.type === 'run.compaction_started') {
      compacting.value = true;
      return;
    }
    if (event.type === 'run.compaction_completed' || event.type === 'run.compaction_failed') {
      compacting.value = false;
      if (event.type === 'run.compaction_completed' && typeof event.payload?.after_estimated_tokens === 'number') {
        postCompactionTokens.value = event.payload.after_estimated_tokens;
      }
      void refreshRun(runId);
      return;
    }
    if (event.type === 'step.started' && event.payload?.type === 'context_assemble') postCompactionTokens.value = null;
    if (event.type === 'run.delta') {
      reasoningBuffer.flush();
      reasoningActive.value = false;
      streamBuffer.enqueue(agentRunEventDelta(event));
      return;
    }
    if (event.type === 'run.reasoning_delta') {
      reasoningActive.value = true;
      reasoningBuffer.enqueue(agentRunEventReasoningDelta(event));
      return;
    }
    if (
      event.type.startsWith('step.') ||
      event.type === 'run.completed' ||
      event.type === 'run.failed' ||
      event.type === 'run.cancelled'
    ) {
      streamBuffer.flush();
      reasoningBuffer.flush();
      reasoningActive.value = false;
    }
    if (event.type === PAGE_CAPTURE_EVENT_REQUESTED) {
      const parsed = parsePageCaptureRequestEvent(event);
      if (parsed) {
        void fulfillPageCapture(runId, parsed.captureRequestId);
      }
      void refreshRun(runId);
      void refreshMessages();
      return;
    }
    if (event.type === PAGE_CAPTURE_EVENT_SETTLED) {
      if (typeof event.payload?.capture_request_id === 'string') {
        handledCaptureRequestIds.add(event.payload.capture_request_id);
        activeCaptureRequestIds.delete(event.payload.capture_request_id);
        capturingPage.value = activeCaptureRequestIds.size > 0;
      }
      void refreshRun(runId, true);
      return;
    }
    if (event.type === 'run.waiting_confirmation' || event.type === 'run.paused') {
      if (event.type === 'run.paused' && event.payload?.reason === 'waiting_page_capture') {
        const requestId = typeof event.payload?.capture_request_id === 'string' ? event.payload.capture_request_id : '';
        if (requestId) void fulfillPageCapture(runId, requestId);
      }
      void refreshRun(runId, true);
      return;
    }
    if (event.type === 'run.completed' || event.type === 'run.failed' || event.type === 'run.cancelled') {
      activeCaptureRequestIds.clear();
      capturingPage.value = false;
      void refreshQueue();
      if (typeof event.payload?.follow_up_run_id === 'string') {
        void followQueueRun(runId, event.payload.follow_up_run_id);
        return;
      }
      void refreshRun(runId, true);
      return;
    }
    if (event.type.startsWith('step.') || event.type.startsWith('run.')) {
      void refreshRun(runId);
      // 工具调用/结果消息随 step 事件实时写入后端，同步拉取以便对话区实时展示工具活动
      void refreshMessages();
    }
  }

  const runWatcher = createAgentRunWatcher({
    onEvent: handleEvent,
    async onSnapshot(runId, signal) {
      const run = await refreshRun(runId, true, signal);
      const nextId = followUpRunId.value;
      if (!signal.aborted && nextId && run?.id === runId) {
        await followQueueRun(runId, nextId);
        return true;
      }
      return Boolean(
        run &&
        (isRunTerminal(run.status) ||
          run.status === 'waiting_confirmation' ||
          (run.status === 'paused' && !runDetail.value?.waiting_background_task))
      );
    },
    onReconnect(cause) {
      status.value = 'reconnecting';
      error.value = getStandaloneErrorMessage(cause, $t('page.aiWorkspace.reconnectFallback'));
    }
  });

  async function watchRun(runId: string, afterSequence = 0) {
    eventCursor = afterSequence;
    status.value = 'running';
    if (visibleSurfaces === 0) return;
    await runWatcher.watch(runId, afterSequence);
  }

  function attachSurface() {
    const wasHidden = visibleSurfaces === 0;
    visibleSurfaces += 1;
    if (wasHidden && initialized) {
      const run = runDetail.value?.run;
      if (
        run &&
        !isRunTerminal(run.status) &&
        run.status !== 'waiting_confirmation' &&
        (run.status !== 'paused' || runDetail.value?.waiting_background_task)
      ) {
        void watchRun(run.id, eventCursor);
      }
    }
    let detached = false;
    return () => {
      if (detached) return;
      detached = true;
      visibleSurfaces -= 1;
      if (visibleSurfaces === 0) {
        runWatcher.stop();
        messageRefreshGate.invalidate();
        scrollFollower.stop();
      }
    };
  }

  async function selectConversation(item: Api.AI.Conversation) {
    runWatcher.stop();
    messageRefreshGate.invalidate();
    conversation.value = item;
    storeConversationId(item.id);
    messages.value = [];
    queuedMessages.value = [];
    queueRefreshGate.invalidate();
    runDetail.value = null;
    compacting.value = false;
    postCompactionTokens.value = null;
    confirmations.value = [];
    clearStreamingText();
    error.value = '';
    status.value = 'loading';
    await Promise.all([refreshMessages(), refreshQueue()]);
    if (conversation.value?.id !== item.id) return;
    await scrollToBottom(true);
    const { data } = await fetchAIAgentRuns({
      page: 1,
      page_size: 1,
      conversation_id: item.id
    });
    if (conversation.value?.id !== item.id) return;
    const listed = data?.items?.[0];
    if (listed) {
      const latest = await refreshRun(listed.id);
      if (!latest) return;
      if (followUpRunId.value) {
        await followQueueRun(latest.id, followUpRunId.value);
        return;
      }
      if (latest.status === 'paused' && !isWaitingBackgroundTask()) {
        await inspectPendingCaptureEvents(latest.id);
      } else if (!isRunTerminal(latest.status) && latest.status !== 'waiting_confirmation') {
        void watchRun(latest.id);
      }
    } else {
      status.value = 'idle';
    }
  }

  function newConversation() {
    temporaryDraft.value = false;
    runWatcher.stop();
    messageRefreshGate.invalidate();
    activeCaptureRequestIds.clear();
    capturingPage.value = false;
    conversation.value = null;
    storeConversationId();
    messages.value = [];
    queuedMessages.value = [];
    queueRefreshGate.invalidate();
    confirmations.value = [];
    runDetail.value = null;
    compacting.value = false;
    postCompactionTokens.value = null;
    clearStreamingText();
    input.value = '';
    attachments.value = [];
    error.value = '';
    status.value = 'idle';
  }

  function newTemporaryConversation() {
    newConversation();
    temporaryDraft.value = true;
  }

  async function ensureConversation(title: string) {
    if (conversation.value) return conversation.value;
    const generation = identityGeneration;
    const { data, error: createError } = await createAIConversationForSlot('workspace.default', {
      fallback_title: true,
      title: title.slice(0, 64) || $t('page.aiWorkspace.newConversation'),
      temporary: temporaryDraft.value,
      visibility: 'private'
    });
    if (generation !== identityGeneration) throw new Error($t('page.aiWorkspace.sendFailed'));
    if (createError || !data) throw createError || new Error($t('page.aiWorkspace.createFailed'));
    conversation.value = data;
    storeConversationId(data.id);
    activeConversationList.prepend(data);
    return data;
  }

  async function send() {
    if (!canSend.value) return;
    const selection = runOptions.snapshot();
    const requestedModelOptions = runOptions.requestOptions();
    const generation = identityGeneration;
    const text = input.value.trim();
    const selectedAttachments = [...attachments.value];
    busy.value = true;
    error.value = '';
    try {
      const page = capturePageContext(router.currentRoute.value);
      const receive = preparePageContextRun(page, Boolean(activeRunId.value));
      const current = await ensureConversation(text);
      if (generation !== identityGeneration) return;
      runOptions.carryTo(current.id, selection);
      const content: Api.AI.ConversationContentPart[] = [];
      if (text) content.push({ type: 'input_text', text });
      for (const attachment of selectedAttachments) {
        if (isWorkspaceDocument(attachment)) {
          content.push({
            type: 'input_file',
            file_attachment_id: attachment.id,
            attachment_revision: attachment.sha256
          });
        } else {
          content.push({
            type: 'input_image',
            image_attachment_id: attachment.id,
            attachment_revision: attachment.sha256,
            detail: 'auto'
          });
        }
      }
      const { data: userMessage, error: messageError } = await createAIMessage(
        { conversation_id: current.id, role: 'user', content, tool_permission_mode: selection.toolPermissionMode },
        idempotencyKey('workspace-message')
      );
      if (messageError || !userMessage) throw messageError || new Error($t('page.aiWorkspace.sendFailed'));
      if (conversation.value?.id !== current.id) return;
      input.value = '';
      attachments.value = [];
      if (userMessage.status === 'queued') {
        queueRefreshGate.invalidate();
        if (!queuedMessages.value.some(item => item.id === userMessage.id)) queuedMessages.value.push(userMessage);
        await refreshQueue();
        return;
      }
      if (userMessage.status !== 'committed') return;
      runWatcher.stop();
      clearStreamingText();
      runDetail.value = null;
      postCompactionTokens.value = null;
      messages.value.push(userMessage);
      await scrollToBottom(true);
      status.value = 'running';
      const { data: started, error: runError } = await startAIAgentRun(
        {
          conversation_id: current.id,
          trigger_message_id: userMessage.id,
          page_context: page,
          ...requestedModelOptions
        },
        idempotencyKey('workspace-run')
      );
      if (generation !== identityGeneration || conversation.value?.id !== current.id) return;
      if (runError || !started) throw runError || new Error($t('page.aiWorkspace.runFailed'));
      pageRun = receive ? { id: started.id, receive, seen: new Set() } : undefined;
      runDetail.value = { run: started, steps: [] };
      void watchRun(started.id);
    } catch (cause) {
      if (generation !== identityGeneration) return;
      if (!activeRunId.value) status.value = 'failed';
      if (!isRequestError(cause)) {
        error.value = getStandaloneErrorMessage(cause, $t('page.aiWorkspace.unavailableGeneric'));
      }
    } finally {
      if (generation === identityGeneration) busy.value = false;
    }
  }

  async function stop() {
    const run = runDetail.value?.run;
    if (!run || isRunTerminal(run.status)) return;
    const { data } = await cancelAIAgentRun(run.id, run.revision);
    if (runDetail.value?.run.id !== run.id) return;
    if (!data) {
      await refreshRun(run.id);
      if (runDetail.value?.run.id === run.id && followUpRunId.value) {
        await followQueueRun(run.id, followUpRunId.value);
      }
      return;
    }
    runDetail.value = data;
    if (data.follow_up_run_id) {
      void refreshQueue();
      await followQueueRun(run.id, data.follow_up_run_id);
      return;
    }
    runWatcher.stop();
    activeCaptureRequestIds.clear();
    capturingPage.value = false;
    applyRunStatus(data.run);
    clearStreamingText();
    await Promise.all([refreshMessages(), refreshQueue()]);
  }

  async function renameConversation(item: Api.AI.Conversation, title: string) {
    const { data } = await updateAIConversation(item.id, title, item.revision);
    if (!data) return;
    Object.assign(item, data);
    if (conversation.value?.id === data.id) conversation.value = data;
  }

  async function archiveConversation(item: Api.AI.Conversation) {
    const { data } = await archiveAIConversation(item.id, item.revision);
    if (!data) return;
    activeConversationList.remove(item.id);
    archivedConversationList.prepend(data);
    if (conversation.value?.id === item.id) newConversation();
  }

  async function restoreConversation(item: Api.AI.Conversation) {
    const { data } = await restoreAIConversation(item.id, item.revision);
    if (!data) return;
    archivedConversationList.remove(item.id);
    activeConversationList.prepend(data);
  }

  async function onConfirmationResolved(_status?: 'approved' | 'rejected', _result?: Api.AI.ToolResult) {
    await refreshConfirmations();
    const run = runDetail.value?.run;
    if (run) void watchRun(run.id, eventCursor);
  }

  async function inspectRun(runId?: string) {
    if (!runId || runDetail.value?.run.id === runId) return runDetail.value;
    if (activeRunId.value && activeRunId.value !== runId) return runDetail.value;
    const { data } = await fetchAIAgentRun(runId);
    if (data) runDetail.value = data;
    return data || null;
  }

  async function retryRun(targetRunId?: string) {
    if (retrying.value || busy.value) return;
    let target = runDetail.value;
    if (targetRunId && target?.run.id !== targetRunId) {
      const { data } = await fetchAIAgentRun(targetRunId);
      if (data) target = data;
    }
    if (!target || target.run.status !== 'failed' || !(target.run.retryable ?? true)) return;
    retrying.value = true;
    error.value = '';
    try {
      const { data, error: retryError } = await retryAIAgentRun(target.run.id, target.run.revision);
      if (retryError || !data) return;
      runDetail.value = data;
      clearStreamingText();
      eventCursor = 0;
      await scrollToBottom(true);
      void watchRun(data.run.id, 0);
    } finally {
      retrying.value = false;
    }
  }

  async function resumeRun() {
    const run = runDetail.value?.run;
    if (!run || (run.status !== 'waiting_confirmation' && run.status !== 'paused')) return;
    const { data, error: resumeError } = await resumeAIAgentRun(run.id, run.revision);
    if (resumeError || !data) return;
    runDetail.value = data;
    void watchRun(data.run.id, eventCursor);
  }

  async function initialize() {
    if (initialized) return;
    if (initializePromise) return initializePromise;
    initializePromise = (async () => {
      status.value = 'loading';
      error.value = '';
      const [slotResult] = await Promise.all([
        fetchAIAgentSlot('workspace.default'),
        loadConversations(),
        runOptions.load()
      ]);
      slot.value = slotResult.data || null;
      if (slotResult.error || !slot.value) error.value = $t('page.aiWorkspace.slotResolveFailed');
      else if (!slot.value.healthy) error.value = slot.value.diagnostics.map(diagnosticMessage).join('；');
      initialized = true;
      const previousId = storedConversationId();
      const previous = activeConversations.value.find(item => item.id === previousId);
      if (previous) await selectConversation(previous);
      else {
        if (previousId) storeConversationId();
        status.value = slot.value?.healthy ? 'idle' : 'failed';
      }
    })();
    try {
      await initializePromise;
    } finally {
      initializePromise = null;
    }
  }

  async function refreshBackgroundTasks() {
    const conversationId = conversation.value?.id;
    if (!conversationId) {
      backgroundTasks.value = [];
      return;
    }
    const previous = new Map(backgroundTasks.value.map(task => [task.id, task.status]));
    const { data } = await fetchAIBackgroundTasks(conversationId);
    if (conversation.value?.id !== conversationId || !data) return;
    backgroundTasks.value = data;
    if (
      data.some(
        task =>
          previous.has(task.id) && previous.get(task.id) !== task.status && !['queued', 'running'].includes(task.status)
      )
    ) {
      void refreshMessages();
    }
    // follow-up Run 可能晚于任务终态tick才诞生（失败通知等源 run 终态），
    // 一次性拾取会漏；按 followup 状态签名持续跟踪直到其终态。
    const followups = data.filter(task => task.followup_run_id);
    const signature = followups.map(task => `${task.id}:${task.followup_run_id}:${task.followup_status}`).join('|');
    const composing = followups.some(
      task =>
        task.followup_status && !isRunTerminal(task.followup_status) && task.followup_status !== 'waiting_confirmation'
    );
    if (signature !== followupSignature || composing) {
      followupSignature = signature;
      void refreshMessages();
      const target = followups.find(task => task.followup_run_id !== runDetail.value?.run.id);
      if (target?.followup_run_id) {
        const run = await refreshRun(target.followup_run_id, true, undefined, true);
        if (conversation.value?.id !== conversationId) return;
        if (run && !isRunTerminal(run.status) && run.status !== 'waiting_confirmation') void watchRun(run.id);
      }
    }
  }

  async function cancelBackgroundTask(id: string) {
    const { error: cancelError } = await cancelAIBackgroundTask(id);
    if (!cancelError) await refreshBackgroundTasks();
  }

  function locateRunMessage(runId: string) {
    const target = messageListEl.value?.querySelector(`[data-run-id="${runId}"]`);
    target?.scrollIntoView({ behavior: 'smooth', block: 'center' });
  }

  let taskPollTimer: ReturnType<typeof setInterval> | null = null;
  let followupSignature = '';
  function startTaskPolling() {
    if (taskPollTimer) clearInterval(taskPollTimer);
    taskPollTimer = setInterval(() => {
      void refreshBackgroundTasks();
      if (!activeConversationList.items.some(item => item.auto_title_state)) return;
      void (async () => {
        const { data } = await fetchAIConversations(
          { status: 'active', purpose: 'workspace', page: 1, page_size: 20 },
          { errorMode: 'silent' }
        );
        if (!data) return;
        for (const item of data.items || []) activeConversationList.update(item);
        const current = conversation.value;
        if (!current || current.temporary) return;
        const refreshed = (data.items || []).find(item => item.id === current.id);
        if (refreshed) conversation.value = { ...current, ...refreshed };
      })();
    }, 4000);
  }
  startTaskPolling();
  watch(
    () => conversation.value?.id,
    () => {
      followupSignature = '';
      void refreshBackgroundTasks();
    }
  );

  function dispose() {
    runWatcher.stop();
    scrollFollower.stop();
    streamBuffer.clear();
    activeCaptureRequestIds.clear();
    capturingPage.value = false;
    messageRefreshGate.invalidate();
    if (taskPollTimer) clearInterval(taskPollTimer);
    taskPollTimer = null;
  }

  function reset() {
    identityGeneration++;
    temporaryDraft.value = false;
    pageRun = undefined;
    dispose();
    handledCaptureRequestIds.clear();
    followupSignature = '';
    initialized = false;
    initializePromise = null;
    eventCursor = 0;
    status.value = 'loading';
    error.value = '';
    slot.value = null;
    activeConversationList.reset();
    archivedConversationList.reset();
    conversation.value = null;
    messages.value = [];
    queuedMessages.value = [];
    queueRefreshGate.invalidate();
    confirmations.value = [];
    runDetail.value = null;
    postCompactionTokens.value = null;
    clearStreamingText();
    input.value = '';
    attachments.value = [];
    busy.value = false;
    retrying.value = false;
    messageListEl.value = null;
    backgroundTasks.value = [];
    startTaskPolling();
    storeConversationId();
  }

  return {
    status,
    error,
    slot,
    modelOptions: runOptions,
    activeConversations,
    archivedConversations,
    activeConversationList,
    archivedConversationList,
    loadMoreConversations,
    conversation,
    messages,
    queuedMessages,
    withdrawQueuedMessage,
    interjectQueuedMessage,
    backgroundTasks,
    confirmations,
    runDetail,
    displayStreamingText,
    reasoningText,
    reasoningActive,
    compacting,
    contextUsedTokens,
    activeRunId,
    failedRunId,
    canRetryFailedRun,
    retrying,
    thinkingHint,
    capturingPage,
    input,
    attachments,
    busy,
    canSend,
    mascotState,
    messageListEl,
    attachSurface,
    initialize,
    selectConversation,
    newConversation,
    newTemporaryConversation,
    temporary,
    send,
    stop,
    inspectRun,
    retryRun,
    resumeRun,
    renameConversation,
    archiveConversation,
    restoreConversation,
    onConfirmationResolved,
    refreshMessages,
    refreshBackgroundTasks,
    cancelBackgroundTask,
    locateRunMessage,
    dispose,
    reset
  };
}

export type AiConversationController = ReturnType<typeof createAiConversationController>;

let sharedController: AiConversationController | null = null;

export function useAiConversationController() {
  sharedController ||= createAiConversationController();
  return sharedController;
}

export const useWorkspace = useAiConversationController;
