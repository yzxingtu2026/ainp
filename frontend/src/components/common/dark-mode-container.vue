<script setup lang="ts">
defineOptions({ name: 'DarkModeContainer' });

interface Props {
  inverted?: boolean;
}

defineProps<Props>();
</script>

<template>
  <div
    class="dark-mode-container bg-container text-base-text transition-300"
    :class="{ 'bg-inverted text-#e0e0e0 dark-mode-container--inverted': inverted }"
  >
    <slot></slot>
  </div>
</template>

<style scoped></style>
