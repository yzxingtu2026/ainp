<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue';
import { Crepe, CrepeFeature } from '@milkdown/crepe';
import { replaceAll } from '@milkdown/kit/utils';
import '@milkdown/crepe/theme/common/style.css';
import '@milkdown/crepe/theme/classic.css';
import { useThemeStore } from '@/store/modules/theme';

defineOptions({ name: 'MarkdownEditor' });

const props = withDefaults(
  defineProps<{
    modelValue?: string;
    placeholder?: string;
    disabled?: boolean;
    maxlength?: number;
    height?: string | number;
  }>(),
  { modelValue: '', placeholder: '', disabled: false, maxlength: 0, height: '320px' }
);

const emit = defineEmits<{ 'update:modelValue': [value: string] }>();
const themeStore = useThemeStore();
const hostRef = ref<HTMLElement | null>(null);
const crepeRef = ref<Crepe | null>(null);
const syncingFromProp = ref(false);
let unmounted = false;
const charCount = computed(() => Array.from(props.modelValue || '').length);
const editorHeight = computed(() => (typeof props.height === 'number' ? `${props.height}px` : props.height));

onMounted(async () => {
  if (!hostRef.value) return;
  const crepe = new Crepe({
    root: hostRef.value,
    defaultValue: props.modelValue || '',
    features: { [CrepeFeature.ImageBlock]: false, [CrepeFeature.AI]: false },
    featureConfigs: { [CrepeFeature.Placeholder]: { text: props.placeholder } }
  });
  crepe.on(listener => {
    listener.markdownUpdated((_ctx, markdown) => {
      if (syncingFromProp.value || props.disabled) return;
      if (props.maxlength > 0 && Array.from(markdown).length > props.maxlength) {
        syncingFromProp.value = true;
        crepe.editor.action(replaceAll(props.modelValue || ''));
        syncingFromProp.value = false;
        return;
      }
      if (markdown !== props.modelValue) emit('update:modelValue', markdown);
    });
  });
  crepe.setReadonly(props.disabled);
  await crepe.create();
  if (unmounted) {
    await crepe.destroy();
    return;
  }
  crepeRef.value = crepe;
});

onBeforeUnmount(() => {
  unmounted = true;
  const crepe = crepeRef.value;
  crepeRef.value = null;
  void crepe?.destroy();
});

watch(
  () => props.modelValue,
  value => {
    const crepe = crepeRef.value;
    const next = value || '';
    if (!crepe || next === crepe.getMarkdown()) return;
    syncingFromProp.value = true;
    crepe.editor.action(replaceAll(next));
    syncingFromProp.value = false;
  }
);

watch(
  () => props.disabled,
  disabled => crepeRef.value?.setReadonly(disabled)
);
</script>

<template>
  <div
    class="markdown-editor"
    :class="{ 'markdown-editor--dark': themeStore.darkMode, 'markdown-editor--disabled': disabled }"
    :style="{ height: editorHeight }"
  >
    <div ref="hostRef" class="markdown-editor__host" />
    <div v-if="maxlength > 0" class="markdown-editor__count">{{ charCount }} / {{ maxlength }}</div>
  </div>
</template>

<style scoped>
.markdown-editor {
  display: flex;
  min-height: 180px;
  flex-direction: column;
  overflow: hidden;
  border: 1px solid var(--n-border-color, rgb(224 224 230));
  border-radius: 3px;
  background: var(--n-color, #fff);
  transition: border-color 0.3s;
}

.markdown-editor:focus-within {
  border-color: var(--n-border-color-focus, #18a058);
  box-shadow: 0 0 0 2px var(--n-box-shadow-focus, rgb(24 160 88 / 20%));
}

.markdown-editor__host {
  min-height: 0;
  flex: 1;
  overflow: auto;
}

.markdown-editor__host :deep(.milkdown) {
  min-height: 100%;
  background: transparent;
  color: var(--n-text-color, #333639);
  --crepe-color-background: transparent;
  --crepe-color-surface: var(--n-color, #fff);
  --crepe-color-surface-low: var(--n-color-modal, #f7f7fa);
  --crepe-color-on-background: var(--n-text-color, #333639);
  --crepe-color-on-surface: var(--n-text-color, #333639);
  --crepe-color-on-surface-variant: var(--n-text-color-2, #767c82);
  --crepe-color-primary: var(--n-color-target, #18a058);
  /* outline 在 Crepe 中实心用于图标 color/fill/stroke，边框均混 80% 透明，故映射文本级灰而非边框色 */
  --crepe-color-outline: var(--n-text-color-2, #767c82);
  --crepe-color-hover: var(--n-color-hover, #f3f3f5);
  --crepe-color-selected: var(--n-color-pressed, #e8e8ec);
}

.markdown-editor--dark .markdown-editor__host :deep(.milkdown) {
  --crepe-color-background: transparent;
  --crepe-color-surface: #2b2b2f;
  --crepe-color-surface-low: #333338;
  --crepe-color-on-background: #e5e7eb;
  --crepe-color-on-surface: #e5e7eb;
  --crepe-color-on-surface-variant: #a7abb3;
  --crepe-color-outline: #a7abb3;
  --crepe-color-hover: #38383d;
  --crepe-color-selected: #424248;
}

.markdown-editor--disabled {
  cursor: not-allowed;
  opacity: 0.65;
}

.markdown-editor__count {
  flex: none;
  padding: 4px 10px;
  color: var(--n-text-color-3, #a0a0a8);
  font-size: 12px;
  line-height: 20px;
  text-align: right;
}
</style>
