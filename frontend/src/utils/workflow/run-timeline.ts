interface TimelineEntry {
  id: string;
  started_at?: string;
}

/** Order node records by start time for the run timeline; undated records keep a stable tail order. */
export function runTimeline<T extends TimelineEntry>(records: readonly T[]): T[] {
  return [...records].sort((left, right) => {
    const startLeft = Date.parse(left.started_at ?? '');
    const startRight = Date.parse(right.started_at ?? '');
    if (Number.isNaN(startLeft) || Number.isNaN(startRight)) {
      if (Number.isNaN(startLeft) && Number.isNaN(startRight)) return left.id.localeCompare(right.id);
      return Number.isNaN(startLeft) ? 1 : -1;
    }
    return startLeft - startRight || left.id.localeCompare(right.id);
  });
}
