<script setup lang="ts">
import { nextTick, ref, watch } from 'vue';
import { Icon } from '@iconify/vue';
import { $t } from '@/locales';
import { nodeNameLimit, nodeDescriptionLimit } from '@/utils/workflow/graph';

const props = defineProps<{
  nodeId: string;
  name: string;
  description: string;
  fallback: string;
}>();
const emit = defineEmits<{ 'update:name': [value: string]; 'update:description': [value: string] }>();

const open = ref(false);
const descriptionInput = ref<{ focus?: () => void }>();

watch(
  () => props.nodeId,
  () => {
    open.value = false;
  }
);

async function openDescription() {
  open.value = true;
  await nextTick();
  await nextTick();
  descriptionInput.value?.focus?.();
}

defineExpose({ openDescription });
</script>

<template>
  <NPopover v-model:show="open" trigger="click" placement="bottom-end" :width="320">
    <template #trigger>
      <NTooltip trigger="hover">
        <template #trigger>
          <NButton quaternary size="tiny" class="meta-edit" :aria-label="$t('workflow.editNodeMeta')">
            <Icon icon="mdi:pencil-outline" />
          </NButton>
        </template>
        {{ $t('workflow.editNodeMeta') }}
      </NTooltip>
    </template>
    <div class="meta-form" @keydown.esc.stop="open = false">
      <NFormItem :label="$t('workflow.name')">
        <NInput
          :value="name"
          size="small"
          :placeholder="fallback"
          :maxlength="nodeNameLimit"
          :count-graphemes="value => [...value].length"
          @update:value="value => emit('update:name', value)"
        />
      </NFormItem>
      <NFormItem :label="$t('workflow.nodeDescription')">
        <NInput
          ref="descriptionInput"
          type="textarea"
          size="small"
          :value="description"
          :autosize="{ minRows: 3, maxRows: 6 }"
          :maxlength="nodeDescriptionLimit"
          :count-graphemes="value => [...value].length"
          @update:value="value => emit('update:description', value)"
        />
      </NFormItem>
    </div>
  </NPopover>
</template>

<style scoped>
.meta-form {
  padding: 4px 2px;
}
.meta-form :deep(.n-form-item:last-child) {
  margin-bottom: 0;
}
</style>
