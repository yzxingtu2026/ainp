import { test } from 'node:test';
import assert from 'node:assert/strict';
import { videoErrorKey, videoStageHistory } from '@/utils/workflow/video-stage';

test('projects only observed stages with start, end and frozen duration', () => {
  const rows = videoStageHistory({
    stage: 'completed',
    started_at: '2026-12-15T10:12:00Z',
    finished_at: '2026-12-15T10:12:14Z',
    elapsed_ms: 14000,
    stage_elapsed_ms: 0,
    history: [
      { stage: 'submitting', started_at: '2026-12-15T10:12:00Z', finished_at: '2026-12-15T10:12:02Z' },
      { stage: 'queued', started_at: '2026-12-15T10:12:02Z', finished_at: '2026-12-15T10:12:05Z' },
      { stage: 'generating', started_at: '2026-12-15T10:12:05Z', finished_at: '2026-12-15T10:12:12Z' },
      { stage: 'downloading', started_at: '2026-12-15T10:12:12Z', finished_at: '2026-12-15T10:12:13Z' },
      { stage: 'saving', started_at: '2026-12-15T10:12:13Z', finished_at: '2026-12-15T10:12:14Z' },
      { stage: 'completed', started_at: '2026-12-15T10:12:14Z', finished_at: '2026-12-15T10:12:14Z' }
    ]
  });
  assert.deepEqual(
    rows.map(row => row.stage),
    ['submitting', 'queued', 'generating', 'downloading', 'saving', 'completed']
  );
  assert.deepEqual(
    rows.map(row => row.durationMs),
    [2000, 3000, 7000, 1000, 1000, 0]
  );
  assert.equal(rows[0].startedAt, '2026-12-15T10:12:00Z');
  assert.equal(rows[0].finishedAt, '2026-12-15T10:12:02Z');
});

test('in-progress periods have no end time or duration and legacy snapshots project nothing', () => {
  const rows = videoStageHistory({
    stage: 'generating',
    started_at: '2026-12-15T10:12:00Z',
    elapsed_ms: 5000,
    stage_elapsed_ms: 3000,
    history: [
      { stage: 'submitting', started_at: '2026-12-15T10:12:00Z', finished_at: '2026-12-15T10:12:02Z' },
      { stage: 'generating', started_at: '2026-12-15T10:12:02Z' }
    ]
  });
  assert.equal(rows.length, 2);
  assert.equal(rows[1].finishedAt, undefined);
  assert.equal(rows[1].durationMs, null);
  assert.deepEqual(videoStageHistory({ stage: 'queued', started_at: 'x', elapsed_ms: 0, stage_elapsed_ms: 0 }), []);
  assert.deepEqual(videoStageHistory(null), []);
  assert.deepEqual(videoStageHistory(undefined), []);
});

test('invalid timestamps never fabricate a duration', () => {
  const rows = videoStageHistory({
    stage: 'failed',
    started_at: 'bad',
    elapsed_ms: 0,
    stage_elapsed_ms: 0,
    history: [{ stage: 'failed', started_at: 'bad', finished_at: 'worse' }]
  });
  assert.equal(rows[0].durationMs, null);
});

test('failure categories map to sanitized labels with a generic fallback', () => {
  const categories = [
    'submit_unknown',
    'poll_unknown',
    'interrupted',
    'checkpoint_failed',
    'provider_failed',
    'expired',
    'cancelled',
    'download_failed',
    'attachment_failed'
  ];
  for (const category of categories) assert.ok(videoErrorKey(category)?.startsWith('workflow.videoError.'));
  assert.equal(videoErrorKey('provider_failed'), 'workflow.videoError.providerFailed');
  assert.equal(videoErrorKey('cancelled'), 'workflow.videoError.cancelled');
  assert.equal(videoErrorKey('surprise'), 'workflow.videoError.generic');
  assert.equal(videoErrorKey(''), undefined);
  assert.equal(videoErrorKey(undefined), undefined);
});
