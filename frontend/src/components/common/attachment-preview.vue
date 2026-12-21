<script setup lang="ts">
import { computed, defineAsyncComponent, nextTick, onBeforeUnmount, reactive, ref, watch, type Component } from 'vue';
import { useResizeObserver } from '@vueuse/core';
import {
  clampAttachmentPreviewImageOffset,
  nextAttachmentPreviewImageZoom
} from '@/components/common/attachment-preview-image';
import {
  attachmentTypeIcon,
  downloadAttachmentById,
  formatFileSize,
  triggerBrowserDownload,
  useAttachmentPreview,
  isAttachmentUrlSource,
  isAttachmentPreviewDescriptor
} from '@/hooks/business/attachment';
import type { AttachmentPreviewDescriptor, AttachmentUrlSource } from '@/hooks/business/attachment';
import { $t } from '@/locales';
import { getStandaloneErrorMessage } from '@/service/request';

defineOptions({ name: 'AttachmentPreview' });

const props = withDefaults(
  defineProps<{
    show: boolean;
    poster?: string;
    attachment?: string | Api.Attachment.Item | AttachmentUrlSource | AttachmentPreviewDescriptor | null;
  }>(),
  {
    attachment: null
  }
);

const emit = defineEmits<{
  'update:show': [show: boolean];
}>();

const preview = useAttachmentPreview();
const downloadLoading = ref(false);
const officeRendered = ref(false);
const officeFailed = ref(false);
const imageStageRef = ref<HTMLElement | null>(null);
const imageRef = ref<HTMLImageElement | null>(null);
const imageZoom = ref(1);
const imageOffset = reactive({ x: 0, y: 0 });
const imageDragging = ref(false);
let dragPointerId: number | null = null;
let dragLastX = 0;
let dragLastY = 0;
const attachmentKey = computed(() => {
  if (!props.attachment) return '';
  if (typeof props.attachment === 'string') return props.attachment;
  const item = props.attachment;
  if (isAttachmentUrlSource(item)) return 'url:' + item.url;
  if (isAttachmentPreviewDescriptor(item))
    return ['descriptor', item.id, item.name, item.contentType, item.size, item.revision].join(':');
  return [item.id, item.status, item.content_type, item.size, item.updated_at].join(':');
});
const attachmentId = computed(() =>
  typeof props.attachment === 'string'
    ? props.attachment
    : props.attachment && !isAttachmentUrlSource(props.attachment)
      ? props.attachment.id
      : ''
);

function officeComponentLoader(loader: () => Promise<Component>) {
  return defineAsyncComponent({
    loader,
    onError(_error, _retry, fail) {
      officeFailed.value = true;
      fail();
    }
  });
}

const VueOfficeDocx = officeComponentLoader(async () => {
  const [component] = await Promise.all([
    import('@vue-office/docx/lib/v3/vue-office-docx.mjs'),
    import('@vue-office/docx/lib/v3/index.css')
  ]);
  return component.default;
});
const VueOfficeExcel = officeComponentLoader(async () => {
  const [component] = await Promise.all([
    import('@vue-office/excel/lib/v3/vue-office-excel.mjs'),
    import('@vue-office/excel/lib/v3/index.css')
  ]);
  return component.default;
});
const VueOfficePdf = officeComponentLoader(() =>
  import('@vue-office/pdf/lib/v3/vue-office-pdf.mjs').then(module => module.default)
);
const MarkdownRenderer = defineAsyncComponent(() =>
  import('@/components/ai/markdown-renderer.vue').then(module => module.default)
);

const officeComponent = computed(() => {
  if (preview.previewKind.value === 'docx') return VueOfficeDocx;
  if (preview.previewKind.value === 'xlsx') return VueOfficeExcel;
  if (preview.previewKind.value === 'pdf') return VueOfficePdf;
  return null;
});
const officeSource = computed(() => preview.previewBuffer.value ?? new ArrayBuffer(0));
const canOpenInNewWindow = computed(
  () =>
    Boolean(preview.objectUrl.value) &&
    (preview.previewKind.value === 'image' ||
      preview.previewKind.value === 'video' ||
      preview.previewKind.value === 'pdf')
);
const fallbackDescription = computed(() => {
  if (preview.state.value === 'unsupported') return $t('page.attachment.previewUnsupported');
  if (preview.state.value === 'decode-failed') return $t('page.attachment.previewDecodeFailed');
  if (preview.state.value === 'not-ready') return $t('page.attachment.previewNotReady');
  if (preview.state.value === 'error') return preview.error.value || $t('page.attachment.previewFailed');
  return $t('page.attachment.previewUnavailable');
});

watch(
  [() => props.show, attachmentKey],
  ([show]) => {
    resetImageTransform();
    officeRendered.value = false;
    officeFailed.value = false;
    if (show && props.attachment) {
      void preview.open(props.attachment);
      return;
    }
    preview.close();
  },
  { immediate: true }
);

