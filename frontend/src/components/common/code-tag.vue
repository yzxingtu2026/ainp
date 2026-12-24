<script setup lang="ts">
import { computed, onMounted, watch } from 'vue';
import { useCodeSetStore } from '@/store/modules/codeset';
import { codeSetItemKind } from './status-tag';
import StatusTag from './status-tag.vue';

defineOptions({ name: 'CodeTag' });

const props = defineProps<{ codeSet: string; value: string; spin?: boolean }>();
const store = useCodeSetStore();

const item = computed(() => store.get(props.codeSet)?.items.find(candidate => candidate.value === props.value));
const kind = computed(() => codeSetItemKind(item.value));

async function ensureLoaded() { await store.load([props.codeSet]); }
onMounted(ensureLoaded);
watch(() => props.codeSet, ensureLoaded);
</script>

<template>
  <StatusTag
    :kind="kind"
    :label="item?.label || value"
    :icon="item?.icon"
    :class="{ 'code-tag--deprecated': !item || item.deprecated, 'code-tag--spin': spin && item?.icon }"
  />
</template>

<style scoped>
.code-tag--deprecated {
  opacity: 0.6;
}
.code-tag--spin :deep(.status-tag__icon) {
  animation: code-tag-spin 1s linear infinite;
}
@keyframes code-tag-spin {
  to {
    transform: rotate(360deg);
  }
}
</style>
