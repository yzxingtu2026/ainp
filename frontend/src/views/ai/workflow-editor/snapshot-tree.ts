import type { Schema } from '@/utils/workflow/graph';
import { isObject } from '@/utils/workflow/graph';
import type { SnapshotMedia } from '@/utils/workflow/media';
import { rowMedia } from '@/utils/workflow/media';
import { encodeSegment, schemaType, valuePreview } from './card-fields';

export interface SnapshotRow {
  path: string;
  label: string;
  type: string;
  depth: number;
  expandable: boolean;
  preview?: string;
  badge?: string;
  help?: string;
  media?: SnapshotMedia;
}

function valueType(value: unknown): string {
  if (value === null) return 'null';
  if (Array.isArray(value)) return 'array';
  if (isObject(value)) return 'object';
  const kind = typeof value;
  if (kind === 'number' || kind === 'bigint') return 'number';
  if (kind === 'boolean') return 'boolean';
  if (kind === 'string') return 'string';
  return 'any';
}

/** Build collapse-aware rows for a recorded snapshot value, labelled by its schema when available. */
export function snapshotRows(
  value: unknown,
  schema: Schema | null | undefined,
  expanded: ReadonlySet<string>,
  nodeType?: string
): SnapshotRow[] {
  const rows: SnapshotRow[] = [];
  const walk = (current: unknown, spec: Schema | null | undefined, parent: string, depth: number) => {
    const entries: [segment: string, item: unknown, child: Schema | null | undefined, label: string][] = [];
    if (isObject(current)) {
      for (const [key, item] of Object.entries(current)) {
        const child = spec?.properties?.[key];
        entries.push([encodeSegment(key), item, child, child?.title || key]);
      }
    } else if (Array.isArray(current)) {
      current.forEach((item, index) => entries.push([String(index), item, spec?.items, `[${index}]`]));
    }
    if (!entries.length) {
      rows.push({
        path: parent || '$',
        label: spec?.title || '',
        type: spec ? schemaType(spec) : valueType(current),
        depth,
        expandable: false,
        help: spec?.description,
        ...valuePreview(current)
      });
      return;
    }
    for (const [segment, item, child, label] of entries) {
      const path = parent + '/' + segment;
      const expandable = (isObject(item) && Object.keys(item).length > 0) || (Array.isArray(item) && item.length > 0);
      const media =
        rowMedia(item, segment, nodeType, child, isObject(current) ? current : undefined) ??
        (isObject(item) ? rowMedia(item.attachment_id, 'attachment_id', nodeType, child, item) : null);
      const preview = valuePreview(item);
      rows.push({
        path,
        label,
        type: child ? schemaType(child) : valueType(item),
        depth,
        expandable,
        help: child?.description,
        ...(media ? { media } : {}),
        ...(preview.preview !== undefined ? { preview: preview.preview } : {}),
        ...(preview.badge !== undefined && !media ? { badge: preview.badge } : {})
      });
      if (expandable && expanded.has(path)) walk(item, child, path, depth + 1);
    }
  };
  walk(value, schema, '', 0);
  return rows;
}
