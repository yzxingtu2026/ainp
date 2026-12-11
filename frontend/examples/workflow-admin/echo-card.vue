<script setup lang="ts">
defineProps<{ title: string; config: Record<string, unknown> }>();
</script>

<template>
  <strong>{{ title }}</strong>
  <div v-if="config.prefix">{{ config.prefix }}…</div>
</template>
