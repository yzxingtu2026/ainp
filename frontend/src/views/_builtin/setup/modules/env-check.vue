<script setup lang="ts">
import { onMounted, ref } from 'vue';
import { $t } from '@/locales';
import StatusTag from '@/components/common/status-tag.vue';
import { statusKindOf } from '@/hooks/common/status-tag';
import { fetchSetupCheckEnv } from '@/service/api';
import { getRequestErrorMessage } from '@/service/request';

interface Props {
  bgThemeColor: string;
}

defineProps<Props>();

const emit = defineEmits<{
  (e: 'checked', data: Api.Setup.CheckEnv): void;
  (e: 'next'): void;
}>();

const loading = ref(false);
const envData = ref<Api.Setup.CheckEnv | null>(null);
const error = ref('');

async function checkEnv() {
  loading.value = true;
  error.value = '';
  try {
    const res = await fetchSetupCheckEnv();
    if (res.error || !res.data) {
      error.value = getRequestErrorMessage(res.error, $t('request.failed'));
      return;
    }
    envData.value = res.data;
    emit('checked', res.data);
  } catch {
    error.value = $t('request.failed');
  } finally {
    loading.value = false;
  }
}

function handleNext() {
  emit('next');
}

onMounted(() => {
  checkEnv();
});
</script>

<template>
  <div>
    <NSpin :show="loading">
      <NAlert v-if="error" type="error" class="mb-16px">{{ error }}</NAlert>

      <NDescriptions v-if="envData" bordered :column="1" size="small" class="mb-24px">
        <NDescriptionsItem :label="$t('page.setup.goVersion')">{{ envData.go_version }}</NDescriptionsItem>
        <NDescriptionsItem :label="$t('page.setup.os')">{{ envData.os }} / {{ envData.arch }}</NDescriptionsItem>
        <NDescriptionsItem :label="$t('page.setup.dsnSource')">
          <StatusTag :kind="statusKindOf('credential', envData.dsn_present ? 'configured' : 'unconfigured')" :label="envData.dsn_source" />
        </NDescriptionsItem>
        <NDescriptionsItem :label="$t('page.setup.i18nLangs')">{{ envData.i18n_langs }}</NDescriptionsItem>
        <NDescriptionsItem :label="$t('page.setup.i18nKeys')">{{ envData.i18n_keys }}</NDescriptionsItem>
        <NDescriptionsItem :label="$t('page.setup.redisStatus')">
          <StatusTag
            :kind="envData.redis_queue_compatible ? 'success' : 'warning'"
            :label="envData.redis_queue_compatible
              ? $t('page.setup.redisQueueCompatible')
              : envData.redis_reachable
                ? $t('page.setup.redisReachableQueueIncompatible')
                : $t('page.setup.redisUnavailable')"
          />
          <span class="ml-8px text-12px text-gray">{{ envData.redis_addr }}</span>
        </NDescriptionsItem>
      </NDescriptions>
    </NSpin>

    <div class="flex justify-end gap-12px">
      <NButton :loading="loading" @click="checkEnv">{{ $t('common.refresh') }}</NButton>
      <NButton type="primary" :disabled="!envData || !!error" @click="handleNext">
        {{ $t('common.next') }}
      </NButton>
    </div>
  </div>
</template>
