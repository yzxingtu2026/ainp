import { validMappingKey } from './action-event';
import { isObject, portable } from './graph';
import type { Values } from './graph';

export interface AggregateGroup {
  name: string;
  sources: string[];
}

export function aggregateGroups(config: Values): AggregateGroup[] {
  if (!Array.isArray(config.groups)) return [];
  return config.groups.map(group => ({
    name: typeof group?.name === 'string' ? group.name : '',
    sources: Array.isArray(group?.sources)
      ? group.sources.map((path: unknown) => (typeof path === 'string' ? path : ''))
      : []
  }));
}

export function validGroupName(groups: AggregateGroup[], name: string) {
  return (
    Boolean(name.trim()) &&
    validMappingKey(name) &&
    portable({ [name]: '' }) &&
    groups.filter(group => group.name === name).length === 1
  );
}

export function aggregateShape(config: Values) {
  return (
    Object.keys(config).length === 1 &&
    Array.isArray(config.groups) &&
    config.groups.length >= 1 &&
    config.groups.length <= 16 &&
    config.groups.every(
      group =>
        isObject(group) &&
        Object.keys(group).length === 2 &&
        typeof group.name === 'string' &&
        Array.isArray(group.sources) &&
        group.sources.length >= 1 &&
        group.sources.length <= 8 &&
        group.sources.every(path => typeof path === 'string')
    )
  );
}
