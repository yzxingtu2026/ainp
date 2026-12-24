<script setup lang="ts">
import { onMounted, ref } from 'vue';
import { getRequestErrorMessage, request } from '@/service/request';
import { useAuth } from '@/hooks/business/auth';
import { localStg } from '@/utils/storage';
import StatusTag from '@/components/common/status-tag.vue';

defineOptions({ name: 'DemoHello' });

const { hasAuth } = useAuth();
const loading = ref(false);
const message = ref('');
const error = ref('');

async function callHello() {
  loading.value = true;
  error.value = '';
  message.value = '';
  try {
    const { data, error: err } = await request<{ message: string; tenant_id: string; user_id: string }>({
      url: '/api/v1/demo/hello',
      method: 'post',
      data: { name: 'AINP' },
      errorMode: 'inline'
    });
    if (err) {
      error.value = getRequestErrorMessage(err, 'request failed');
    } else if (data) {
      message.value = `${data.message} (tenant=${data.tenant_id}, user=${data.user_id})`;
    }
  } finally {
    loading.value = false;
  }
}

onMounted(() => {
  // 确保已登录态下有 token
  if (localStg.get('token')) {
    callHello();
  }
});
</script>

<template>
  <div class="min-h-500px flex-col-stretch gap-16px">
    <NCard title="Demo Hello" :bordered="false" class="card-wrapper">
      <NSpace vertical>
        <NAlert type="info" title="联调说明">
          本页对接后端
          <code>POST /api/v1/demo/hello</code>
          ，权限码
          <code>demo.hello</code>
          。
        </NAlert>
        <NSpace>
          <NButton type="primary" :loading="loading" :disabled="!hasAuth('demo.hello')" @click="callHello">
            打个招呼
          </NButton>
          <StatusTag v-if="hasAuth('demo.hello')" kind="success" label="有按钮权限 demo.hello" />
          <StatusTag v-else kind="warning" label="无按钮权限 demo.hello" />
        </NSpace>
        <NAlert v-if="message" type="success" :title="message" />
        <NAlert v-if="error" type="error" :title="error" />
      </NSpace>
    </NCard>
  </div>
</template>
