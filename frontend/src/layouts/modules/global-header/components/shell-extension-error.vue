<script setup lang="ts">
import StatusTag from '@/components/common/status-tag.vue';
</script>

<template>
  <StatusTag kind="danger" :label="$t('common.shellExtensionUnavailable')" />
</template>
