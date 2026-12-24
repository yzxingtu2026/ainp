<script setup lang="ts">
import { computed } from 'vue';
import { Icon } from '@iconify/vue';
import { $t } from '@/locales';
import type { StatusKind, StatusTagSize } from './status-tag';

defineOptions({ name: 'StatusTag' });

const props = withDefaults(
  defineProps<{
    kind: StatusKind;
    label?: string;
    i18nKey?: string;
    dot?: boolean;
    size?: StatusTagSize;
    icon?: string;
  }>(),
  { label: undefined, i18nKey: undefined, dot: true, size: 'small', icon: undefined }
);

const text = computed(() => props.label ?? (props.i18nKey ? $t(props.i18nKey as App.I18n.I18nKey) : ''));
</script>

<template>
  <span class="status-tag" :class="[`status-tag--${kind}`, `status-tag--${size}`]">
    <span v-if="dot" class="status-tag__dot" aria-hidden="true" />
    <Icon v-if="icon" :icon="icon" class="status-tag__icon" aria-hidden="true" />
    <span class="status-tag__label">
      <slot>{{ text }}</slot>
    </span>
  </span>
</template>

<style scoped>
.status-tag {
  --status-tag-base: var(--status-tag-neutral-color);
  --status-tag-text: var(--status-tag-neutral-text-color);

  display: inline-flex;
  align-items: center;
  gap: 6px;
  max-width: 100%;
  border: none;
  border-radius: 9999px;
  background: rgb(var(--status-tag-base) / var(--status-tag-tint-alpha));
  color: rgb(var(--status-tag-text));
  font-weight: 600;
  line-height: 1;
  white-space: nowrap;
  vertical-align: middle;
}

.status-tag--success {
  --status-tag-base: var(--status-tag-success-color);
  --status-tag-text: var(--status-tag-success-text-color);
}
.status-tag--warning {
  --status-tag-base: var(--status-tag-warning-color);
  --status-tag-text: var(--status-tag-warning-text-color);
}
.status-tag--info {
  --status-tag-base: var(--status-tag-info-color);
  --status-tag-text: var(--status-tag-info-text-color);
}
.status-tag--danger {
  --status-tag-base: var(--status-tag-danger-color);
  --status-tag-text: var(--status-tag-danger-text-color);
}
.status-tag--neutral {
  --status-tag-base: var(--status-tag-neutral-color);
  --status-tag-text: var(--status-tag-neutral-text-color);
}
.status-tag--processing {
  --status-tag-base: var(--status-tag-processing-color);
  --status-tag-text: var(--status-tag-processing-text-color);
}

.status-tag--tiny {
  height: 18px;
  padding: 0 7px;
  font-size: 12px;
  gap: 4px;
}
.status-tag--small {
  height: 22px;
  padding: 0 9px;
  font-size: 12px;
}
.status-tag--medium {
  height: 26px;
  padding: 0 10px;
  font-size: 13px;
}
.status-tag--large {
  height: 30px;
  padding: 0 12px;
  font-size: 14px;
}

.status-tag__dot {
  flex: none;
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: rgb(var(--status-tag-base));
}

.status-tag__icon {
  flex: none;
  font-size: 14px;
}

.status-tag__label {
  overflow: hidden;
  text-overflow: ellipsis;
}
</style>
