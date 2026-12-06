import { afterEach, describe, expect, it, vi } from 'vitest';
import { createSmoothScrollFollower } from './ai-scroll';

afterEach(() => vi.unstubAllGlobals());

describe('smooth conversation scrolling', () => {
  it('follows new content gradually and leaves an upward scrolled reader alone', () => {
    const scheduled = new Map<number, FrameRequestCallback>();
    let nextId = 0;
    vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => {
      scheduled.set(++nextId, callback);
      return nextId;
    });
    vi.stubGlobal('cancelAnimationFrame', (id: number) => scheduled.delete(id));
    const advance = () => {
      const callbacks = [...scheduled.values()];
      scheduled.clear();
      callbacks.forEach(callback => callback(16));
    };
    const scrollState = { scrollHeight: 1000, clientHeight: 200, scrollTop: 800 };
    const el = scrollState as HTMLElement;
    const follower = createSmoothScrollFollower();
    expect(follower.shouldFollow(el)).toBe(true);
    scrollState.scrollHeight = 1300;
    follower.scroll(el, true);
    advance();
    expect(el.scrollTop).toBeGreaterThan(800);
    expect(el.scrollTop).toBeLessThan(1100);

    el.scrollTop -= 200;
    expect(follower.shouldFollow(el)).toBe(false);
    expect(scheduled.size).toBe(0);
    follower.scroll(el, false);
    expect(el.scrollTop).toBeLessThan(900);
    expect(follower.shouldFollow(el, true)).toBe(true);
  });
});
