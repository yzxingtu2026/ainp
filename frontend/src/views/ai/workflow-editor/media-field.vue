<script setup lang="ts">
import { computed, ref, watch, watchEffect } from 'vue';
import { Icon } from '@iconify/vue';
import AttachmentPicker from '@/components/common/attachment-picker.vue';
import AttachmentPreview from '@/components/common/attachment-preview.vue';
import { useAttachmentGridThumbs } from '@/hooks/business/attachment';
import { useAttachmentThumbStatusPolling } from '@/hooks/business/attachment-thumb-poll';
import { $t } from '@/locales';
import { prepareAttachmentDownload } from '@/service/api';
import { isMediaRef } from '@/utils/workflow/graph';
import type { MediaKind, Schema } from '@/utils/workflow/graph';
import {
  workspaceAttachmentExts,
  workspaceAttachmentMimes,
  workspaceDocumentIcon
} from '@/views/ai/workspace/modules/document-attachment';
import {
  validAgentSource,
  agentMediaRef,
  imageRoles,
  mediaExtensions,
  mediaFormats,
  mediaRef,
  validImageSource
} from '@/utils/workflow/media-ref';
import type { ImageRole, MediaSource } from '@/utils/workflow/media-ref';
import { moveItem } from '@/utils/workflow/schema-value';
import type { BindingDisplay, PickerOption } from './labels';
import SourceCascade from './source-cascade.vue';

