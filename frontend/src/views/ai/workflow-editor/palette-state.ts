import { ref } from 'vue';
import type { Values } from '@/utils/workflow/graph';

export interface PaletteEntry {
  id: string;
  kind: string;
  title: string;
  hint?: string;
  config?: Values;
  disabled?: boolean;
}
export interface PaletteGroup {
  key: string;
  title: string;
  icon: string;
  rank: number;
  entries: PaletteEntry[];
}

export const expandedGroups = ref(new Set<string>());

export const paletteOpen = ref(false);

export function toggleGroup(key: string) {
  const next = new Set(expandedGroups.value);
  if (next.has(key)) next.delete(key);
  else next.add(key);
  expandedGroups.value = next;
}
