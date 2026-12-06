import { afterEach, describe, expect, it, vi } from 'vitest';
import { agentRunEventDelta, createAgentRunWatcher, createRunEventParser, uncommittedRunText } from './ai-run-stream';

function event(sequence: number, type = 'run.delta'): Api.AI.AgentRunEvent {
  return { id: String(sequence), run_id: 'run-1', sequence, type, payload: { delta: '好' }, created_at: '' };
}

afterEach(() => vi.useRealTimers());

describe('agent run SSE', () => {
  it('parses split CRLF frames and multiline data', () => {
    const received: Api.AI.AgentRunEvent[] = [];
    const parser = createRunEventParser(item => received.push(item));
    parser.feed(': heartbeat\r\ndata: {"id":"1","run_id":"run-1",');
    parser.feed('\r\ndata: "sequence":1,"type":"run.delta","payload":{}}\r\n\r\n');
    expect(received.map(item => item.sequence)).toEqual([1]);
    parser.feed(`data: ${JSON.stringify(event(2))}\r\n\r\n`);
    expect(received.map(item => item.sequence)).toEqual([1, 2]);
  });

  it('appends deltas and removes only the committed prefix', () => {
    const streamed = agentRunEventDelta(event(1)) + agentRunEventDelta(event(2));
    const committed = [{ role: 'assistant', run_id: 'run-1', content: [{ type: 'output_text', text: '好' }] }];
    expect(uncommittedRunText(streamed, committed as Api.AI.ConversationMessage[], 'run-1')).toBe('好');
    expect(uncommittedRunText(streamed, committed as Api.AI.ConversationMessage[], 'other-run')).toBe('好好');
    expect(
      uncommittedRunText(
        streamed,
        [{ ...committed[0], content: [{ type: 'output_text', text: '好好' }] }] as Api.AI.ConversationMessage[],
        'run-1'
      )
    ).toBe('');
  });

  it('replays from the last sequence and ignores duplicate events', async () => {
    vi.useFakeTimers();
    const cursors: number[] = [];
    const received: number[] = [];
    const subscribe = vi.fn(
      async (_runId: string, cursor: number, _signal: AbortSignal, onEvent: (item: Api.AI.AgentRunEvent) => void) => {
        cursors.push(cursor);
        if (cursors.length === 1) {
          onEvent(event(1));
          throw new Error('disconnect');
        }
        onEvent(event(1));
        onEvent(event(2, 'run.completed'));
      }
    );
    const watcher = createAgentRunWatcher({
      subscribe,
      onEvent: (_runId, item) => received.push(item.sequence),
      onSnapshot: async () => cursors.length > 1
    });
    const watching = watcher.watch('run-1');
    await vi.advanceTimersByTimeAsync(1000);
    await watching;
    expect(cursors).toEqual([0, 1]);
    expect(received).toEqual([1, 2]);
    expect(watcher.cursor).toBe(2);
  });

  it('cancels the subscription without scheduling a snapshot', async () => {
    const snapshot = vi.fn(async () => false);
    const watcher = createAgentRunWatcher({
      onEvent: () => {},
      onSnapshot: snapshot,
      subscribe: (_runId, _cursor, signal) =>
        new Promise<void>(resolve => signal.addEventListener('abort', () => resolve(), { once: true }))
    });
    const watching = watcher.watch('run-1');
    watcher.stop();
    await watching;
    expect(snapshot).not.toHaveBeenCalled();
  });

  it('uses low frequency snapshots while SSE is unavailable', async () => {
    vi.useFakeTimers();
    const snapshot = vi.fn(async () => false);
    const watcher = createAgentRunWatcher({
      onEvent: () => {},
      onSnapshot: snapshot,
      subscribe: async () => {
        throw new Error('unavailable');
      }
    });
    const watching = watcher.watch('run-1');
    await vi.advanceTimersByTimeAsync(1000);
    expect(snapshot).toHaveBeenCalledTimes(2);
    await vi.advanceTimersByTimeAsync(7999);
    expect(snapshot).toHaveBeenCalledTimes(2);
    watcher.stop();
    await watching;
  });
});
