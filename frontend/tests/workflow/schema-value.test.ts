import { mount } from '@vue/test-utils';
import type { VueWrapper } from '@vue/test-utils';
import { NButton, NForm, NFormItem, NInput, NInputNumber, NSwitch } from 'naive-ui';
import { describe, expect, it, vi } from 'vitest';
import SchemaValue from '@/views/ai/workflow-editor/schema-value.vue';
import type { Schema } from '@/utils/workflow/graph';

vi.mock('@/locales', () => ({ $t: (key: string) => key }));
vi.mock('@iconify/vue', () => ({ Icon: { render: () => null } }));
const global = { components: { NButton, NForm, NFormItem, NInput, NInputNumber, NSwitch } };

function editor(spec: Schema, value?: unknown) {
  return mount(SchemaValue, { global, props: { spec, value } });
}

async function sync(wrapper: VueWrapper) {
  const events = wrapper.emitted('change');
  if (events?.length) await wrapper.setProps({ value: events.at(-1)?.[0] });
}

function lastChange(wrapper: VueWrapper) {
  return wrapper.emitted('change')?.at(-1)?.[0];
}

function button(wrapper: VueWrapper, text: string) {
  const found = wrapper.findAll('button').find(item => item.text() === text);
  if (!found) throw new Error('button not found: ' + text);
  return found;
}

describe('structured object editing', () => {
  it('renders sub controls with titles and required flags, edits merge into the object', async () => {
    const wrapper = editor(
      {
        type: 'object',
        properties: { name: { type: 'string', title: '姓名' }, count: { type: 'integer' } },
        required: ['name']
      },
      { name: 'a', count: 1 }
    );
    expect(wrapper.text()).toContain('姓名');
    const items = wrapper.findAllComponents(NFormItem);
    expect(items.find(item => item.props('label') === '姓名')?.props('required')).toBe(true);
    await wrapper.findAll('.body input')[0].setValue('b');
    expect(lastChange(wrapper)).toEqual({ name: 'b', count: 1 });
  });
  it('marks required missing sub fields as errors', () => {
    const wrapper = editor({ type: 'object', properties: { name: { type: 'string' } }, required: ['name'] }, {});
    expect(wrapper.findAllComponents(NFormItem)[0].props('validationStatus')).toBe('error');
  });
  it('clearing an optional nested field removes the key instead of storing undefined', async () => {
    const wrapper = editor(
      { type: 'object', properties: { profile: { type: 'object', properties: { city: { type: 'string' } } } } },
      { profile: { city: 'x' } }
    );
    const nested = wrapper.findAllComponents(SchemaValue)[0];
    await button(nested, 'workflow.clearValue').trigger('click');
    expect(lastChange(wrapper)).toEqual({});
  });
  it('collapses nested levels by default and expands on toggle', async () => {
    const wrapper = editor(
      { type: 'object', properties: { inner: { type: 'object', properties: { x: { type: 'string' } } } } },
      { inner: { x: '1' } }
    );
    const nested = wrapper.findAllComponents(SchemaValue)[0];
    expect(nested.find('.body').attributes('style')).toContain('display: none');
    await nested.find('.toggle').trigger('click');
    expect(nested.find('.body').attributes('style') ?? '').not.toContain('display: none');
    await nested.findAll('input')[0].setValue('2');
    expect(lastChange(wrapper)).toEqual({ inner: { x: '2' } });
  });
});

describe('free object key/value editing', () => {
  it('renames keys, adds and removes rows', async () => {
    const wrapper = editor({ type: 'object' }, { a: '1' });
    await wrapper.find('.key input').setValue('b');
    expect(lastChange(wrapper)).toEqual({ b: '1' });
    await sync(wrapper);
    await button(wrapper, 'workflow.addField').trigger('click');
    await wrapper.findAll('.key input')[1].setValue('c');
    expect(lastChange(wrapper)).toEqual({ b: '1', c: '' });
    await wrapper.findAll('.grow input')[1].setValue('2');
    expect(lastChange(wrapper)).toEqual({ b: '1', c: '2' });
    await sync(wrapper);
    await wrapper.findAll('button[title="common.delete"]')[0].trigger('click');
    expect(lastChange(wrapper)).toEqual({ c: '2' });
  });
  it('rejects empty or duplicate keys without emitting', async () => {
    const wrapper = editor({ type: 'object' }, { a: '1', b: '2' });
    const before = wrapper.emitted('change')?.length ?? 0;
    await wrapper.findAll('.key input')[1].setValue('a');
    expect(wrapper.text()).toContain('workflow.duplicateKey');
    expect(wrapper.emitted('change') ?? []).toHaveLength(before);
    await wrapper.findAll('.key input')[1].setValue('');
    expect(wrapper.text()).toContain('workflow.duplicateKey');
    expect(wrapper.emitted('change') ?? []).toHaveLength(before);
  });
  it('edits nested free objects recursively', async () => {
    const wrapper = editor({ type: 'object' }, { outer: { inner: 'x' } });
    const nested = wrapper.findAllComponents(SchemaValue)[0];
    await nested.find('.toggle').trigger('click');
    await nested.find('.grow input').setValue('y');
    expect(lastChange(wrapper)).toEqual({ outer: { inner: 'y' } });
  });
});

