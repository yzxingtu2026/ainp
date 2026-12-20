import assert from 'node:assert/strict';
import test from 'node:test';
import { formatDayDate, formatRelativeDayTime, relativeDayGroup } from './datetime';

const now = new Date(2026, 11, 20, 12, 0, 0);
const labels = { today: '今天', yesterday: '昨天' };

test('relativeDayGroup buckets today / yesterday / earlier in browser timezone', () => {
  assert.equal(relativeDayGroup(new Date(2026, 11, 20, 0, 5), now), 'today');
  assert.equal(relativeDayGroup(new Date(2026, 11, 19, 23, 59), now), 'yesterday');
  assert.equal(relativeDayGroup(new Date(2026, 11, 18, 12, 0), now), 'earlier');
  assert.equal(relativeDayGroup(new Date(2025, 11, 31, 12, 0), now), 'earlier');
});

test('relativeDayGroup falls back to earlier for empty or invalid values', () => {
  assert.equal(relativeDayGroup(null, now), 'earlier');
  assert.equal(relativeDayGroup(undefined, now), 'earlier');
  assert.equal(relativeDayGroup('', now), 'earlier');
  assert.equal(relativeDayGroup('not-a-date', now), 'earlier');
});

test('formatDayDate shows month-day within the year and full date across years', () => {
  assert.equal(formatDayDate(new Date(2026, 10, 5, 9, 0), now), '11-05');
  assert.equal(formatDayDate(new Date(2025, 11, 31, 9, 0), now), '2025-12-31');
  assert.equal(formatDayDate(null, now), '-');
  assert.equal(formatDayDate('not-a-date', now), '-');
});

test('formatRelativeDayTime keeps day labels for today/yesterday and date for older days', () => {
  assert.equal(formatRelativeDayTime(new Date(2026, 11, 20, 9, 7), labels, now), '今天 09:07');
  assert.equal(formatRelativeDayTime(new Date(2026, 11, 19, 8, 30), labels, now), '昨天 08:30');
  assert.equal(formatRelativeDayTime(new Date(2026, 10, 5, 9, 7), labels, now), '11-05 09:07');
  assert.equal(formatRelativeDayTime(new Date(2025, 10, 5, 9, 7), labels, now), '2025-11-05 09:07');
  assert.equal(formatRelativeDayTime(null, labels, now), '-');
});
