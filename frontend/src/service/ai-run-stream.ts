import { getAuthorization } from '@/service/request/shared';
import { buildServiceURL, getServiceBaseURL } from '@/utils/service';
import { localStg } from '@/utils/storage';

export function agentRunEventDelta(event: Api.AI.AgentRunEvent): string {
  const payload = event.payload || {};
  if (typeof payload.delta === 'string') return payload.delta;
  if (typeof payload.text === 'string') return payload.text;
  return '';
}

export function agentRunEventReasoningDelta(event: Api.AI.AgentRunEvent): string {
  const payload = event.payload || {};
  if (typeof payload.delta === 'string') return payload.delta;
  if (typeof payload.text === 'string') return payload.text;
  return '';
}

/** Canonical assistant messages replace matching streamed text once committed. */
export function uncommittedRunText(streamed: string, messages: Api.AI.ConversationMessage[], runId?: string) {
  if (!runId) return streamed;
  const committed = messages
    .filter(message => message.role === 'assistant' && message.run_id === runId)
    .flatMap(message => message.content || [])
    .filter(part => part.type === 'output_text')
    .map(part => part.text || '')
    .join('');
  return committed && streamed.startsWith(committed) ? streamed.slice(committed.length) : streamed;
}

export function uncommittedRunReasoning(streamed: string, messages: Api.AI.ConversationMessage[], runId?: string) {
  if (!runId) return streamed;
  const committed = messages
    .filter(message => message.role === 'assistant' && message.run_id === runId)
    .flatMap(message => message.content || [])
    .filter(part => part.type === 'reasoning_text')
    .map(part => part.text || '')
    .join('');
  return committed && streamed.startsWith(committed) ? streamed.slice(committed.length) : streamed;
}

/** Smooth bursty SSE text without changing the canonical text or event cursor. */
export function createSmoothTextBuffer(onText: (text: string) => void) {
  let pending: string[] = [];
  let offset = 0;
  let frame: number | null = null;
  let lastTime: number | null = null;
  let characterBudget = 0;

  const remaining = () => pending.length - offset;
  const cancelFrame = () => {
    if (frame !== null) cancelAnimationFrame(frame);
    frame = null;
    lastTime = null;
    characterBudget = 0;
  };
  const tick = (time: number) => {
    frame = null;
    // A small queue types slowly; a large replay catches up without a long tail.
    const speed = Math.min(800, 45 + remaining() * 1.5);
    characterBudget += (Math.min(64, time - (lastTime ?? time - 16)) * speed) / 1000;
    lastTime = time;
    const count = Math.min(remaining(), Math.floor(characterBudget));
    if (count > 0) {
      onText(pending.slice(offset, offset + count).join(''));
      offset += count;
      characterBudget -= count;
    }
    if (remaining() > 0) frame = requestAnimationFrame(tick);
    else {
      pending = [];
      offset = 0;
      lastTime = null;
      characterBudget = 0;
    }
  };

  return {
    enqueue(delta: string) {
      if (!delta) return;
      for (const character of delta) pending.push(character);
      if (frame === null) frame = requestAnimationFrame(tick);
    },
    flush() {
      cancelFrame();
      if (remaining() > 0) onText(pending.slice(offset).join(''));
      pending = [];
      offset = 0;
    },
    clear() {
      cancelFrame();
      pending = [];
      offset = 0;
    },
    get pendingLength() {
      return remaining();
    }
  };
}

/** SSE frames may span network chunks and may contain multiple data lines. */
export function createRunEventParser(onEvent: (event: Api.AI.AgentRunEvent) => void) {
  let buffer = '';
  let data: string[] = [];
  const dispatch = () => {
    if (!data.length) return;
    try {
      const event = JSON.parse(data.join('\n')) as Api.AI.AgentRunEvent;
      if (event && typeof event.sequence === 'number' && typeof event.type === 'string') onEvent(event);
    } catch {
      // Ignore one malformed frame and keep parsing the stream.
    }
    data = [];
  };
  return {
    feed(chunk: string) {
      buffer += chunk;
      let newline = buffer.indexOf('\n');
      while (newline >= 0) {
        const line = buffer.slice(0, newline).replace(/\r$/, '');
        buffer = buffer.slice(newline + 1);
        if (!line) dispatch();
        else if (line.startsWith('data:')) data.push(line.slice(5).replace(/^ /, ''));
        newline = buffer.indexOf('\n');
      }
    },
    finish() {
      if (buffer) this.feed('\n');
      dispatch();
    }
  };
}

