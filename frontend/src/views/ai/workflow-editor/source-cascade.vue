<script setup lang="ts">
import { computed, onMounted, ref } from 'vue';
import { Icon } from '@iconify/vue';
import { $t } from '@/locales';
import { outputTypeIcon } from './card-fields';
import { searchPicker } from './labels';
import type { PickerOption } from './labels';

const props = defineProps<{ options: PickerOption[] }>();
const emit = defineEmits<{ select: [path: string]; close: [] }>();

const needle = ref('');
const searchInput = ref<{ focus?: () => void }>();
const trail = ref<PickerOption[]>([]);
const columns = computed(() => {
  const result = [props.options];
  for (const item of trail.value) {
    if (item.children?.length) result.push(item.children);
  }
  return result;
});
const results = computed(() => searchPicker(props.options, needle.value));
const noUpstream = computed(() => props.options.length <= 1);

function expand(depth: number, option: PickerOption) {
  trail.value = [...trail.value.slice(0, depth), option];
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
        @click="emit('select', item.key)"
      >
        <Icon :icon="outputTypeIcon(item.type ?? 'any')" class="cascade-icon" />
        <span class="cascade-text">{{ item.label }}</span>
      </button>
    </div>
    <div v-else class="cascade-columns">
      <div v-for="(column, depth) in columns" :key="depth" class="cascade-column">
        <div
          v-for="option in column"
          :key="option.key"
          class="cascade-row"
          :class="{ active: trail[depth]?.key === option.key }"
        >
          <button type="button" class="cascade-label" @click="emit('select', option.key)">
            <Icon :icon="outputTypeIcon(option.type ?? 'any')" class="cascade-icon" />
            <span class="cascade-text">{{ option.label }}</span>
          </button>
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

<style scoped>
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
}
.cascade-column {
  flex: 1;
  min-width: 0;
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
</style>