const props = defineProps<{
  spec: Schema;
  value: unknown;
  disabled?: boolean;
  options?: PickerOption[];
  display?: (path: string, spec?: Schema) => BindingDisplay;
}>();
const emit = defineEmits<{ change: [value: unknown]; valid: [valid: boolean] }>();
const multiple = computed(() => props.spec.type === 'array');
const kind = computed<MediaKind>(() => (props.spec['x-ainp-media'] ?? 'image') as MediaKind);
const agent = computed(() => props.spec.generation?.agentImages !== undefined);
const generation = computed(() => Boolean(props.spec.generation) || Boolean(props.options));
const maxBytes = computed(
  () => props.spec['x-ainp-max-bytes'] ?? (kind.value === 'image' ? 10 * 1024 * 1024 : undefined)
);
const roles = computed(() =>
  imageRoles
    .filter(role => props.spec.generation?.roles?.includes(role))
    .map(role => ({ value: role, label: $t(`workflow.mediaRole.${role}`) }))
);
const rows = computed(() =>
  props.value === undefined ? [] : Array.isArray(props.value) ? props.value : [props.value]
);
const sources = computed(() =>
  rows.value.map(row => {
    if (agent.value) return validAgentSource(row) ? row : null;
    if (generation.value)
      return validImageSource(row, Boolean(props.spec.generation?.roles), Boolean(props.options)) ? row : null;
    return isMediaRef(row, kind.value) ? row : null;
  })
);
const limit = computed(() => (multiple.value ? (props.spec.maxItems ?? props.spec.maximum ?? Infinity) : 1));
// The active slot is only picker state. The graph stores one ordered references list.
const activeRole = ref<ImageRole>();
const addSlots = computed(() => {
  if (!props.spec.generation?.roles) return [{ value: undefined, label: '' }];
  const current = sources.value.map(row => row?.role);
  return roles.value.filter(({ value }) => {
    if (value === 'first_frame') return !current.length || (current.length === 1 && current[0] === 'last_frame');
    if (value === 'last_frame') return current.length === 1 && current[0] === 'first_frame';
    return current.every(role => role === 'reference_image');
  });
});
const picker = ref(false);
const variable = ref(false);
const replace = ref<number | null>(null);
const preview = ref<Api.Attachment.Item | null>(null);
const items = ref<Api.Attachment.Item[]>([]);
const loading = ref(false);
const enabled = computed(() => items.value.length > 0);
const thumbs = useAttachmentGridThumbs(items, { enabled });
useAttachmentThumbStatusPolling(items, { enabled });
const ids = computed(() => [
  ...new Set(sources.value.flatMap(row => (row && 'attachment_id' in row ? [row.attachment_id] : [])))
]);
watch(
  () => ids.value.join(','),
  async (_, __, cleanup) => {
    const controller = new AbortController();
    cleanup(() => controller.abort());
    items.value = items.value.filter(item => ids.value.includes(item.id));
    loading.value = true;
    const loaded = await Promise.all(
      ids.value
        .filter(id => !items.value.some(item => item.id === id))
        .map(id => prepareAttachmentDownload(id, { errorMode: 'custom', signal: controller.signal }))
    );
    if (controller.signal.aborted) return;
    items.value = [...items.value, ...loaded.flatMap(({ data }) => (data?.attachment ? [data.attachment] : []))];
    loading.value = false;
  },
  { immediate: true }
);
function reference(item: Api.Attachment.Item) {
  return agent.value ? agentMediaRef(item) : mediaRef(item, kind.value);
}
const details = computed(() =>
  sources.value.map(row => {
    if (!row) return { invalid: true };
    if ('path' in row) {
      const binding = props.display?.(row.path, props.spec);
      return { label: binding?.label ?? row.path, invalid: !binding || Boolean(binding.issue), issue: binding?.issue };
    }
    const item = items.value.find(candidate => candidate.id === row.attachment_id);
    const current = item && reference(item);
    const valid =
      current &&
      current.media_type === row.media_type &&
      current.revision === row.revision &&
      (!row.mime || row.mime === current.mime);
    return {
      label: item?.original_name ?? row.attachment_id,
      item: valid ? item : undefined,
      invalid: !loading.value && !valid
    };
  })
);
watchEffect(() =>
  emit('valid', !loading.value && !details.value.some(row => row.invalid) && rows.value.length <= limit.value)
);
watch(
  () => props.disabled,
  disabled => {
    if (disabled) {
      picker.value = false;
      variable.value = false;
    }
  }
);
function update(next: unknown[]) {
  if (props.disabled) return;
  emit('change', next.length ? (multiple.value ? next : next[0]) : undefined);
}
function roleLabel(role?: ImageRole) {
  return role ? $t(`workflow.mediaRole.${role}`) : undefined;
}
function openPicker(index: number | null, role?: ImageRole) {
  if (props.disabled) return;
  replace.value = index;
  activeRole.value = role;
  picker.value = true;
}
function add(added: MediaSource[]) {
  if (props.disabled || !added.length) return;
  const next = [...rows.value];
  const start = replace.value ?? (activeRole.value === 'first_frame' ? 0 : next.length);
  const role = replace.value === null ? activeRole.value : sources.value[start]?.role;
  if (role && role !== 'reference_image' && added.length !== 1) return;
  const withRoles = added.map(source => (role ? { ...source, role } : source));
  next.splice(start, replace.value === null ? 0 : 1, ...withRoles);
  if (next.length <= limit.value) update(next);
}
function selected(list: Api.Attachment.Item[]) {
  add(list.flatMap(item => reference(item) ?? []));
}
function bind(path: string) {
  variable.value = false;
  replace.value = null;
  add([{ path }]);
}
function openVariable(role?: ImageRole) {
  activeRole.value = role;
  replace.value = null;
  variable.value = true;
}
</script>

