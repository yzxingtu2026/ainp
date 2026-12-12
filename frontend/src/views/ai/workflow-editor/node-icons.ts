export const fallbackGroupIcon = 'mdi:puzzle-outline';

export function nodeIcon(kind: string) {
  if (kind.startsWith('trigger.')) return 'mdi:lightning-bolt';
  if (kind === 'end') return 'mdi:flag-checkered';
  if (kind === 'branch') return 'mdi:source-branch';
  return 'mdi:play-box-outline';
}

export function categoryIcon(category: string) {
  if (category === 'trigger') return 'mdi:lightning-bolt';
  if (category === 'control') return 'mdi:source-branch';
  return 'mdi:play-box-outline';
}
