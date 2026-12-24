<script setup lang="ts">
defineOptions({ name: 'DarkModeContainer' });

interface Props {
  inverted?: boolean;
}

defineProps<Props>();
</script>

<template>
  <div
    class="dark-mode-container bg-container transition-300"
    :class="inverted ? 'bg-inverted text-#e0e0e0 dark-mode-container--inverted' : 'text-base-text'"
  >
    <slot></slot>
  </div>
</template>

<style scoped></style>
