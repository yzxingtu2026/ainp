import { $t } from '@/locales';

export function durationText(milliseconds: number | null) {
  return milliseconds !== null && Number.isFinite(milliseconds)
    ? $t('runners.durationSeconds', { seconds: (Math.max(0, milliseconds) / 1000).toFixed(1) })
    : '—';
}