describe('array editing', () => {
  it('adds, removes and reorders items', async () => {
    const wrapper = editor({ type: 'array', items: { type: 'string' } }, ['a', 'b']);
    expect(wrapper.findAll('.row')).toHaveLength(2);
    await button(wrapper, 'workflow.addItem').trigger('click');
    expect(lastChange(wrapper)).toEqual(['a', 'b', '']);
    await sync(wrapper);
    await wrapper.findAll('button[title="workflow.moveUp"]')[1].trigger('click');
    expect(lastChange(wrapper)).toEqual(['b', 'a', '']);
    await sync(wrapper);
    await wrapper.findAll('button[title="common.delete"]')[0].trigger('click');
    expect(lastChange(wrapper)).toEqual(['a', '']);
  });
  it('distinguishes unset from an empty array', async () => {
    const wrapper = editor({ type: 'array', items: { type: 'string' } });
    expect(wrapper.text()).toContain('workflow.unset');
    await button(wrapper, 'workflow.emptyArray').trigger('click');
    expect(lastChange(wrapper)).toEqual([]);
    await sync(wrapper);
    expect(wrapper.text()).toContain('workflow.noItems');
    const before = wrapper.emitted('change')?.length ?? 0;
    await button(wrapper, 'workflow.clearValue').trigger('click');
    expect(wrapper.emitted('change')).toHaveLength(before + 1);
    expect(lastChange(wrapper)).toBeUndefined();
    await sync(wrapper);
    await button(wrapper, 'workflow.addItem').trigger('click');
    expect(lastChange(wrapper)).toEqual(['']);
  });
  it('edits generic items without an items schema', async () => {
    const wrapper = editor({ type: 'array' }, ['a']);
    expect(wrapper.find('.kind-select').exists()).toBe(true);
    await wrapper.find('.grow input').setValue('b');
    expect(lastChange(wrapper)).toEqual(['b']);
  });
});

describe('JSON source mode', () => {
  const spec: Schema = { type: 'object', properties: { name: { type: 'string' } } };
  it('round-trips structured and JSON without losing values', async () => {
    const wrapper = editor(spec, { name: 'a' });
    await button(wrapper, 'workflow.jsonMode').trigger('click');
    const textarea = wrapper.find('textarea');
    expect(textarea.element.value).toContain('"name": "a"');
    await textarea.setValue('{"name":"b"}');
    expect(lastChange(wrapper)).toEqual({ name: 'b' });
    await sync(wrapper);
    await button(wrapper, 'workflow.structured').trigger('click');
    expect(wrapper.find('textarea').exists()).toBe(false);
    expect((wrapper.find('.body input').element as HTMLInputElement).value).toBe('b');
  });
  it('flags invalid JSON explicitly and never stores the raw text', async () => {
    const wrapper = editor(spec, { name: 'a' });
    await button(wrapper, 'workflow.jsonMode').trigger('click');
    const before = wrapper.emitted('change')?.length ?? 0;
    await wrapper.find('textarea').setValue('{"name":');
    expect(wrapper.text()).toContain('workflow.jsonInvalid');
    expect(wrapper.emitted('change') ?? []).toHaveLength(before);
    expect(wrapper.find('.mode-structured').attributes('disabled')).toBeDefined();
    await wrapper.find('textarea').setValue('{"name":"c"}');
    expect(lastChange(wrapper)).toEqual({ name: 'c' });
    await sync(wrapper);
    await button(wrapper, 'workflow.structured').trigger('click');
    expect((wrapper.find('.body input').element as HTMLInputElement).value).toBe('c');
  });
  it('keeps big integers exact through JSON parsing', async () => {
    const wrapper = editor({ type: 'object' });
    await button(wrapper, 'workflow.jsonMode').trigger('click');
    await wrapper.find('textarea').setValue('{"n":9007199254740993}');
    expect(lastChange(wrapper)).toEqual({ n: 9007199254740993n });
  });
  it('falls back to JSON mode for unsupported combinators', () => {
    const wrapper = editor({ type: 'object', oneOf: [{}] } as Schema, {});
    expect(wrapper.find('textarea').exists()).toBe(true);
    expect(wrapper.text()).toContain('workflow.schemaUnsupported');
    expect(wrapper.find('.mode-structured').attributes('disabled')).toBeDefined();
  });
  it('falls back to JSON mode when the combinator has no explicit type', () => {
    const wrapper = editor({ oneOf: [{ type: 'string' }, { type: 'number' }] } as Schema, 'x');
    expect(wrapper.find('textarea').exists()).toBe(true);
    expect(wrapper.text()).toContain('workflow.schemaUnsupported');
    expect(wrapper.find('.mode-structured').attributes('disabled')).toBeDefined();
  });
  it('shows mismatched stored values in JSON mode instead of hiding them behind an empty form', () => {
    const wrapper = editor({ type: 'object' }, 'legacy raw text');
    expect(wrapper.find('textarea').exists()).toBe(true);
    expect(wrapper.text()).toContain('workflow.typeMismatch');
    expect(wrapper.find('.mode-structured').attributes('disabled')).toBeDefined();
  });
});

it('reports invalid JSON drafts without submitting the last valid mock output', async () => {
  const wrapper = editor({ type: 'object', properties: { title: { type: 'string' } } }, { title: 'old' });
  try {
    await button(wrapper, 'workflow.jsonMode').trigger('click');
    await wrapper.get('textarea').setValue('{bad');
    expect(wrapper.emitted('valid')?.at(-1)).toEqual([false]);
    await wrapper.get('textarea').setValue('{"title":"new"}');
    await sync(wrapper);
    expect(wrapper.emitted('valid')?.at(-1)).toEqual([true]);
    expect(lastChange(wrapper)).toEqual({ title: 'new' });
  } finally {
    wrapper.unmount();
  }
});
