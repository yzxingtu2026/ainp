<script setup lang="ts">
import { computed, ref } from 'vue';
import { NInput } from 'naive-ui';
import AppSelect from '@/components/common/app-select.vue';
import { $t } from '@/locales';
import type { ImageSizing } from '@/service/api/workflows';
import { dimensions, sizeIssue } from './image-size';

const props = defineProps<{ value: unknown; choices: ImageSizing[]; disabled?: boolean }>();
const emit = defineEmits<{ change: [value: string | undefined] }>();
const raw = computed(() => (typeof props.value === 'string' ? props.value : ''));
const presets = computed(() => props.choices.flatMap(choice => choice.presets ?? []));
const native = computed(() => [...new Set(props.choices.flatMap(choice => choice.native ?? []))]);
const pixelModels = computed(() => props.choices.filter(choice => choice.custom));
const preset = computed(() => presets.value.find(item => item.size === raw.value.replace('*', 'x')));
const isNative = computed(() => native.value.includes(raw.value));
const customValue = ref<string>();
const custom = computed(
  () =>
    pixelModels.value.length > 0 &&
    !isNative.value &&
    (customValue.value === raw.value || (!preset.value && props.value !== undefined))
);
const ratio = computed(() => (custom.value ? 'custom' : (preset.value?.ratio ?? (isNative.value ? 'native' : null))));
const tier = computed(() => preset.value?.tier ?? (isNative.value ? raw.value : undefined));
function ratioPreset(next: string) {
  const rows = presets.value.filter(item => item.ratio === next);
  return rows.find(item => item.tier === tier.value) ?? rows.find(item => item.tier === '1K') ?? rows[0];
}
const nativeChoice = computed(() => (native.value.includes(tier.value ?? '') ? tier.value : native.value[0]));
const options = computed(() => {
  const rows = [...new Set(presets.value.map(item => item.ratio))].map(value => {
    const choice = ratioPreset(value);
    return { value, label: choice && choice.tier !== (tier.value ?? '1K') ? value + ' · ' + choice.tier : value };
  });
  if (pixelModels.value.length) rows.push({ value: 'custom', label: $t('workflow.imageCustom') });
  if (native.value.length)
    rows.push({ value: 'native', label: $t('workflow.imageNative') + ' · ' + nativeChoice.value });
  return rows;
});
const tiers = computed(() => {
  if (!pixelModels.value.length || ratio.value === 'native') return native.value;
  return [...new Set(presets.value.filter(item => !ratio.value || item.ratio === ratio.value).map(item => item.tier))];
});
const pair = computed(() => raw.value.split(/[x*]/));
const info = computed(() => dimensions(raw.value));
const pixels = computed(() => {
  if (!info.value) return '';
  const n = info.value.pixels;
  return n % 10000n === 0n
    ? $t('workflow.imagePixelCount', { count: String(n / 10000n) })
    : $t('workflow.imagePixels', { count: String(n) });
});
const checks = computed(() =>
  pixelModels.value.map(model => ({ limits: model.limits, issue: sizeIssue(raw.value, model.limits) }))
);
const invalid = computed(() => checks.value.every(check => check.issue));
const recommendation = computed(() => {
  const all = presets.value;
  return (
    all.find(item => item.ratio === info.value?.ratio && item.tier === '1K') ??
    all.find(item => item.size === '1024x1024') ??
    all[0]
  )?.size;
});
function setSize(value?: string) {
  customValue.value = undefined;
  emit('change', value);
}
function selectRatio(next: unknown) {
  if (next === 'custom') {
    const value = isNative.value || !raw.value ? 'x' : raw.value;
    customValue.value = value;
    if (value !== props.value) emit('change', value);
    return;
  }
  if (next === 'native') return setSize(nativeChoice.value);
  if (typeof next !== 'string') return setSize();
  setSize(ratioPreset(next)?.size);
}
function selectTier(next: string) {
  if (!pixelModels.value.length || isNative.value) return setSize(next === raw.value ? undefined : next);
  const rows = presets.value.filter(item => item.tier === next);
  setSize((rows.find(item => item.ratio === (ratio.value ?? '1:1')) ?? rows[0])?.size);
}
function edit(index: number, text: string) {
  if (/[x*×]/.test(text)) return;
  const value = [index === 0 ? text : (pair.value[0] ?? ''), index === 1 ? text : (pair.value[1] ?? '')].join('x');
  customValue.value = value;
  emit('change', value);
}
</script>

