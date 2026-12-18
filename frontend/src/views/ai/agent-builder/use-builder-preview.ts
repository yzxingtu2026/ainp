import { computed, nextTick, onBeforeUnmount, ref, type Ref } from 'vue';
import { $t } from '@/locales';
import {
  archiveAIConversation,
  cancelAIAgentRun,
  createAIConversation,
  createAIMessage,
  fetchAIAgentRun,
  fetchAIMessages,
  fetchAIToolConfirmations,
  materializeAIAgentPreview,
  startAIAgentRun,
  submitAIPageCapture
} from '@/service/api';
import {
  agentRunEventDelta,
  agentRunEventReasoningDelta,
  createAgentRunWatcher,
  createSmoothTextBuffer,
  uncommittedRunReasoning,
  uncommittedRunText
} from '@/service/ai-run-stream';
import { createSmoothScrollFollower } from '@/service/ai-scroll';
import { getStandaloneErrorMessage, isRequestError } from '@/service/request';
import { PAGE_CAPTURE_EVENT_REQUESTED, parsePageCaptureRequestEvent } from '../workspace/modules/page-capture';
import { renderBusinessMainContentFile, uploadCapturedPageImage } from '../workspace/modules/page-capture-render';
import { useRunModelOptions } from '@/composables/use-run-model-options';
import { latestContextTokens } from '@/components/ai/context-usage';

export type BuilderPreviewStatus =
  | 'idle'
  | 'materializing'
  | 'running'
  | 'waiting_confirmation'
  | 'completed'
  | 'failed'
  | 'cancelled'
  | 'stopped';

function newIdempotencyKey(prefix: string) {
  return `${prefix}-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`;
}

function messageText(msg: Api.AI.ConversationMessage): string {
  return (msg.content || [])
    .map(part => {
      if (part.type === 'input_text' || part.type === 'output_text') return part.text || '';
      return '';
    })
    .filter(Boolean)
    .join('\n');
}

