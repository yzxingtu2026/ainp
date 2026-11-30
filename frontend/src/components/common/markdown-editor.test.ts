import { beforeEach, describe, expect, it, vi } from 'vitest';
import { flushPromises, mount } from '@vue/test-utils';
import MarkdownEditor from './markdown-editor.vue';

const crepeState = vi.hoisted(() => ({
  instances: [] as Array<{
    markdown: string;
    listener?: (_ctx: unknown, markdown: string) => void;
    readonly: boolean;
    destroy: ReturnType<typeof vi.fn>;
  }>
}));

vi.mock('@milkdown/kit/utils', () => ({
  replaceAll: (markdown: string) => (ctx: { markdown: string }) => {
    ctx.markdown = markdown;
  }
}));

vi.mock('@/store/modules/theme', () => ({
  useThemeStore: () => ({ darkMode: false })
}));

vi.mock('@milkdown/crepe', () => {
  class Crepe {
    state: (typeof crepeState.instances)[number];
    editor: { action: (action: (ctx: { markdown: string }) => void) => void };

    constructor(config: { defaultValue: string }) {
      this.state = { markdown: config.defaultValue, readonly: false, destroy: vi.fn().mockResolvedValue(undefined) };
      crepeState.instances.push(this.state);
      this.editor = { action: action => action(this.state) };
    }

    on(register: (listener: { markdownUpdated: (fn: (_ctx: unknown, markdown: string) => void) => void }) => void) {
      register({ markdownUpdated: fn => (this.state.listener = fn) });
      return this;
    }

    create() {
      return Promise.resolve();
    }

    destroy() {
      return (this.state.destroy as () => Promise<void>)();
    }

    getMarkdown() {
      return this.state.markdown;
    }

    setReadonly(value: boolean) {
      this.state.readonly = value;
      return this;
    }
  }

  return {
    Crepe,
    CrepeFeature: { ImageBlock: 'image-block', AI: 'ai', Placeholder: 'placeholder' }
  };
});

function mountEditor(props: Record<string, unknown> = {}) {
  return mount(MarkdownEditor, { props: { modelValue: '# Initial', ...props } });
}

describe('MarkdownEditor', () => {
  beforeEach(() => {
    crepeState.instances.length = 0;
  });

  it('mounts with the model value and emits editor changes', async () => {
    const wrapper = mountEditor();
    await flushPromises();
    const instance = crepeState.instances[0];
    expect(instance.markdown).toBe('# Initial');
    instance.listener?.({}, '# Changed');
    expect(wrapper.emitted('update:modelValue')).toEqual([['# Changed']]);
  });

  it('synchronizes external values without emitting a loop', async () => {
    const wrapper = mountEditor();
    await flushPromises();
    await wrapper.setProps({ modelValue: '# External' });
    expect(crepeState.instances[0].markdown).toBe('# External');
    expect(wrapper.emitted('update:modelValue')).toBeUndefined();
  });

  it('updates readonly state and destroys the editor', async () => {
    const wrapper = mountEditor({ disabled: true });
    await flushPromises();
    const instance = crepeState.instances[0];
    expect(instance.readonly).toBe(true);
    await wrapper.setProps({ disabled: false });
    expect(instance.readonly).toBe(false);
    wrapper.unmount();
    expect(instance.destroy).toHaveBeenCalledOnce();
  });

  it('rejects edits longer than maxlength', async () => {
    const wrapper = mountEditor({ modelValue: 'short', maxlength: 5 });
    await flushPromises();
    const instance = crepeState.instances[0];
    instance.markdown = 'too long';
    instance.listener?.({}, 'too long');
    expect(instance.markdown).toBe('short');
    expect(wrapper.emitted('update:modelValue')).toBeUndefined();
  });
});
