<script setup lang="ts">
import { computed, ref, watch, watchEffect } from 'vue';
import { Icon } from '@iconify/vue';
import AppSelect from '@/components/common/app-select.vue';
import AttachmentPicker from '@/components/common/attachment-picker.vue';
import AttachmentPreview from '@/components/common/attachment-preview.vue';
import { useAttachmentGridThumbs } from '@/hooks/business/attachment';
import { useAttachmentThumbStatusPolling } from '@/hooks/business/attachment-thumb-poll';
import { $t } from '@/locales';
import { prepareAttachmentDownload } from '@/service/api';
import { isMediaRef } from '@/utils/workflow/graph';
import type { MediaKind, Schema } from '@/utils/workflow/graph';
import { imageRoles, mediaExtensions, mediaFormats, mediaRef, validImageSource } from '@/utils/workflow/media-ref';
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
    if (generation.value)
      return validImageSource(row, Boolean(props.spec.generation?.roles), Boolean(props.options)) ? row : null;
    return isMediaRef(row, kind.value) ? row : null;
  })
);
const limit = computed(() => (multiple.value ? (props.spec.maxItems ?? props.spec.maximum ?? Infinity) : 1));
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
const details = computed(() =>
  sources.value.map(row => {
    if (!row) return { invalid: true };
    if ('path' in row) {
      const binding = props.display?.(row.path, props.spec);
      return { label: binding?.label ?? row.path, invalid: !binding || Boolean(binding.issue), issue: binding?.issue };
    }
    const item = items.value.find(candidate => candidate.id === row.attachment_id);
    const current = item && mediaRef(item, kind.value);
    const valid = current && current.revision === row.revision && (!row.mime || row.mime === current.mime);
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
function openPicker(index: number | null) {
  if (props.disabled) return;
  replace.value = index;
  picker.value = true;
}
function add(added: MediaSource[]) {
  if (props.disabled || !added.length) return;
  const next = [...rows.value];
  const start = replace.value ?? next.length;
  const withRoles = added.map((source, i) => {
    if (!roles.value.length) return source;
    const role = sources.value[start + i]?.role ?? roles.value[start + i]?.value ?? roles.value[0].value;
    return { ...source, role };
  });
  next.splice(start, replace.value === null ? 0 : 1, ...withRoles);
  if (next.length <= limit.value) update(next);
}
function selected(list: Api.Attachment.Item[]) {
  add(list.flatMap(item => mediaRef(item, kind.value) ?? []));
}
function bind(path: string) {
  variable.value = false;
  replace.value = null;
  add([{ path }]);
}
function setRole(index: number, role: ImageRole) {
  update(rows.value.map((row, i) => (i === index ? { ...sources.value[i], role } : row)));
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
        <Icon v-else :icon="row.item ? 'mdi:image-outline' : 'mdi:variable'" />
        <span>{{ row.label }}</span>
      </button>
      <div class="controls">
        <NButton size="tiny" :disabled="disabled" :title="$t('workflow.mediaReplace')" @click="openPicker(index)">
          <Icon icon="mdi:swap-horizontal" />
        </NButton>
        <NButton
          v-if="multiple"
          size="tiny"
          :disabled="disabled || !index"
          :title="$t('workflow.moveUp')"
          @click="update(moveItem(rows, index, -1))"
        >
          <Icon icon="mdi:arrow-up" />
        </NButton>
        <NButton
          v-if="multiple"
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
      <AppSelect
        v-if="roles.length"
        size="small"
        :disabled="disabled"
        :options="roles"
        :value="sources[index]?.role ?? null"
        @update:value="role => setRole(index, role as ImageRole)"
      />
      <small v-if="row.invalid" role="alert" class="text-error">
        {{ row.issue ? $t(row.issue) : $t('workflow.mediaExpired') }}
      </small>
    </div>
    <div v-if="rows.length < limit" class="controls">
      <NButton dashed size="small" :disabled="disabled" @click="openPicker(null)">
        {{ $t(kind === 'image' ? 'workflow.mediaChoose' : 'workflow.mediaChooseMaterial') }}
      </NButton>
      <NPopover
        v-if="options"
        :show="variable"
        trigger="manual"
        :width="360"
        placement="bottom-start"
        @clickoutside="variable = false"
      >
        <template #trigger>
          <NButton size="small" :disabled="disabled" @click="variable = !variable">
            {{ $t('workflow.mediaVariable') }}
          </NButton>
        </template>
        <SourceCascade :options="options" @select="bind" @close="variable = false" />
      </NPopover>
    </div>
    <small class="hint">{{ $t(generation ? 'workflow.generationReferences' : 'workflow.mediaInputHint') }}</small>
    <AttachmentPicker
      v-if="!disabled"
      v-model:show="picker"
      :multiple="multiple && replace === null"
      :max-count="replace === null ? limit - rows.length : 1"
      :allowed-ext="mediaExtensions[kind]"
      :allowed-mime="mediaFormats[kind]"
      :max-size-bytes="maxBytes"
      :accept="item => Boolean(mediaRef(item, kind))"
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
