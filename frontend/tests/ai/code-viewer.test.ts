import { flushPromises, mount } from '@vue/test-utils';
import { expect, it, vi } from 'vitest';
import CodeViewer from '@/components/common/code-viewer.vue';
import { copyPlainText } from '@/components/ai/clipboard';

const monaco = vi.hoisted(() => {
  const model = { dispose: vi.fn() };
  const instance = { dispose: vi.fn(), getModel: () => model, updateOptions: vi.fn(), setValue: vi.fn() };
  return { model, instance, create: vi.fn(() => instance), setModelLanguage: vi.fn() };
});
vi.mock('monaco-editor/esm/vs/editor/editor.api', () => ({ editor: monaco }));
vi.mock('monaco-editor/esm/vs/basic-languages/javascript/javascript.contribution', () => ({}));
vi.mock('monaco-editor/esm/vs/basic-languages/python/python.contribution', () => ({}));
vi.mock('monaco-editor/esm/vs/basic-languages/shell/shell.contribution', () => ({}));
vi.mock('@/store/modules/theme', () => ({ useThemeStore: () => ({ darkMode: true }) }));
vi.mock('@/locales', () => ({ $t: (key: string) => key }));
vi.mock('@/components/ai/clipboard', () => ({ copyPlainText: vi.fn(async () => true) }));

it('preserves long original input for copying and disposes the read-only model', async () => {
  const value = '  ' + 'x'.repeat(65536) + '\r\n中文\n';
  const box = { template: '<div><slot/></div>' };
  const view = mount(CodeViewer, {
    props: { value, language: 'node', label: 'script' },
    global: {
      stubs: {
        NSpace: box,
        NTag: box,
        NButton: { template: '<button><slot/></button>' },
        NCheckbox: {
          emits: ['update:checked'],
          template: '<input type="checkbox" @change="$emit(\'update:checked\', false)" />'
        }
      }
    }
  });
  expect(monaco.create).toHaveBeenCalledWith(
    expect.anything(),
    expect.objectContaining({
      value,
      readOnly: true,
      domReadOnly: true,
      theme: 'vs-dark',
      lineNumbers: 'on',
      language: 'javascript',
      wordWrap: 'on',
      stopRenderingLineAfter: -1
    })
  );
  await view.get('input').trigger('change');
  expect(monaco.instance.updateOptions).toHaveBeenCalledWith({ wordWrap: 'off' });
  await view.get('button').trigger('click');
  await flushPromises();
  expect(copyPlainText).toHaveBeenCalledWith(value);
  expect(view.text()).toContain('codeViewer.copied');
  await view.setProps({ value: 'stderr', language: 'plaintext' });
  expect(monaco.instance.setValue).toHaveBeenCalledWith('stderr');
  expect(monaco.setModelLanguage).toHaveBeenCalledWith(monaco.model, 'plaintext');
  view.unmount();
  expect(monaco.instance.dispose).toHaveBeenCalledOnce();
  expect(monaco.model.dispose).toHaveBeenCalledOnce();
});