watch([() => preview.previewKind.value, () => preview.previewBuffer.value], () => {
  officeRendered.value = false;
  officeFailed.value = false;
});

useResizeObserver(imageStageRef, clampImageOffset);
onBeforeUnmount(resetImageTransform);

function resetImageTransform() {
  if (dragPointerId !== null && imageRef.value?.hasPointerCapture(dragPointerId)) {
    imageRef.value.releasePointerCapture(dragPointerId);
  }
  imageZoom.value = 1;
  imageOffset.x = 0;
  imageOffset.y = 0;
  imageDragging.value = false;
  dragPointerId = null;
}

function clampImageOffset() {
  const stage = imageStageRef.value;
  const image = imageRef.value;
  if (!stage || !image) return;
  const next = clampAttachmentPreviewImageOffset(
    imageOffset,
    { width: image.clientWidth, height: image.clientHeight },
    { width: stage.clientWidth, height: stage.clientHeight },
    imageZoom.value
  );
  imageOffset.x = next.x;
  imageOffset.y = next.y;
}

function zoomImage(event: WheelEvent) {
  const stage = imageStageRef.value;
  if (!stage) return;
  const previousZoom = imageZoom.value;
  const nextZoom = nextAttachmentPreviewImageZoom(previousZoom, event.deltaY);
  if (nextZoom === previousZoom) return;

  const rect = stage.getBoundingClientRect();
  const cursorX = event.clientX - rect.left - rect.width / 2;
  const cursorY = event.clientY - rect.top - rect.height / 2;
  const ratio = nextZoom / previousZoom;
  imageOffset.x = cursorX - (cursorX - imageOffset.x) * ratio;
  imageOffset.y = cursorY - (cursorY - imageOffset.y) * ratio;
  imageZoom.value = nextZoom;
  void nextTick(clampImageOffset);
}

function startImagePan(event: PointerEvent) {
  if (imageZoom.value <= 1) return;
  dragPointerId = event.pointerId;
  dragLastX = event.clientX;
  dragLastY = event.clientY;
  imageDragging.value = true;
  imageRef.value?.setPointerCapture(event.pointerId);
}

function panImage(event: PointerEvent) {
  if (!imageDragging.value || dragPointerId !== event.pointerId) return;
  imageOffset.x += event.clientX - dragLastX;
  imageOffset.y += event.clientY - dragLastY;
  dragLastX = event.clientX;
  dragLastY = event.clientY;
  clampImageOffset();
}

function stopImagePan(event: PointerEvent) {
  if (dragPointerId !== event.pointerId) return;
  if (imageRef.value?.hasPointerCapture(event.pointerId)) imageRef.value.releasePointerCapture(event.pointerId);
  imageDragging.value = false;
  dragPointerId = null;
}

function close() {
  resetImageTransform();
  preview.close();
  emit('update:show', false);
}

function openInNewWindow() {
  if (!preview.objectUrl.value) return;
  const opened = window.open(preview.objectUrl.value, '_blank', 'noopener,noreferrer');
  if (opened) opened.opener = null;
}

async function download() {
  if ((!attachmentId.value && !preview.previewBlob.value) || downloadLoading.value) return;
  downloadLoading.value = true;
  try {
    if (preview.previewBlob.value) {
      triggerBrowserDownload(preview.previewBlob.value, preview.previewName.value);
      return;
    }
    const target = props.attachment;
    const revision = target && isAttachmentPreviewDescriptor(target) ? target.revision : undefined;
    const result = revision
      ? await downloadAttachmentById(attachmentId.value, { revision })
      : await downloadAttachmentById(attachmentId.value);
    triggerBrowserDownload(result.blob, result.name);
  } catch (err) {
    window.$message?.error(getStandaloneErrorMessage(err, $t('page.attachment.downloadFailed')));
  } finally {
    downloadLoading.value = false;
  }
}
</script>

