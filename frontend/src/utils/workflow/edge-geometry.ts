import type { Position } from '@xyflow/vue';

export const edgeArrowGap = 10;

export function arrowTarget(x: number, y: number, position?: Position, gap = edgeArrowGap) {
  switch (position) {
    case 'right':
      return { x: x + gap, y };
    case 'top':
      return { x, y: y - gap };
    case 'bottom':
      return { x, y: y + gap };
    default:
      return { x: x - gap, y };
  }
}
