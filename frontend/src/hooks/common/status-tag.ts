import { h } from 'vue';
import type { Component, VNode } from 'vue';
import StatusTagComponent from '@/components/common/status-tag.vue';
import { statusKindOf } from '@/components/common/status-tag';
import type { StatusDomain, StatusKind, StatusTagSize } from '@/components/common/status-tag';

export type { StatusDomain, StatusKind, StatusTagProps, StatusTagSize } from '@/components/common/status-tag';
export { STATUS_KINDS, STATUS_KIND_MAP, statusKindOf } from '@/components/common/status-tag';

export interface RenderStatusTagOptions {
  size?: StatusTagSize;
  dot?: boolean;
}

function statusTagVNode(kind: StatusKind, label: string, options: RenderStatusTagOptions): VNode {
  return h(StatusTagComponent as Component, { kind, label, size: options.size, dot: options.dot });
}

/**
 * Column render factory: resolve a kind and label per row and render the shared StatusTag.
 * Usage: `render: renderStatusTag(row => statusKindOf('activation', row.status), row => $t(...))`.
 */
export function renderStatusTag<R>(
  kindOf: (row: R) => StatusKind,
  labelOf: (row: R) => string,
  options: RenderStatusTagOptions = {}
): (row: R) => VNode {
  return row => statusTagVNode(kindOf(row), labelOf(row), options);
}

/** Bind the semantic mapping to a business domain for template/render usage. */
export function useStatusTag(domain: StatusDomain) {
  function kindOf(value: string | null | undefined): StatusKind {
    return statusKindOf(domain, value);
  }

  function renderTag(value: string | null | undefined, label: string, options: RenderStatusTagOptions = {}): VNode {
    return statusTagVNode(kindOf(value), label, options);
  }

  return { kindOf, renderTag };
}
