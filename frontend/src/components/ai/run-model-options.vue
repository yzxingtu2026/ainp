<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { $t } from '@/locales';
import type { ReasoningEffort } from '@/composables/use-run-model-options';

const props = defineProps<{
  models: Api.AI.AvailableChatModel[];
  defaultAlias: string;
  disabled?: boolean;
}>();
const modelAlias = defineModel<string>('modelAlias', { default: '' });
const reasoningEffort = defineModel<ReasoningEffort>('reasoningEffort', { default: '' });
const modelOpen = ref(false);
const effortOpen = ref(false);
const modelButton = ref<HTMLButtonElement | null>(null);
const effortButton = ref<HTMLButtonElement | null>(null);
const selectedAlias = computed(() => modelAlias.value || props.defaultAlias);
const selectedModel = computed(() => props.models.find(item => item.code === selectedAlias.value));
const modelName = computed(
  () =>
    selectedModel.value?.display_name ||
    selectedModel.value?.code ||
    selectedAlias.value ||
    $t('page.aiWorkspace.modelChoice')
);
const effortOrder = ['off', 'low', 'medium', 'high'] as const;
const efforts = computed<ReasoningEffort[]>(() => [
  '',
  ...effortOrder.filter(effort => selectedModel.value?.available_efforts.includes(effort))
]);
const effortIndex = computed(() => Math.max(0, efforts.value.indexOf(reasoningEffort.value)));
const reasoningAvailable = computed(() => Boolean(selectedModel.value?.available_efforts.length));

function effortLabel(effort: ReasoningEffort): string {
  switch (effort) {
    case 'off':
      return $t('page.aiWorkspace.effortOff');
    case 'low':
      return $t('page.aiWorkspace.effortLow');
    case 'medium':
      return $t('page.aiWorkspace.effortMedium');
    case 'high':
      return $t('page.aiWorkspace.effortHigh');
    default:
      return $t('page.aiWorkspace.effortDefault');
  }
}

function selectModel(code: string) {
  modelAlias.value = code === props.defaultAlias ? '' : code;
  const model = props.models.find(item => item.code === code);
  if (model && reasoningEffort.value && !model.available_efforts.includes(reasoningEffort.value))
    reasoningEffort.value = '';
  modelOpen.value = false;
  modelButton.value?.focus();
}

function updateEffort(event: Event) {
  const input = event.target as HTMLInputElement;
  reasoningEffort.value = efforts.value[Number(input.value)] || '';
}

function onModelShow(show: boolean) {
  modelOpen.value = show && !props.disabled;
  if (show) effortOpen.value = false;
}

function onEffortShow(show: boolean) {
  effortOpen.value = show && !props.disabled;
  if (show) modelOpen.value = false;
}

function onEscape(event: KeyboardEvent) {
  if (event.key !== 'Escape') return;
  if (!modelOpen.value && !effortOpen.value) return;
  event.preventDefault();
  event.stopPropagation();
  const trigger = modelOpen.value ? modelButton.value : effortButton.value;
  modelOpen.value = false;
  effortOpen.value = false;
  trigger?.focus();
}

watch(
  () => props.disabled,
  disabled => {
    if (disabled) {
      modelOpen.value = false;
      effortOpen.value = false;
    }
  }
);
watch(selectedModel, model => {
  if (model && reasoningEffort.value && !model.available_efforts.includes(reasoningEffort.value))
    reasoningEffort.value = '';
});
</script>

