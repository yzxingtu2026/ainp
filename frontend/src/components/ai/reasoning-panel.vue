<script setup lang="ts">
import { ref, watch } from 'vue';
import { $t } from '@/locales';

const props = defineProps<{ text: string; live?: boolean; title?: string }>();
const expanded = ref(Boolean(props.live));
watch(() => props.live, live => {
  if (live) expanded.value = true;
  else expanded.value = false;
});
</script>

<template>
  <section class="mb-8px rounded-8px bg-gray-500/5 px-10px py-8px">
    <button
      type="button"
      class="flex w-full items-center gap-6px text-left text-12px text-gray-500"
      :aria-expanded="expanded"
      @click="expanded = !expanded"
    >
      <SvgIcon :icon="expanded ? 'mdi:chevron-down' : 'mdi:chevron-right'" />
      {{ live ? $t('chat.thinkingThinking') : (title || $t('chat.reasoningComplete')) }}
    </button>
    <div v-if="expanded" class="mt-6px whitespace-pre-wrap break-words text-13px text-gray-500">{{ text }}</div>
  </section>
</template>