export async function subscribeAgentRun(
  runId: string,
  afterSequence: number,
  signal: AbortSignal,
  onEvent: (event: Api.AI.AgentRunEvent) => void
) {
  const isProxy = import.meta.env.DEV && import.meta.env.VITE_HTTP_PROXY === 'Y';
  const { baseURL } = getServiceBaseURL(import.meta.env, isProxy);
  const response = await fetch(buildServiceURL(baseURL, '/api/v1/ai/agent-runs/subscribe'), {
    method: 'POST',
    signal,
    headers: {
      'Content-Type': 'application/json',
      Authorization: getAuthorization() || '',
      'Accept-Language': localStg.get('lang') || 'zh-CN'
    },
    body: JSON.stringify({ id: runId, after_sequence: afterSequence, limit: 200 })
  });
  const contentType = response.headers.get('content-type') || '';
  if (!response.ok || !response.body || !contentType.includes('text/event-stream')) {
    let message = 'Agent Run stream unavailable';
    try {
      const envelope = await response.json();
      if (typeof envelope?.message === 'string' && envelope.message) message = envelope.message;
    } catch {
      // Keep the transport-level fallback message.
    }
    throw new Error(message);
  }

  const reader = response.body.getReader();
  const decoder = new TextDecoder();
  const parser = createRunEventParser(onEvent);
  try {
    while (true) {
      const { done, value } = await reader.read();
      if (done) break;
      parser.feed(decoder.decode(value, { stream: true }));
    }
    parser.feed(decoder.decode());
    parser.finish();
  } finally {
    reader.releaseLock();
  }
}

export function createAgentRunWatcher(options: {
  onEvent: (runId: string, event: Api.AI.AgentRunEvent) => void;
  onSnapshot: (runId: string, signal: AbortSignal) => Promise<boolean>; // true when terminal or waiting for a user action
  onReconnect?: (cause: unknown) => void;
  subscribe?: typeof subscribeAgentRun;
}) {
  let controller: AbortController | null = null;
  let generation = 0;
  let cursor = 0;
  const delay = (ms: number, signal: AbortSignal) =>
    new Promise<void>(resolve => {
      if (signal.aborted) return resolve();
      const timer = window.setTimeout(done, ms);
      function done() {
        signal.removeEventListener('abort', done);
        window.clearTimeout(timer);
        resolve();
      }
      signal.addEventListener('abort', done, { once: true });
    });
  return {
    get cursor() {
      return cursor;
    },
    stop() {
      generation += 1;
      controller?.abort();
      controller = null;
    },
    async watch(runId: string, afterSequence = 0) {
      this.stop();
      const current = generation;
      controller = new AbortController();
      const { signal } = controller;
      cursor = afterSequence;
      let failures = 0;
      while (!signal.aborted) {
        try {
          await (options.subscribe || subscribeAgentRun)(runId, cursor, signal, event => {
            if (signal.aborted || current !== generation || event.run_id !== runId || event.sequence <= cursor) return;
            cursor = event.sequence;
            options.onEvent(runId, event);
          });
          // An active stream ending without a terminal event needs a reconnect too.
          failures += 1;
        } catch (cause) {
          if (signal.aborted || current !== generation) return;
          failures += 1;
          options.onReconnect?.(cause);
        }
        if (signal.aborted || current !== generation) return;
        let settled = false;
        try {
          settled = await options.onSnapshot(runId, signal);
        } catch (cause) {
          failures += 1;
          options.onReconnect?.(cause);
        }
        if (signal.aborted || current !== generation || settled) return;
        // Failed streams use a low frequency snapshot fallback while reconnecting.
        await delay(failures > 1 ? 8000 : 1000, signal);
      }
    }
  };
}