export function useBuilderPreview(options: {
  agent: Ref<Api.AI.AgentDetail | null>;
  draft: {
    model_alias: string;
    tenant_instructions: string;
    temperature: number;
    top_p: number;
    max_output_tokens: number;
    memory_inherit: boolean;
    memory_enabled: boolean;
    memory_extraction_alias: string;
    memory_consolidation_alias: string;
    memory_agent_scope: boolean;
    memory_auto_learning: boolean;
    memory_experience: boolean;
    memory_history: boolean;
    revision: number;
  };
  diagnostics: Ref<Api.AI.AgentDiagnostics | null>;
  dirty: Ref<boolean>;
  supportsVision: Ref<boolean>;
}) {
  const status = ref<BuilderPreviewStatus>('idle');
  const error = ref('');
  const input = ref('');
  const images = ref<Api.Attachment.Item[]>([]);
  const messages = ref<Api.AI.ConversationMessage[]>([]);
  const confirmations = ref<Api.AI.ToolConfirmation[]>([]);
  const conversation = ref<Api.AI.Conversation | null>(null);
  const runOptions = useRunModelOptions(
    computed(() => conversation.value?.id || ''),
    computed(() => options.draft.model_alias)
  );
  void runOptions.load();
  const run = ref<Api.AI.AgentRun | null>(null);
  const previewVersionId = ref('');
  const busy = ref(false);
  /** 流式助手正文（来自 run.delta，尚未落库消息时展示） */
  const streamingText = ref('');
  const reasoningText = ref('');
  const reasoningActive = ref(false);
  const streaming = ref(false);
  const currentStepType = ref('');
  const compacting = ref(false);
  const contextUsedTokens = ref(0);
  const postCompactionTokens = ref<number | null>(null);
  const messageListEl = ref<HTMLElement | null>(null);
  const scrollFollower = createSmoothScrollFollower();
  const streamBuffer = createSmoothTextBuffer(delta => {
    streamingText.value += delta;
    void scrollMessagesToBottom();
  });
  const reasoningBuffer = createSmoothTextBuffer(delta => {
    reasoningText.value += delta;
    void scrollMessagesToBottom();
  });

  let eventCursor = 0;
  let snapshotTimer: number | null = null;
  const handledCaptureRequestIds = new Set<string>();

  async function fulfillPreviewPageCapture(runId: string, captureRequestId: string) {
    if (!captureRequestId || handledCaptureRequestIds.has(captureRequestId)) return;
    handledCaptureRequestIds.add(captureRequestId);
    currentStepType.value = $t('chat.thinkingPageCapture');
    try {
      const file = await renderBusinessMainContentFile(captureRequestId);
      const uploaded = await uploadCapturedPageImage(file);
      await submitAIPageCapture(
        {
          capture_request_id: captureRequestId,
          status: 'completed',
          attachment_id: uploaded.id,
          attachment_revision: uploaded.sha256
        },
        { errorMode: 'silent' }
      );
    } catch {
      await submitAIPageCapture(
        {
          capture_request_id: captureRequestId,
          status: 'failed',
          failure_reason: 'render_failed'
        },
        { errorMode: 'silent' }
      );
    }
    void watchRun(runId);
  }

  const canSend = computed(() => {
    if (!options.agent.value) return false;
    if (busy.value) return false;
    if (!options.draft.model_alias.trim()) return false;
    if (options.agent.value.status === 'disabled') return false;
    if (!input.value.trim() && images.value.length === 0) return false;
    if (images.value.length > 0 && !options.supportsVision.value) return false;
    if (images.value.some(item => !item.sha256)) return false;
    return true;
  });

  const runSummary = computed(() => {
    if (error.value) return error.value;
    if (streaming.value && streamingText.value) {
      return `${run.value?.status || 'running'} · streaming`;
    }
    if (currentStepType.value && status.value === 'running') {
      return `${run.value?.status || 'running'} · ${currentStepType.value}`;
    }
    if (run.value) return `${run.value.status} · steps ${run.value.current_step}`;
    if (status.value === 'idle') return $t('page.agentBuilder.previewIdleSummary');
    return status.value;
  });

  const displayStreamingText = computed(() => uncommittedRunText(streamingText.value, messages.value, run.value?.id));
  const displayReasoningText = computed(() =>
    uncommittedRunReasoning(reasoningText.value, messages.value, run.value?.id)
  );

  async function scrollMessagesToBottom() {
    const follow = scrollFollower.shouldFollow(messageListEl.value);
    await nextTick();
    scrollFollower.scroll(messageListEl.value, follow);
  }

  async function refreshMessages() {
    reasoningBuffer.flush();
    streamBuffer.flush();
    const conversationId = conversation.value?.id;
    if (!conversationId) return;
    const { data } = await fetchAIMessages(conversationId, 0, 100);
    if (conversation.value?.id !== conversationId) return;
    messages.value = data?.items || [];
    if (streamingText.value && !displayStreamingText.value) streaming.value = false;
    await scrollMessagesToBottom();
  }

  async function refreshConfirmations() {
    const { data } = await fetchAIToolConfirmations();
    confirmations.value = (data || []).filter(item => item.status === 'pending');
  }

  function clearStreaming() {
    streamBuffer.clear();
    reasoningBuffer.clear();
    streamingText.value = '';
    reasoningText.value = '';
    reasoningActive.value = false;
    streaming.value = false;
    currentStepType.value = '';
    compacting.value = false;
  }

  function appendStreamDelta(delta: string) {
    if (!delta) return;
    streaming.value = true;
    streamBuffer.enqueue(delta);
  }

  async function ensureConversation(versionId: string) {
    if (
      conversation.value &&
      conversation.value.agent_version_id === versionId &&
      conversation.value.status === 'active'
    ) {
      return conversation.value;
    }
    if (conversation.value) {
      try {
        await archiveAIConversation(conversation.value.id, conversation.value.revision);
      } catch {
        /* best-effort */
      }
      conversation.value = null;
      messages.value = [];
      contextUsedTokens.value = 0;
      postCompactionTokens.value = null;
      clearStreaming();
    }
    const { data, error: createError } = await createAIConversation({
      agent_id: options.agent.value!.id,
      agent_version_id: versionId,
      purpose: 'builder_preview',
      visibility: 'private',
      title: $t('page.agentBuilder.previewConversationTitle')
    });
    if (createError || !data) throw createError || new Error($t('page.agentBuilder.previewConversationFailed'));
    conversation.value = data;
    previewVersionId.value = versionId;
    return data;
  }

  async function materializeIfNeeded() {
    const agent = options.agent.value!;
    status.value = 'materializing';
    const { data, error: matError } = await materializeAIAgentPreview({
      agent_id: agent.id,
      model_alias: options.draft.model_alias,
      tenant_instructions: options.draft.tenant_instructions,
      generation_config: {
        temperature: options.draft.temperature,
        top_p: options.draft.top_p,
        max_output_tokens: options.draft.max_output_tokens
      },
      tool_policy: {},
      memory_policy: options.draft.memory_inherit
        ? undefined
        : {
            enabled: options.draft.memory_enabled,
            extraction_model_alias: options.draft.memory_extraction_alias,
            consolidation_model_alias: options.draft.memory_consolidation_alias,
            agent_specific_scope: options.draft.memory_agent_scope,
            disable_auto_learning: !options.draft.memory_auto_learning,
            disable_experience: !options.draft.memory_experience,
            disable_history_reference: !options.draft.memory_history,
            max_candidates_per_turn: 8,
            max_consolidation_items: 50,
            max_recall_items: 10,
            max_recall_tokens: 2000,
            policy_version: '1',
            prompt_version: '1',
            schema_version: '1'
          },
      revision: options.draft.revision
    });
    if (matError || !data) throw matError || new Error($t('page.agentBuilder.previewMaterializeFailed'));
    if (previewVersionId.value && previewVersionId.value !== data.id && conversation.value) {
      try {
        await archiveAIConversation(conversation.value.id, conversation.value.revision);
      } catch {
        /* ignore */
      }
      conversation.value = null;
      messages.value = [];
      contextUsedTokens.value = 0;
      postCompactionTokens.value = null;
      clearStreaming();
    }
    previewVersionId.value = data.id;
    return data.id;
  }

  async function applyRunSnapshot(runId: string, opts: { refreshMsgs?: boolean } = {}, signal?: AbortSignal) {
    const { data } = await fetchAIAgentRun(runId);
    if (signal?.aborted || !data?.run || run.value?.id !== runId || data.run.conversation_id !== conversation.value?.id)
      return null;
    run.value = data.run;
    if (data.context_used_tokens === postCompactionTokens.value) postCompactionTokens.value = null;
    contextUsedTokens.value = postCompactionTokens.value ?? data.context_used_tokens ?? latestContextTokens(data.steps || []);
    if (['completed', 'failed', 'cancelled'].includes(data.run.status)) compacting.value = false;
    if (data.run.status === 'waiting_confirmation' || data.run.status === 'paused') {
      status.value = 'waiting_confirmation';
      await refreshConfirmations();
    } else if (data.run.status === 'completed') status.value = 'completed';
    else if (data.run.status === 'failed') status.value = 'failed';
    else if (data.run.status === 'cancelled') status.value = 'cancelled';
    else if (data.run.status === 'queued') status.value = 'running';
    else status.value = 'running';

    const terminal =
      data.run.status === 'completed' ||
      data.run.status === 'failed' ||
      data.run.status === 'cancelled' ||
      data.run.status === 'waiting_confirmation' ||
      data.run.status === 'paused';
    if (opts.refreshMsgs || terminal) {
      await refreshMessages();
      if (signal?.aborted || run.value?.id !== runId) return null;
      if (terminal && data.run.status !== 'waiting_confirmation' && data.run.status !== 'paused') {
        clearStreaming();
      }
    }
    return data.run;
  }

  function scheduleSnapshot(runId: string, refreshMsgs = false) {
    if (snapshotTimer != null) window.clearTimeout(snapshotTimer);
    snapshotTimer = window.setTimeout(() => {
      snapshotTimer = null;
      void applyRunSnapshot(runId, { refreshMsgs });
    }, 200);
  }

  function handleRunEvent(runId: string, event: Api.AI.AgentRunEvent) {
    error.value = '';
    if (event.type !== 'run.reasoning_delta' && event.type !== 'run.queued' && event.type !== 'run.started') {
      reasoningActive.value = false;
    }
    if (typeof event.sequence === 'number') {
      eventCursor = Math.max(eventCursor, event.sequence);
    }
    if (event.type === 'run.compaction_started') {
      compacting.value = true;
      currentStepType.value = $t('chat.thinkingCompaction');
      return;
    }
    if (event.type === 'run.compaction_completed' || event.type === 'run.compaction_failed') {
      compacting.value = false;
      currentStepType.value = '';
      if (event.type === 'run.compaction_completed' && typeof event.payload?.after_estimated_tokens === 'number') {
        postCompactionTokens.value = event.payload.after_estimated_tokens;
        contextUsedTokens.value = postCompactionTokens.value;
      }
      scheduleSnapshot(runId);
      return;
    }
    switch (event.type) {
      case 'run.queued':
      case 'run.started':
        status.value = 'running';
        if (run.value) run.value = { ...run.value, status: event.type === 'run.queued' ? 'queued' : 'running' };
        scheduleSnapshot(runId);
        break;
      case 'step.started': {
        if (event.payload?.type === 'context_assemble') postCompactionTokens.value = null;
        reasoningBuffer.flush();
        streamBuffer.flush();
        status.value = 'running';
        const stepType = typeof event.payload?.type === 'string' ? event.payload.type : '';
        currentStepType.value = stepType;
        if (stepType === 'model' || stepType === 'finalize') {
          streaming.value = true;
        } else {
          streaming.value = false;
          streamBuffer.clear();
          streamingText.value = '';
          void refreshMessages();
        }
        scheduleSnapshot(runId, stepType !== 'model' && stepType !== 'finalize');
        break;
      }
      case 'step.completed': {
        reasoningBuffer.flush();
        streamBuffer.flush();
        const stepType = typeof event.payload?.type === 'string' ? String(event.payload.type) : currentStepType.value;
        currentStepType.value = stepType;
        // 模型正文仍由 run.delta 展示；工具步骤完成后立即刷新配对响应。
        if (stepType !== 'model' && stepType !== 'finalize') void refreshMessages();
        scheduleSnapshot(runId, stepType !== 'model' && stepType !== 'finalize');
        break;
      }
      case 'step.failed':
      case 'step.waiting':
        reasoningBuffer.flush();
        streamBuffer.flush();
        currentStepType.value =
          typeof event.payload?.type === 'string' ? String(event.payload.type) : currentStepType.value;
        void refreshMessages();
        scheduleSnapshot(runId, true);
        break;
      case 'run.delta':
        reasoningBuffer.flush();
        reasoningActive.value = false;
        appendStreamDelta(agentRunEventDelta(event));
        break;
      case 'run.reasoning_delta':
        reasoningActive.value = true;
        reasoningBuffer.enqueue(agentRunEventReasoningDelta(event));
        break;
      case PAGE_CAPTURE_EVENT_REQUESTED: {
        const parsed = parsePageCaptureRequestEvent(event);
        if (parsed) void fulfillPreviewPageCapture(runId, parsed.captureRequestId);
        break;
      }
      case 'run.waiting_confirmation':
      case 'run.paused':
        reasoningBuffer.flush();
        streamBuffer.flush();
        if (event.type === 'run.paused' && event.payload?.reason === 'waiting_page_capture') {
          const requestId =
            typeof event.payload?.capture_request_id === 'string' ? event.payload.capture_request_id : '';
          if (requestId) void fulfillPreviewPageCapture(runId, requestId);
          break;
        }
        status.value = 'waiting_confirmation';
        void applyRunSnapshot(runId, { refreshMsgs: true });
        break;
      case 'run.completed':
        reasoningBuffer.flush();
        streamBuffer.flush();
        status.value = 'completed';
        void applyRunSnapshot(runId, { refreshMsgs: true });
        break;
      case 'run.failed':
        reasoningBuffer.flush();
        streamBuffer.flush();
        status.value = 'failed';
        void applyRunSnapshot(runId, { refreshMsgs: true });
        break;
      case 'run.cancelled':
        reasoningBuffer.flush();
        streamBuffer.flush();
        status.value = 'cancelled';
        void applyRunSnapshot(runId, { refreshMsgs: true });
        break;
      default:
        scheduleSnapshot(runId);
    }
  }

  const runWatcher = createAgentRunWatcher({
    onEvent: handleRunEvent,
    async onSnapshot(runId, signal) {
      const current = await applyRunSnapshot(runId, { refreshMsgs: true }, signal);
      return Boolean(
        current && ['completed', 'failed', 'cancelled', 'waiting_confirmation', 'paused'].includes(current.status)
      );
    },
    onReconnect(cause) {
      error.value = getStandaloneErrorMessage(cause, $t('page.agentBuilder.previewFailed'));
    }
  });

  async function watchRun(runId: string, afterSequence = eventCursor) {
    status.value = 'running';
    await runWatcher.watch(runId, afterSequence);
  }

  async function send() {
    if (!canSend.value) return;
    const selection = runOptions.snapshot();
    const requestedModelOptions = runOptions.requestOptions({ includeToolPermission: false });
    const text = input.value.trim();
    const selectedImages = [...images.value];
    if (!text && selectedImages.length === 0) return;
    busy.value = true;
    error.value = '';
    clearStreaming();
    try {
      const versionId = await materializeIfNeeded();
      const conv = await ensureConversation(versionId);
      runOptions.carryTo(conv.id, selection);
      const content: Api.AI.ConversationContentPart[] = [];
      if (text) content.push({ type: 'input_text', text });
      for (const image of selectedImages) {
        content.push({
          type: 'input_image',
          image_attachment_id: image.id,
          attachment_revision: image.sha256,
          detail: 'auto'
        });
      }
      const { data: userMsg, error: msgError } = await createAIMessage(
        {
          conversation_id: conv.id,
          role: 'user',
          content
        },
        newIdempotencyKey('builder-msg')
      );
      if (msgError || !userMsg) throw msgError || new Error($t('page.agentBuilder.previewSendFailed'));
      input.value = '';
      images.value = [];
      await refreshMessages();
      const { data: started, error: runError } = await startAIAgentRun(
        { conversation_id: conv.id, trigger_message_id: userMsg.id, ...requestedModelOptions },
        newIdempotencyKey('builder-run')
      );
      if (runError || !started) throw runError || new Error($t('page.agentBuilder.previewRunFailed'));
      run.value = started;
      eventCursor = 0;
      await watchRun(started.id, 0);
    } catch (cause) {
      status.value = 'failed';
      if (!isRequestError(cause)) {
        error.value = getStandaloneErrorMessage(cause, $t('page.agentBuilder.previewFailed'));
      }
      clearStreaming();
    } finally {
      busy.value = false;
    }
  }

  async function onConfirmationResolved(_status?: 'approved' | 'rejected', result?: Api.AI.ToolResult) {
    await refreshConfirmations();
    if (result?.status === 'failed') error.value = result.summary;
    if (!run.value) return;
    busy.value = true;
    try {
      await watchRun(run.value.id);
    } catch (cause) {
      status.value = 'failed';
      error.value = getStandaloneErrorMessage(cause, $t('page.agentBuilder.previewFailed'));
    } finally {
      busy.value = false;
    }
  }

  async function stop() {
    runWatcher.stop();
    scrollFollower.stop();
    if (snapshotTimer != null) window.clearTimeout(snapshotTimer);
    snapshotTimer = null;
    if (
      run.value &&
      (run.value.status === 'queued' || run.value.status === 'running' || run.value.status === 'waiting_confirmation')
    ) {
      const { data } = await cancelAIAgentRun(run.value.id, run.value.revision);
      if (data?.run) run.value = data.run;
    }
    await refreshMessages();
    status.value = 'stopped';
    busy.value = false;
    clearStreaming();
  }

  async function clear() {
    runWatcher.stop();
    scrollFollower.stop();
    if (snapshotTimer != null) window.clearTimeout(snapshotTimer);
    snapshotTimer = null;
    if (conversation.value) {
      try {
        await archiveAIConversation(conversation.value.id, conversation.value.revision);
      } catch {
        /* ignore */
      }
    }
    conversation.value = null;
    contextUsedTokens.value = 0;
    postCompactionTokens.value = null;
    run.value = null;
    messages.value = [];
    confirmations.value = [];
    input.value = '';
    images.value = [];
    error.value = '';
    status.value = 'idle';
    clearStreaming();
  }

  function resetPreviewBinding() {
    previewVersionId.value = '';
    void clear();
  }

  onBeforeUnmount(() => {
    runWatcher.stop();
    streamBuffer.clear();
    scrollFollower.stop();
    if (snapshotTimer != null) window.clearTimeout(snapshotTimer);
    snapshotTimer = null;
  });

  return {
    status,
    error,
    input,
    images,
    messages,
    confirmations,
    conversation,
    modelOptions: runOptions,
    run,
    busy,
    canSend,
    runSummary,
    streamingText: displayStreamingText,
    reasoningText: displayReasoningText,
    reasoningActive,
    streaming,
    currentStepType,
    compacting,
    contextUsedTokens,
    messageListEl,
    messageText,
    send,
    stop,
    clear,
    onConfirmationResolved,
    resetPreviewBinding,
    refreshMessages
  };
}