<template>
  <div class="image-size">
    <AppSelect
      v-if="pixelModels.length"
      clearable
      :disabled="disabled"
      :options="options"
      :value="ratio"
      :placeholder="$t('workflow.imageModelDefault')"
      @update:value="selectRatio"
    />
    <template v-if="custom">
      <div class="pixels">
        <template v-for="(label, index) in [$t('workflow.imageWidth'), $t('workflow.imageHeight')]" :key="index">
          <span v-if="index" aria-hidden="true">×</span>
          <label>
            {{ label }}
            <NInput
              :disabled="disabled"
              :input-props="{ inputmode: 'numeric', 'aria-label': label }"
              :maxlength="32"
              :value="pair[index] ?? ''"
              :status="invalid ? 'error' : undefined"
              @update:value="text => edit(index, text)"
            />
          </label>
        </template>
      </div>
      <small v-if="info">{{ info.ratio }} · {{ pixels }}</small>
      <template v-for="({ limits, issue }, i) in checks" :key="i">
        <small v-if="Object.keys(limits).length">
          {{
            $t('workflow.imageLimits', {
              width: [limits.min_width ?? 1, limits.max_width ?? '∞'].join('–'),
              height: [limits.min_height ?? 1, limits.max_height ?? '∞'].join('–'),
              pixels: [limits.min_pixels ?? 1, limits.max_pixels ?? '∞'].join('–'),
              aspect: limits.max_aspect ?? '∞',
              step: limits.step ?? 1
            })
          }}
        </small>
        <small v-if="invalid && issue" class="text-error">{{ $t(issue) }}</small>
      </template>
      <button
        v-if="recommendation && recommendation !== raw"
        type="button"
        :disabled="disabled"
        class="recommend"
        @click="setSize(recommendation)"
      >
        {{ $t('workflow.imageRecommend') }} · {{ recommendation.replace('x', ' × ') }}
      </button>
    </template>
    <template v-else-if="tiers.length">
      <small v-if="pixelModels.length">{{ $t('workflow.imageTier') }}</small>
      <div class="tiers" role="group" :aria-label="$t('workflow.imageTier')">
        <button
          v-for="item in tiers"
          :key="item"
          type="button"
          :disabled="disabled"
          :aria-pressed="tier === item"
          @click="selectTier(item)"
        >
          {{ item }}
        </button>
      </div>
    </template>
    <small v-if="info || isNative">
      {{ $t('workflow.imageOutput') }} · {{ info ? raw.replace(/[x*]/, ' × ') + ' px' : raw }}
    </small>
  </div>
</template>

<style scoped>
.image-size {
  display: grid;
  gap: 6px;
  min-width: 0;
}
.pixels {
  display: flex;
  align-items: end;
  gap: 6px;
}
.pixels label {
  min-width: 0;
  font-size: 12px;
}
.pixels span {
  line-height: 34px;
}
.tiers {
  display: flex;
  flex-wrap: wrap;
  gap: 2px;
  padding: 3px;
  background: rgba(128, 138, 160, 0.12);
  border-radius: 7px;
}
.tiers button {
  flex: 1;
  padding: 5px;
  border-radius: 5px;
  color: inherit;
}
.tiers button[aria-pressed='true'] {
  background: rgb(var(--container-bg-color));
  box-shadow: 0 1px 4px #19253d26;
  color: rgb(var(--primary-color));
  font-weight: 600;
}
.recommend {
  color: rgb(var(--primary-color));
  text-align: left;
}
button:disabled {
  opacity: 0.6;
  cursor: not-allowed;
}
</style>
