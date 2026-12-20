import dayjs from 'dayjs';
import relativeTime from 'dayjs/plugin/relativeTime';

dayjs.extend(relativeTime);

export type DateTimeDisplayFormat = 'datetime' | 'date' | 'time' | 'relative';

const EMPTY_DISPLAY = '-';

export interface RelativeDayLabels {
  today: string;
  yesterday: string;
}

/**
 * Format API machine timestamps for user-visible UI.
 * Uses browser local timezone; follows the current dayjs locale (synced with app lang).
 */
export function formatDateTime(
  value: string | number | Date | null | undefined,
  format: DateTimeDisplayFormat = 'datetime'
): string {
  if (value === null || value === undefined || value === '') {
    return EMPTY_DISPLAY;
  }

  const parsed = dayjs(value);
  if (!parsed.isValid()) {
    return EMPTY_DISPLAY;
  }

  switch (format) {
    case 'date':
      return parsed.format('YYYY-MM-DD');
    case 'time':
      return parsed.format('HH:mm:ss');
    case 'relative':
      return parsed.fromNow();
    case 'datetime':
    default:
      // Compact list/detail default — avoids raw RFC3339 wrapping in narrow columns.
      return parsed.format('YYYY-MM-DD HH:mm');
  }
}

/**
 * Run-history style timestamp: "今天 20:37" / "昨天 20:37", older days as "MM-DD HH:mm",
 * cross-year days as "YYYY-MM-DD HH:mm". Day labels come from the caller's locale.
 */
export function formatRelativeDayTime(
  value: string | number | Date | null | undefined,
  labels: RelativeDayLabels,
  now?: Date
): string {
  if (value === null || value === undefined || value === '') {
    return EMPTY_DISPLAY;
  }
  const parsed = dayjs(value);
  if (!parsed.isValid()) {
    return EMPTY_DISPLAY;
  }
  const reference = dayjs(now);
  if (parsed.isSame(reference, 'day')) {
    return `${labels.today} ${parsed.format('HH:mm')}`;
  }
  if (parsed.isSame(reference.subtract(1, 'day'), 'day')) {
    return `${labels.yesterday} ${parsed.format('HH:mm')}`;
  }
  if (parsed.isSame(reference, 'year')) {
    return parsed.format('MM-DD HH:mm');
  }
  return parsed.format('YYYY-MM-DD HH:mm');
}

export type RelativeDayGroup = 'today' | 'yesterday' | 'earlier';

/**
 * Day bucket for grouped lists (browser timezone). Invalid/empty values fall back to
 * "earlier" so they stay visible; their displayed date stays "-".
 */
export function relativeDayGroup(value: string | number | Date | null | undefined, now?: Date): RelativeDayGroup {
  if (value === null || value === undefined || value === '') {
    return 'earlier';
  }
  const parsed = dayjs(value);
  if (!parsed.isValid()) {
    return 'earlier';
  }
  const reference = dayjs(now);
  if (parsed.isSame(reference, 'day')) return 'today';
  if (parsed.isSame(reference.subtract(1, 'day'), 'day')) return 'yesterday';
  return 'earlier';
}

/**
 * Date-only suffix for "earlier" list entries: "MM-DD" within the current year,
 * "YYYY-MM-DD" across years; empty/invalid values display "-".
 */
export function formatDayDate(value: string | number | Date | null | undefined, now?: Date): string {
  if (value === null || value === undefined || value === '') {
    return EMPTY_DISPLAY;
  }
  const parsed = dayjs(value);
  if (!parsed.isValid()) {
    return EMPTY_DISPLAY;
  }
  if (parsed.isSame(dayjs(now), 'year')) {
    return parsed.format('MM-DD');
  }
  return parsed.format('YYYY-MM-DD');
}
