<script setup lang="ts">
import { computed, ref } from 'vue';
import { $t } from '@/locales';

defineOptions({ name: 'ContextUsageGauge' });

const props = withDefaults(defineProps<{ usedTokens?: number; contextWindow?: number; compact?: boolean }>(), {
  usedTokens: 0,
  contextWindow: 0,
  compact: false
});
const open = ref(false);
const used = computed(() => Math.max(0, Number.isFinite(props.usedTokens) ? props.usedTokens : 0));
const windowTokens = computed(() => Math.max(0, Number.isFinite(props.contextWindow) ? props.contextWindow : 0));
const percent = computed(() =>
  windowTokens.value > 0 ? Math.min(100, Math.round((used.value / windowTokens.value) * 100)) : 0
);
const warning = computed(() => windowTokens.value > 0 && used.value / windowTokens.value >= 0.85);
const title = computed(() => $t('chat.contextUsage', { percent: percent.value }));
const formatter = new Intl.NumberFormat();

function onKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape') open.value = false;
}
</script>

<template>
  <NPopover v-model:show="open" trigger="click" placement="top-start" :show-arrow="false">
    <template #trigger>
      <button
        type="button"
        class="context-gauge"
        :class="{ 'context-gauge--warning': warning, 'context-gauge--compact': compact }"
        :aria-label="title"
        :aria-expanded="open"
        :title="title"
        @keydown="onKeydown"
      >
        <svg class="context-gauge__ring" viewBox="0 0 24 24" aria-hidden="true">
          <circle class="context-gauge__track" cx="12" cy="12" r="9" />
          <circle
            class="context-gauge__progress"
            cx="12"
            cy="12"
            r="9"
            pathLength="100"
            :style="{ strokeDasharray: `${percent} 100` }"
          />
        </svg>
        <span>{{ percent }}%</span>
      </button>
    </template>
    <div class="context-gauge__details" @keydown="onKeydown">
      <div>{{ $t('chat.contextUsed', { used: formatter.format(used), window: formatter.format(windowTokens) }) }}</div>
      <div>{{ $t('chat.contextThreshold') }}</div>
    </div>
  </NPopover>
</template>

<style scoped>
.context-gauge {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 4px;
  flex-shrink: 0;
  min-width: 0;
  padding: 3px 6px;
  border: 0;
  border-radius: 999px;
  background: transparent;
  color: rgb(var(--primary-color));
  cursor: pointer;
  font-size: 11px;
  line-height: 1;
  transition:
    background-color 0.2s ease,
    color 0.2s ease;
}
.context-gauge:hover,
.context-gauge[aria-expanded='true'] {
  background: rgb(var(--primary-color) / 10%);
}
.context-gauge:focus-visible {
  outline: 2px solid currentColor;
  outline-offset: 2px;
}
.context-gauge--warning {
  color: rgb(var(--warning-color));
}
.context-gauge--warning:hover,
.context-gauge--warning[aria-expanded='true'] {
  background: rgb(var(--warning-color) / 12%);
}
.context-gauge__ring {
  width: 19px;
  height: 19px;
  transform: rotate(-90deg);
}
.context-gauge__track,
.context-gauge__progress {
  fill: none;
  stroke-width: 2.5;
}
.context-gauge__track {
  stroke: currentColor;
  opacity: 0.2;
}
.context-gauge__progress {
  stroke: currentColor;
  stroke-linecap: round;
  transition: stroke-dasharray 0.3s ease;
}
.context-gauge__details {
  display: grid;
  gap: 4px;
  max-width: min(280px, 80vw);
  font-size: 12px;
}
@media (prefers-reduced-motion: reduce) {
  .context-gauge,
  .context-gauge__progress {
    transition: none;
  }
}
</style>
