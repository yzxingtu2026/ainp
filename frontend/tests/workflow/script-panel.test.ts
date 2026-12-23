import { mount } from '@vue/test-utils';
import { expect, it, vi } from 'vitest';
import ScriptPanel from '@/views/ai/workflow-editor/script-panel.vue';
import AppSelect from '@/components/common/app-select.vue';

vi.mock('monaco-editor/esm/vs/editor/editor.api', () => ({
  editor: {
    create: () => ({ onDidChangeModelContent: vi.fn(), getModel: vi.fn(), dispose: vi.fn(), updateOptions: vi.fn() })
  }
}));
vi.mock('monaco-editor/esm/vs/basic-languages/javascript/javascript.contribution', () => ({}));
vi.mock('monaco-editor/esm/vs/basic-languages/python/python.contribution', () => ({}));
vi.mock('@/locales', () => ({ $t: (key: string, args?: { count: number }) => key + (args?.count ?? '') }));
vi.mock('@/views/ai/workflow-editor/schema-form.vue', () => ({ default: { template: '<div/>' } }));
vi.mock('@/views/ai/workflow-editor/source-select.vue', () => ({ default: { template: '<div/>' } }));

it('offers unique online labels, counts exact matches and keeps custom labels even with no matching runner', async () => {
  const value = { language: 'python', source: 'print(1)', labels: ['cuda'] };
  const catalog = {
    actions: [],
    node_types: [],
    runners: [
      { name: 'a', labels: ['cuda'] },
      { name: 'b', labels: ['cuda', 'web'] },
      { name: 'c', labels: ['CUDA', 'web'] }
    ]
  };
  const labels = { title: 'Runner labels', type: 'array', maxItems: 32, items: { type: 'string', maxLength: 64 } };
  const box = { template: '<div><slot /></div>' };
  const view = mount(ScriptPanel, {
    props: { schema: { properties: { labels } }, value, catalog },
    global: {
      stubs: { NFormItem: box, NSpace: box, NAlert: box, NInput: true, NButton: true, NSelect: true }
    }
  });
  const select = view.getComponent(AppSelect);
  expect(select.props('options')).toEqual(['CUDA', 'cuda', 'web'].map(label => ({ label, value: label })));
  expect(select.vm.$attrs).toMatchObject({ tag: '', multiple: '', filterable: '' });
  expect(view.text()).toContain('workflow.runnerMatches2');
  await view.setProps({ value: { ...value, labels: ['cuda', 'web'] } });
  expect(view.text()).toContain('workflow.runnerMatches1');
  await view.setProps({ value: { ...value, runner_name: 'c' } });
  expect(view.text()).toContain('workflow.runnerNoMatch');
  select.vm.$emit('update:value', ['cuda', 'future', 'future']);
  expect(view.emitted('change')?.at(-1)).toEqual([{ ...value, runner_name: 'c', labels: ['cuda', 'future'] }]);
  await view.setProps({ value: { ...value, labels: ['future'] } });
  expect(view.text()).toContain('workflow.runnerNoMatch');
  select.vm.$emit('update:value', null);
  expect(view.emitted('change')?.at(-1)).toEqual([{ language: 'python', source: 'print(1)' }]);
  await view.setProps({ value: { ...value, labels: ['x'.repeat(65)] }, disabled: true });
  expect(view.text()).toContain('workflow.runnerLabelsInvalid');
  expect(select.vm.$attrs).toHaveProperty('disabled', true);
  view.unmount();
});
