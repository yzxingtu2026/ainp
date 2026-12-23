<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue';
import { editor } from 'monaco-editor/esm/vs/editor/editor.api';
import 'monaco-editor/esm/vs/basic-languages/javascript/javascript.contribution';
import 'monaco-editor/esm/vs/basic-languages/python/python.contribution';
import 'monaco-editor/esm/vs/basic-languages/shell/shell.contribution';
// oxlint-disable-next-line import/default -- Vite virtual worker module
import EditorWorker from 'monaco-editor/esm/vs/editor/editor.worker?worker';
import { copyPlainText } from '@/components/ai/clipboard';
import { useThemeStore } from '@/store/modules/theme';
import { $t } from '@/locales';

const props = withDefaults(defineProps<{ value: string; language?: string; label: string }>(), {
  language: 'plaintext'
});
const theme = useThemeStore();
const host = ref<HTMLDivElement>();
const wrap = ref(true);
const copyStatus = ref<'copy' | 'copied' | 'copyFailed'>('copy');
const language = computed(() => (props.language === 'node' ? 'javascript' : props.language));
let instance: editor.IStandaloneCodeEditor | undefined;

async function copy() {
  copyStatus.value = (await copyPlainText(props.value)) ? 'copied' : 'copyFailed';
}
onMounted(() => {
  if (!host.value) return;
  self.MonacoEnvironment ??= { getWorker: () => new EditorWorker() };
  instance = editor.create(host.value, {
    value: props.value,
    language: language.value,
    ariaLabel: props.label,
    theme: theme.darkMode ? 'vs-dark' : 'vs',
    readOnly: true,
    domReadOnly: true,
    lineNumbers: 'on',
    wordWrap: 'on',
    automaticLayout: true,
    minimap: { enabled: false },
    scrollBeyondLastLine: false,
    renderWhitespace: 'selection',
    stopRenderingLineAfter: -1
  });
});
watch(
  () => props.value,
  value => {
    instance?.setValue(value);
    copyStatus.value = 'copy';
  }
);
watch(language, value => {
  const model = instance?.getModel();
  if (model) editor.setModelLanguage(model, value);
});
watch(
  () => props.label,
  ariaLabel => instance?.updateOptions({ ariaLabel })
);
watch(
  () => theme.darkMode,
  dark => editor.setTheme(dark ? 'vs-dark' : 'vs')
);
watch(wrap, value => instance?.updateOptions({ wordWrap: value ? 'on' : 'off' }));
onBeforeUnmount(() => {
  const model = instance?.getModel();
  instance?.dispose();
  model?.dispose();
});
</script>

<template>
  <div class="code-viewer">
    <NSpace align="center" justify="space-between" class="mb-8px">
      <NTag size="small">{{ language }}</NTag>
      <NSpace align="center">
        <NCheckbox v-model:checked="wrap">{{ $t('codeViewer.wordWrap') }}</NCheckbox>
        <NButton size="small" :disabled="!value" @click="copy">{{ $t(`codeViewer.${copyStatus}`) }}</NButton>
      </NSpace>
    </NSpace>
    <div ref="host" class="code-viewer-editor" />
  </div>
</template>

<style scoped>
.code-viewer {
  min-width: 0;
}
.code-viewer-editor {
  height: min(48vh, 420px);
  min-height: 180px;
  overflow: hidden;
}
</style>