<template>
  <NModal
    :show="show"
    preset="card"
    :title="preview.previewName.value || $t('page.attachment.preview')"
    class="w-960px max-w-[calc(100vw-24px)]"
    :content-style="{ padding: '0' }"
    @update:show="(value: boolean) => !value && close()"
  >
    <template #header-extra>
      <div class="flex items-center gap-4px">
        <ButtonIcon
          v-if="canOpenInNewWindow"
          icon="mdi:open-in-new"
          :tooltip-content="$t('page.attachment.openInNewWindow')"
          :aria-label="$t('page.attachment.openInNewWindow')"
          @click="openInNewWindow"
        />
        <ButtonIcon
          icon="mdi:download-outline"
          :tooltip-content="$t('page.attachment.download')"
          :aria-label="$t('page.attachment.download')"
          :loading="downloadLoading"
          :disabled="!attachmentId && !preview.previewBlob.value"
          @click="download"
        />
      </div>
    </template>

    <div
      ref="imageStageRef"
      class="min-h-320px flex-col-center overflow-hidden bg-gray-50 p-12px dark:bg-gray-900 sm:min-h-480px"
    >
      <NSpin v-if="preview.state.value === 'loading'" size="large" />

      <img
        v-else-if="preview.state.value === 'ready' && preview.previewKind.value === 'image'"
        ref="imageRef"
        :src="preview.objectUrl.value || ''"
        :alt="preview.previewName.value"
        class="max-h-[75vh] max-w-full touch-none select-none object-contain"
        :class="imageZoom > 1 ? (imageDragging ? 'cursor-grabbing' : 'cursor-grab') : 'cursor-zoom-in'"
        :style="{
          transform: `translate(${imageOffset.x}px, ${imageOffset.y}px) scale(${imageZoom})`,
          transformOrigin: 'center center'
        }"
        draggable="false"
        @load="clampImageOffset"
        @wheel.prevent="zoomImage"
        @pointerdown="startImagePan"
        @pointermove="panImage"
        @pointerup="stopImagePan"
        @pointercancel="stopImagePan"
        @dblclick="resetImageTransform"
      />
      <div
        v-else-if="preview.state.value === 'ready' && preview.previewKind.value === 'audio'"
        class="w-full max-w-480px flex-col-center gap-12px"
      >
        <span class="max-w-full truncate font-medium">{{ preview.previewName.value }}</span>
        <span class="text-13px opacity-70">{{ formatFileSize(preview.previewSize.value) }}</span>
        <audio
          :src="preview.objectUrl.value || undefined"
          :aria-label="preview.previewName.value"
          class="w-full"
          controls
          preload="metadata"
        />
      </div>
      <video
        v-else-if="preview.state.value === 'ready' && preview.previewKind.value === 'video'"
        :src="preview.objectUrl.value || ''"
        class="max-h-[75vh] max-w-full"
        :poster="props.poster"
        controls
        preload="metadata"
      />

      <div
        v-else-if="preview.state.value === 'ready' && officeComponent && preview.previewBuffer.value"
        class="relative h-[75vh] min-h-480px w-full overflow-auto bg-white dark:bg-#18181c"
      >
        <component
          :is="officeComponent"
          v-show="officeRendered && !officeFailed"
          :src="officeSource"
          :class="preview.previewKind.value === 'pdf' ? 'h-full w-full' : ''"
          @rendered="officeRendered = true"
          @error="officeFailed = true"
        />
        <div v-if="officeFailed" class="h-full flex-col-center gap-12px p-24px">
          <NEmpty :description="$t('page.attachment.previewRenderFailed')" />
          <NButton
            type="primary"
            :loading="downloadLoading"
            :disabled="!attachmentId && !preview.previewBlob.value"
            @click="download"
          >
            <template #icon><SvgIcon icon="mdi:download-outline" /></template>
            {{ $t('page.attachment.download') }}
          </NButton>
        </div>
        <div v-else-if="!officeRendered" class="h-full flex-col-center">
          <NSpin size="large" />
        </div>
      </div>

      <div
        v-else-if="
          preview.state.value === 'ready' &&
            (preview.previewKind.value === 'text' || preview.previewKind.value === 'markdown')
        "
        class="max-h-[75vh] w-full overflow-auto p-16px"
      >
        <NAlert v-if="preview.previewTextTruncated.value" type="warning" class="mb-12px">
          {{ $t('page.attachment.previewTruncated') }}
        </NAlert>
        <pre
          v-if="preview.previewKind.value === 'text'"
          class="m-0 whitespace-pre-wrap break-words font-mono text-13px leading-relaxed"
        >{{ preview.previewText.value }}</pre>
        <MarkdownRenderer v-else :content="preview.previewText.value || ''" />
      </div>

      <div v-else class="max-w-560px flex-col-center gap-12px p-24px text-center">
        <SvgIcon
          :icon="attachmentTypeIcon(preview.previewType.value, preview.previewName.value)"
          class="text-48px text-gray-400"
        />
        <div v-if="preview.previewName.value" class="max-w-full break-all text-14px font-500">
          {{ preview.previewName.value }}
        </div>
        <div v-if="preview.previewSize.value" class="text-12px text-gray-500">
          {{ formatFileSize(preview.previewSize.value) }}
        </div>
        <NAlert v-if="preview.state.value === 'too-large'" type="warning">
          {{
            $t('page.attachment.previewTooLarge', {
              size: formatFileSize(preview.previewSize.value),
              limit: formatFileSize(preview.previewSizeLimit.value)
            })
          }}
        </NAlert>
        <p v-else class="m-0 text-13px text-gray-500">{{ fallbackDescription }}</p>
        <NButton
          type="primary"
          :loading="downloadLoading"
          :disabled="!attachmentId && !preview.previewBlob.value"
          @click="download"
        >
          <template #icon><SvgIcon icon="mdi:download-outline" /></template>
          {{ $t('page.attachment.download') }}
        </NButton>
      </div>
    </div>
  </NModal>
</template>
