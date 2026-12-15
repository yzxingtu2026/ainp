import type { VideoProgress } from '@/service/api/workflows';

export interface VideoStageRow {
  stage: string;
  startedAt: string;
  finishedAt?: string;
  durationMs: number | null;
}

/** Only observed stages project to rows; an in-progress period has no end time or duration. */
export function videoStageHistory(video?: VideoProgress | null): VideoStageRow[] {
  const rows: VideoStageRow[] = [];
  for (const period of video?.history ?? []) {
    const start = Date.parse(period.started_at);
    const finish = period.finished_at ? Date.parse(period.finished_at) : Number.NaN;
    rows.push({
      stage: period.stage,
      startedAt: period.started_at,
      ...(period.finished_at ? { finishedAt: period.finished_at } : {}),
      durationMs: Number.isNaN(start) || Number.isNaN(finish) ? null : Math.max(0, finish - start)
    });
  }
  return rows;
}

const errorKeys = {
  submit_unknown: 'workflow.videoError.submitUnknown',
  poll_unknown: 'workflow.videoError.pollUnknown',
  interrupted: 'workflow.videoError.interrupted',
  checkpoint_failed: 'workflow.videoError.checkpointFailed',
  provider_failed: 'workflow.videoError.providerFailed',
  expired: 'workflow.videoError.expired',
  cancelled: 'workflow.videoError.cancelled',
  download_failed: 'workflow.videoError.downloadFailed',
  attachment_failed: 'workflow.videoError.attachmentFailed'
} as const;

export type VideoErrorKey = (typeof errorKeys)[keyof typeof errorKeys] | 'workflow.videoError.generic';

/** Sanitized failure category label; unknown categories fall back to a generic hint. */
export function videoErrorKey(category?: string): VideoErrorKey | undefined {
  if (!category) return undefined;
  return errorKeys[category as keyof typeof errorKeys] ?? 'workflow.videoError.generic';
}
