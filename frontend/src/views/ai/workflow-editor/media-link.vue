<script setup lang="ts">
import { onScopeDispose, ref } from 'vue';
import { Icon } from '@iconify/vue';
import { copyPlainText } from '@/components/ai/clipboard';
import { useAuth } from '@/hooks/business/auth';
import { $t } from '@/locales';
import { workflows } from '@/service/api/workflows';
import { attachmentTransferURL } from '@/service/attachment/transfer';
import { formatDateTime } from '@/utils/datetime';
import type { MediaAttachmentValue } from '@/utils/workflow/media';

const props = defineProps<{ media: MediaAttachmentValue }>();
const { hasAuth } = useAuth();
const busy = ref(false);
let disposed = false;
onScopeDispose(() => {
  disposed = true;
});

async function copyOriginal() {
  if (busy.value) return;
  busy.value = true;
  const { attachmentId, revision } = props.media;
  try {
    const { data, error } = await workflows.resolveMedia(attachmentId, revision);
    if (disposed || error || !data || props.media.attachmentId !== attachmentId || props.media.revision !== revision) return;
    if (await copyPlainText(attachmentTransferURL(data.url))) {
      window.$message?.success($t('workflow.resultPanel.originalCopied', { time: formatDateTime(data.url_expires_at) }));
    } else {
      window.$message?.error($t('workflow.copyFailed'));
    }
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <button
    v-if="hasAuth('workflow.run_get')"
    type="button"
    class="flex shrink-0 cursor-pointer items-center rounded p-2px hover:bg-gray-400/15"
    :disabled="busy"
    :title="$t('workflow.resultPanel.copyOriginal')"
    :aria-label="$t('workflow.resultPanel.copyOriginal')"
    @click="copyOriginal"
  >
    <Icon icon="mdi:link-variant" />
  </button>
</template>