<template>
  <div class="run-model-options" :aria-label="$t('page.aiWorkspace.runOptions')" @keydown="onEscape">
    <NPopover :show="modelOpen" trigger="click" placement="top-end" :show-arrow="false" @update:show="onModelShow">
      <template #trigger>
        <button
          ref="modelButton"
          type="button"
          class="run-model-options__model"
          :disabled="disabled"
          :aria-label="`${$t('page.aiWorkspace.modelChoice')}: ${modelName}`"
          :aria-expanded="modelOpen"
          aria-haspopup="listbox"
        >
          <SvgIcon icon="mdi:creation" class="run-model-options__model-icon" />
          <span class="run-model-options__name">{{ modelName }}</span>
          <SvgIcon icon="mdi:chevron-down" class="run-model-options__chevron" />
        </button>
      </template>
      <div
        class="run-model-options__list"
        role="listbox"
        :aria-label="$t('page.aiWorkspace.modelChoice')"
        @keydown="onEscape"
      >
        <button
          v-if="defaultAlias && !models.some(item => item.code === defaultAlias)"
          type="button"
          class="run-model-options__option"
          role="option"
          :aria-selected="selectedAlias === defaultAlias"
          @click="selectModel(defaultAlias)"
        >
          <span>{{ defaultAlias }}</span>
          <SvgIcon v-if="selectedAlias === defaultAlias" icon="mdi:check" />
        </button>
        <button
          v-for="item in models"
          :key="item.code"
          type="button"
          class="run-model-options__option"
          role="option"
          :aria-selected="selectedAlias === item.code"
          @click="selectModel(item.code)"
        >
          <span>{{ item.display_name || item.code }}</span>
          <SvgIcon v-if="selectedAlias === item.code" icon="mdi:check" />
        </button>
      </div>
    </NPopover>
    <span class="run-model-options__divider" aria-hidden="true" />
    <NPopover :show="effortOpen" trigger="click" placement="top-end" :show-arrow="false" @update:show="onEffortShow">
      <template #trigger>
        <button
          ref="effortButton"
          type="button"
          class="run-model-options__effort"
          :disabled="disabled"
          :aria-label="`${$t('page.aiWorkspace.reasoningEffort')}: ${effortLabel(reasoningEffort)}`"
          :aria-expanded="effortOpen"
          aria-haspopup="dialog"
        >
          {{ effortLabel(reasoningEffort) }}
        </button>
      </template>
      <div
        class="run-model-options__slider-panel"
        role="dialog"
        :aria-label="$t('page.aiWorkspace.reasoningEffort')"
        @keydown="onEscape"
      >
        <span class="run-model-options__slider-title">{{ $t('page.aiWorkspace.reasoningEffort') }}</span>
        <strong class="run-model-options__current">{{ effortLabel(reasoningEffort) }}</strong>
        <template v-if="reasoningAvailable">
          <input
            class="run-model-options__range"
            type="range"
            min="0"
            :max="efforts.length - 1"
            step="1"
            :value="effortIndex"
            :style="{ '--effort-progress': `${(effortIndex / (efforts.length - 1)) * 100}%` }"
            :aria-label="$t('page.aiWorkspace.reasoningEffort')"
            :aria-valuetext="effortLabel(reasoningEffort)"
            @input="updateEffort"
          />
          <div class="run-model-options__ticks">
            <button
              v-for="(effort, index) in efforts"
              :key="effort"
              type="button"
              class="run-model-options__tick"
              :class="{ 'run-model-options__tick--selected': index === effortIndex }"
              :aria-label="effortLabel(effort)"
              :aria-pressed="index === effortIndex"
              @click="reasoningEffort = effort"
            >
              <span class="run-model-options__dot" aria-hidden="true" />
              <span>{{ effortLabel(effort) }}</span>
            </button>
          </div>
        </template>
        <p v-else class="run-model-options__hint">{{ $t('page.aiWorkspace.reasoningUnavailable') }}</p>
      </div>
    </NPopover>
  </div>
</template>

