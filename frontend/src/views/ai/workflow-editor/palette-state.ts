import { ref } from 'vue';

export const expandedGroups = ref(new Set<string>());

export function toggleGroup(key: string) {
  const next = new Set(expandedGroups.value);
  if (next.has(key)) next.delete(key);
  else next.add(key);
  expandedGroups.value = next;
}
