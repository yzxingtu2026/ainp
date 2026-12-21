export const fallbackGroupIcon = 'mdi:puzzle-outline';

export function nodeIcon(kind: string) {
  if (kind.startsWith('trigger.')) return 'mdi:lightning-bolt';
  if (kind === 'speech.synthesize') return 'mdi:microphone-outline';
  if (kind === 'audio.generate') return 'mdi:waveform';
  if (kind === 'aggregate') return 'mdi:merge';
  if (kind === 'iteration') return 'mdi:repeat-variant';
  if (kind === 'iteration.break') return 'mdi:stop-circle-outline';
  if (kind === 'iteration.continue') return 'mdi:skip-next-circle-outline';
  if (kind === 'end') return 'mdi:flag-checkered';
  if (kind === 'branch') return 'mdi:source-branch';
  return 'mdi:play-box-outline';
}

export function categoryIcon(category: string) {
  if (category === 'trigger') return 'mdi:lightning-bolt';
  if (category === 'control') return 'mdi:source-branch';
  return 'mdi:play-box-outline';
}