<template>
  <section class="media-field">
    <div v-for="(row, index) in details" :key="index" class="media-row">
      <span class="ordinal">{{ index + 1 }}</span>
      <button
        class="media-title"
        type="button"
        :disabled="!row.item"
        :title="row.label"
        @click="preview = row.item ?? null"
      >
        <NAvatar v-if="row.item && thumbs.urls[row.item.id]" :size="34" :src="thumbs.urls[row.item.id]" />
        <Icon
          v-else
          :icon="
            row.item
              ? row.item.content_type.startsWith('image/')
                ? 'mdi:image-outline'
                : workspaceDocumentIcon(row.item.content_type)
              : 'mdi:variable'
          "
        />
        <span>{{ row.label }}</span>
      </button>
      <div class="controls">
        <NButton size="tiny" :disabled="disabled" :title="$t('workflow.mediaReplace')" @click="openPicker(index)">
          <Icon icon="mdi:swap-horizontal" />
        </NButton>
        <NButton
          v-if="multiple && (!sources[index]?.role || sources[index]?.role === 'reference_image')"
          size="tiny"
          :disabled="disabled || !index"
          :title="$t('workflow.moveUp')"
          @click="update(moveItem(rows, index, -1))"
        >
          <Icon icon="mdi:arrow-up" />
        </NButton>
        <NButton
          v-if="multiple && (!sources[index]?.role || sources[index]?.role === 'reference_image')"
          size="tiny"
          :disabled="disabled || index === rows.length - 1"
          :title="$t('workflow.moveDown')"
          @click="update(moveItem(rows, index, 1))"
        >
          <Icon icon="mdi:arrow-down" />
        </NButton>
        <NButton
          size="tiny"
          :disabled="disabled"
          :title="$t('common.delete')"
          @click="update(rows.filter((_, i) => i !== index))"
        >
          <Icon icon="mdi:close" />
        </NButton>
      </div>
      <span v-if="sources[index]?.role">{{ roleLabel(sources[index]?.role) }}</span>
      <small v-if="row.invalid" role="alert" class="text-error">
        {{ row.issue ? $t(row.issue) : $t('workflow.mediaExpired') }}
      </small>
    </div>
    <template v-if="rows.length < limit">
      <div v-for="slot in addSlots" :key="slot.value ?? 'media'" class="controls" :data-role="slot.value">
        <strong v-if="slot.label">{{ slot.label }}</strong>
        <NButton dashed size="small" :disabled="disabled" @click="openPicker(null, slot.value)">
          {{ $t(!agent && kind === 'image' ? 'workflow.mediaChoose' : 'workflow.mediaChooseMaterial') }}
        </NButton>
        <NPopover
          v-if="options"
          :show="variable && activeRole === slot.value"
          trigger="manual"
          :width="360"
          placement="bottom-start"
          @clickoutside="variable = false"
        >
          <template #trigger>
            <NButton size="small" :disabled="disabled" @click="openVariable(slot.value)">
              {{ $t('workflow.mediaVariable') }}
            </NButton>
          </template>
          <SourceCascade :options="options" @select="bind" @close="variable = false" />
        </NPopover>
      </div>
    </template>
    <small v-if="agent" class="hint">
      {{ $t('workflow.agentMediaHint', { count: spec.generation?.agentImages ?? 0 }) }}
    </small>
    <small v-else class="hint">
      {{ $t(generation ? 'workflow.generationReferences' : 'workflow.mediaInputHint') }}
    </small>
    <AttachmentPicker
      v-if="!disabled"
      v-model:show="picker"
      :multiple="multiple && replace === null && (!activeRole || activeRole === 'reference_image')"
      :max-count="replace === null ? limit - rows.length : 1"
      :allowed-ext="agent ? workspaceAttachmentExts : mediaExtensions[kind]"
      :allowed-mime="agent ? workspaceAttachmentMimes : mediaFormats[kind]"
      :max-size-bytes="maxBytes"
      :accept="item => Boolean(reference(item))"
      @confirm="selected"
    />
    <AttachmentPreview
      v-if="preview"
      :show="true"
      :attachment="preview"
      @update:show="
        visible => {
          if (!visible) preview = null;
        }
      "
    />
  </section>
</template>

<style scoped>
.media-field {
  width: 100%;
  display: grid;
  gap: 8px;
  min-width: 0;
}
.media-row {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
  border: 1px solid var(--wf-border, #8993a540);
  border-radius: 8px;
  padding: 6px;
  min-width: 0;
}
.media-title {
  display: flex;
  align-items: center;
  gap: 6px;
  flex: 1 1 100px;
  min-width: 0;
  text-align: left;
}
.media-title span:last-child {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.media-title:not(:disabled) {
  cursor: pointer;
  color: rgb(var(--primary-color));
}
.ordinal,
.hint {
  font-size: 12px;
  opacity: 0.75;
}
.controls {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}
</style>
