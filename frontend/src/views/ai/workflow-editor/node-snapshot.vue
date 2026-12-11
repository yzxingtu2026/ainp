<script setup lang="ts">
import type { NodeRun } from '@/service/api/workflows';
import type { Schema } from '@/utils/workflow/graph';
import { isObject, writeJson } from '@/utils/workflow/graph';
import { $t } from '@/locales';

defineProps<{ record: NodeRun; output?: Schema | null }>();
</script>

<template>
  <NAlert v-if="record.error" type="error" :title="$t('workflow.error')">{{ record.error }}</NAlert>
  <h4>{{ $t('workflow.nodeInput') }}</h4>
  <pre>{{ writeJson(record.input_json, true) }}</pre>
  <h4>{{ $t('workflow.output') }}</h4>
  <dl v-if="isObject(record.output_json)">
    <template v-for="(v, key) in record.output_json" :key="key">
      <dt>{{ output?.properties?.[key]?.title || key }}</dt>
      <dd>
        <small v-if="!output?.properties?.[key]?.title && output?.properties?.[key]?.description">
          {{ output?.properties?.[key]?.description }}
        </small>
        <pre>{{ writeJson(v, true) }}</pre>
      </dd>
    </template>
  </dl>
  <pre v-else>{{ writeJson(record.output_json, true) }}</pre>
</template>

<style scoped>
pre {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
h4,
dt {
  font-weight: 600;
  margin-top: 8px;
}
</style>