<style scoped>
.run-model-options {
  position: relative;
  display: inline-flex;
  align-items: center;
  min-width: 0;
  max-width: min(270px, 100%);
  height: 34px;
  border: 1px solid rgb(var(--primary-color) / 18%);
  border-radius: 999px;
  background: rgb(var(--primary-color) / 7%);
  color: inherit;
  font-size: 12px;
}
.run-model-options button {
  font: inherit;
}
.run-model-options__model,
.run-model-options__effort {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  height: 100%;
  border: 0;
  background: transparent;
  color: inherit;
  cursor: pointer;
  transition:
    background-color 160ms ease,
    color 160ms ease,
    transform 160ms ease;
}
.run-model-options__model {
  min-width: 0;
  padding: 0 6px 0 10px;
  border-radius: 999px 0 0 999px;
}
.run-model-options__effort {
  flex: none;
  padding: 0 26px 0 7px;
  border-radius: 0 999px 999px 0;
}
.run-model-options__model:hover:not(:disabled),
.run-model-options__effort:hover:not(:disabled) {
  background: rgb(var(--primary-color) / 14%);
  color: rgb(var(--primary-color));
}
.run-model-options__model:active:not(:disabled),
.run-model-options__effort:active:not(:disabled) {
  transform: scale(0.97);
}
.run-model-options button:disabled {
  cursor: not-allowed;
  opacity: 0.5;
}
.run-model-options button:focus-visible,
.run-model-options__range:focus-visible {
  outline: 2px solid rgb(var(--primary-color));
  outline-offset: 2px;
}
.run-model-options__model-icon {
  flex: none;
  font-size: 16px;
  color: rgb(var(--primary-color));
}
.run-model-options__chevron {
  position: absolute;
  top: 50%;
  right: 7px;
  z-index: 1;
  transform: translateY(-50%);
  font-size: 15px;
}
.run-model-options__name {
  min-width: 0;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}
.run-model-options__divider {
  flex: none;
  width: 1px;
  height: 16px;
  background: rgb(var(--primary-color) / 22%);
}
.run-model-options__list {
  width: min(280px, 75vw);
  max-height: 260px;
  overflow-y: auto;
  padding: 4px;
}
.run-model-options__option {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  width: 100%;
  padding: 9px 10px;
  border: 0;
  border-radius: 8px;
  background: transparent;
  color: inherit;
  text-align: left;
  cursor: pointer;
}
.run-model-options__option:hover,
.run-model-options__option[aria-selected='true'] {
  background: rgb(var(--primary-color) / 12%);
  color: rgb(var(--primary-color));
}
.run-model-options__slider-panel {
  width: min(280px, 75vw);
  padding: 12px 10px 6px;
  text-align: center;
}
.run-model-options__slider-title {
  display: block;
  font-size: 12px;
  opacity: 0.7;
}
.run-model-options__current {
  display: block;
  margin: 4px 0 18px;
  font-size: 28px;
  line-height: 1.2;
}
.run-model-options__range {
  display: block;
  width: calc(100% - 24px);
  height: 6px;
  margin: 0 12px 12px;
  appearance: none;
  border-radius: 999px;
  background: linear-gradient(
    to right,
    rgb(var(--primary-color)) var(--effort-progress),
    rgb(var(--primary-color) / 20%) var(--effort-progress)
  );
  cursor: pointer;
}
.run-model-options__range::-webkit-slider-thumb {
  width: 18px;
  height: 18px;
  appearance: none;
  border: 3px solid rgb(var(--primary-color));
  border-radius: 50%;
  background: rgb(var(--container-bg-color));
  box-shadow: 0 2px 8px rgb(0 0 0 / 18%);
}
.run-model-options__range::-moz-range-thumb {
  width: 12px;
  height: 12px;
  border: 3px solid rgb(var(--primary-color));
  border-radius: 50%;
  background: rgb(var(--container-bg-color));
  box-shadow: 0 2px 8px rgb(0 0 0 / 18%);
}
.run-model-options__ticks {
  display: flex;
  justify-content: space-between;
  gap: 2px;
}
.run-model-options__tick {
  display: flex;
  flex: 1;
  flex-direction: column;
  align-items: center;
  gap: 5px;
  min-width: 0;
  padding: 3px 0;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: inherit;
  font-size: 11px;
  cursor: pointer;
}
.run-model-options__tick:hover,
.run-model-options__tick--selected {
  color: rgb(var(--primary-color));
}
.run-model-options__dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: rgb(var(--primary-color) / 30%);
}
.run-model-options__tick--selected .run-model-options__dot {
  background: rgb(var(--primary-color));
}
.run-model-options__hint {
  margin: 4px 0 8px;
  color: rgba(127, 127, 127, 0.95);
  font-size: 12px;
}
</style>
