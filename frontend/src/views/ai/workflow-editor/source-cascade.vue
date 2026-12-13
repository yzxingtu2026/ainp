<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue';
import { Icon } from '@iconify/vue';
import { $t } from '@/locales';
import { outputTypeIcon } from './card-fields';
import { resolveArrayIndexes, searchPicker } from './labels';
import type { PickerOption } from './labels';

const props = defineProps<{ options: PickerOption[] }>();
const emit = defineEmits<{ select: [path: string]; close: [] }>();

const needle = ref('');
const searchInput = ref<{ focus?: () => void }>();
const trail = ref<string[]>([]);
const indexes = ref<Record<string, number>>({});
const resolved = computed(() => resolveArrayIndexes(props.options, indexes.value));
const columnsEl = ref<HTMLElement>();
const columns = computed(() => {
  const result = [{ options: resolved.value, prefix: '' }];
  let level = resolved.value;
  let prefix = '';
  for (const key of trail.value) {
    const option = level.find(item => item.key === key);
    if (!option?.children?.length) break;
    prefix = prefix ? prefix + ' · ' + option.label : option.label;
    level = option.children;
    result.push({ options: level, prefix });
  }
  return result;
});
const results = computed(() => searchPicker(resolved.value, needle.value));
const noUpstream = computed(
  () => props.options.length === 0 || (props.options.length === 1 && props.options[0].key === '$input')
);

function expand(depth: number, option: PickerOption) {
  trail.value = [...trail.value.slice(0, depth), option.key];
}
watch(
  () => columns.value.length,
  async (count, previous) => {
    if (count <= (previous ?? 0)) return;
    await nextTick();
    columnsEl.value?.scrollTo?.({ left: columnsEl.value.scrollWidth, behavior: 'smooth' });
  }
);
function setIndex(option: PickerOption, index: number) {
  if (option.arrayBase === undefined) return;
  const next = Math.max(0, Math.floor(index));
  indexes.value = { ...indexes.value, [option.arrayBase]: next };
  const position = trail.value.indexOf(option.key);
  if (position >= 0) trail.value = [...trail.value.slice(0, position), option.arrayBase + '/' + next];
}
onMounted(() => searchInput.value?.focus?.());
</script>

<template>
  <div class="source-cascade" @keydown.esc.stop="emit('close')">
    <NInput
      ref="searchInput"
      v-model:value="needle"
      size="small"
      clearable
      class="cascade-search"
      :placeholder="$t('workflow.sourceSearch')"
    />
    <p v-if="noUpstream" class="cascade-empty">{{ $t('workflow.sourceEmpty') }}</p>
    <div v-if="needle.trim()" class="cascade-results">
      <p v-if="!results.length" class="cascade-empty">{{ $t('workflow.sourceNoMatch') }}</p>
      <button
        v-for="item in results"
        :key="item.key"
        type="button"
        class="cascade-label"
        :title="item.label"
        @click="emit('select', item.key)"
      >
        <Icon :icon="outputTypeIcon(item.type ?? 'any')" class="cascade-icon" />
        <span class="cascade-text">{{ item.label }}</span>
      </button>
    </div>
    <div v-else ref="columnsEl" class="cascade-columns">
      <div v-for="(column, depth) in columns" :key="depth" class="cascade-column">
        <div
          v-for="option in column.options"
          :key="option.key"
          class="cascade-row"
          :class="{ active: trail[depth] === option.key }"
        >
          <button
            type="button"
            class="cascade-label"
            :title="column.prefix ? column.prefix + ' · ' + option.label : option.label"
            @click="emit('select', option.key)"
          >
            <Icon :icon="outputTypeIcon(option.type ?? 'any')" class="cascade-icon" />
            <span class="cascade-text">{{ option.label }}</span>
          </button>
          <NInputNumber
            v-if="option.arrayBase !== undefined"
            class="cascade-index"
            size="tiny"
            :show-button="false"
            :min="0"
            :value="Number(option.key.slice(option.arrayBase.length + 1))"
            :aria-label="$t('workflow.arrayIndex')"
            @update:value="value => setIndex(option, value ?? 0)"
            @click.stop
          />
          <button
            v-if="option.children?.length"
            type="button"
            class="cascade-expand"
            :aria-label="option.label"
            @click="expand(depth, option)"
          >
            <Icon icon="mdi:chevron-right" />
          </button>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped lang="scss">
.source-cascade {
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.cascade-empty {
  margin: 4px 0;
  font-size: 12px;
  color: rgba(137, 147, 165, 0.9);
}
.cascade-columns {
  display: flex;
  gap: 4px;
  max-height: 280px;
  overflow-x: auto;
  padding-bottom: 4px;

  @include scrollbar(6px, rgba(71, 133, 207, 0.45), rgba(110, 163, 224, 0.5));
}
.cascade-column {
  flex: 1 0 170px;
  min-width: 170px;
  overflow-y: auto;
  border-right: 1px solid rgba(137, 147, 165, 0.2);
}
.cascade-column:last-child {
  border-right: none;
}
.cascade-results {
  max-height: 280px;
  overflow-y: auto;
}
.cascade-row {
  display: flex;
  align-items: center;
  border-radius: 4px;
}
.cascade-row.active {
  background-color: rgba(137, 147, 165, 0.16);
}
.cascade-label {
  display: flex;
  flex: 1;
  align-items: center;
  gap: 6px;
  min-width: 0;
  padding: 6px;
  border: none;
  border-radius: 4px;
  background: transparent;
  font-size: 13px;
  color: inherit;
  text-align: left;
  cursor: pointer;
}
.cascade-label:hover {
  background-color: rgba(137, 147, 165, 0.14);
}
.cascade-icon {
  flex-shrink: 0;
  font-size: 14px;
  opacity: 0.75;
}
.cascade-text {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.cascade-expand {
  flex-shrink: 0;
  padding: 6px 4px;
  border: none;
  border-radius: 4px;
  background: transparent;
  color: inherit;
  cursor: pointer;
}
.cascade-expand:hover {
  background-color: rgba(137, 147, 165, 0.2);
}
.cascade-index {
  flex-shrink: 0;
  width: 64px;
  margin-right: 4px;
}
</style>
