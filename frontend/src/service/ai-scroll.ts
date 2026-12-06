/** Keep an active conversation near the bottom without overriding a user's upward scroll. */
export function createSmoothScrollFollower() {
  let frame: number | null = null;
  let element: HTMLElement | null = null;
  let lastWritten = 0;

  const stop = () => {
    if (frame !== null) cancelAnimationFrame(frame);
    frame = null;
    element = null;
  };
  const distance = (el: HTMLElement) => el.scrollHeight - el.scrollTop - el.clientHeight;
  const tick = () => {
    frame = null;
    const el = element;
    if (!el) return;
    if (el.scrollTop < lastWritten - 3) {
      stop();
      return;
    }
    const gap = distance(el);
    if (gap <= 1) {
      el.scrollTop = el.scrollHeight;
      stop();
      return;
    }
    el.scrollTop += Math.max(1, gap * 0.28);
    lastWritten = el.scrollTop;
    frame = requestAnimationFrame(tick);
  };

  return {
    shouldFollow(el: HTMLElement | null, force = false) {
      if (!el) return force;
      if (frame !== null && element === el && el.scrollTop < lastWritten - 3) stop();
      return force || (frame !== null && element === el) || distance(el) <= 120;
    },
    scroll(el: HTMLElement | null, follow: boolean) {
      if (!el || !follow) return;
      if (element && element !== el) stop();
      if (typeof window.matchMedia === 'function' && window.matchMedia('(prefers-reduced-motion: reduce)').matches) {
        el.scrollTop = el.scrollHeight;
        stop();
        return;
      }
      if (frame === null) {
        element = el;
        lastWritten = el.scrollTop;
        frame = requestAnimationFrame(tick);
      }
    },
    stop
  };
}
