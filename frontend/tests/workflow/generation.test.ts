import { mount } from '@vue/test-utils';
import { NButton, NForm, NFormItem, NInput, NSwitch } from 'naive-ui';
import { describe, expect, it, vi } from 'vitest';
import AppSelect from '@/components/common/app-select.vue';
import type { GenerationModel } from '@/service/api/workflows';
import { matches } from '@/utils/workflow/graph';
import { generationInput } from '@/views/ai/workflow-editor/generation';
import SchemaValue from '@/views/ai/workflow-editor/schema-value.vue';
import TemplateInput from '@/views/ai/workflow-editor/template-input.vue';
import SchemaForm from '@/views/ai/workflow-editor/schema-form.vue';
import fixture from '../../../platform/tests/testdata/workflow/generation.json';

vi.mock('@/locales', () => ({ $t: (key: string) => key }));
vi.mock('@iconify/vue', () => ({ Icon: { render: () => null } }));

const models = fixture as unknown as GenerationModel[];
const base = { type: 'object', properties: { model_alias: { title: '模型' }, prompt: { type: 'string' } } };
const global = { components: { NButton, NForm, NFormItem, NInput, NSwitch } };
function image(args: Record<string, unknown>) {
  return generationInput('image', { arguments: args }, base, models);
}

describe('workflow generation catalog shared with the runtime', () => {
  it('shows tenant defaults and supported parameters, preserving a conflict across model switches', async () => {
    const value = { prompt: '纸船', n: 2, output_format: 'webp' };
    const schema = image(value);
    expect(schema.properties?.model_alias.enum).toEqual(['image-a', 'image-b', 'router']);
    expect(schema.properties?.n.enum).toEqual([1, 2, 3, 4]);
    expect(schema.properties?.watermark).toBeUndefined();
    const wrapper = mount(SchemaForm, { global, props: { schema, value } });
    const select = wrapper.findComponent(AppSelect);
    expect(select.props('options')?.[1].label).toContain('测试 image-b');
    select.vm.$emit('update:value', 1);
    const next = wrapper.emitted('change')?.[0][0] as Record<string, unknown>;
    expect(next).toEqual({ ...value, model_alias: 'image-b' });
    await wrapper.setProps({ schema: image(next), value: next });
    expect(wrapper.get('[data-field-key="n"]').text()).toContain('workflow.generationConflict');
    expect(wrapper.get('[data-field-key="output_format"]').text()).toContain('workflow.generationConflict');
    expect(wrapper.find('[data-field-key="watermark"]').exists()).toBe(true);
    await wrapper.setProps({ schema, value });
    expect(wrapper.text()).not.toContain('workflow.generationConflict');
    expect(wrapper.get('[data-field-key="n"]').getComponent(AppSelect).props('value')).toBe(1);
  });

  it('keeps common image controls visible and opens advanced settings for conflicts', async () => {
    const value = { prompt: '商品图\n\n  正面', n: 4, output_format: 'png' };
    const schema = image(value);
    const wrapper = mount(SchemaForm, { global, props: { schema, value } });
    const advanced = wrapper.get('details');
    expect(advanced.attributes('open')).toBeUndefined();
    expect(advanced.find('[data-field-key="output_format"]').exists()).toBe(true);
    expect(advanced.find('[data-field-key="n"]').exists()).toBe(false);
    const changed = { ...value, output_format: 'svg' };
    await wrapper.setProps({ value: changed, schema: image(changed) });
    expect(wrapper.get('details').attributes('open')).toBeDefined();
  });

  it('retains templates for string choices and pixel sizes without weakening number and boolean types', () => {
    const value = { prompt: '多行\n${$item/scene}', size: '${$item/width}x1024', output_format: '${$item/format}' };
    const schema = image(value);
    expect(matches(schema, value)).toBe(true);
    expect(schema.properties?.size.generation?.conflict).toBe(false);
    expect(schema.properties?.output_format.generation?.allowTemplate).toBe(true);
    expect(schema.properties?.output_format.generation?.conflict).toBe(false);
    expect(image({ n: '4' }).properties?.n.generation?.conflict).toBe(true);
    expect(image({ model_alias: 'image-b', watermark: 'false' }).properties?.watermark.generation?.conflict).toBe(true);
    expect(image({ model_alias: 'image-b', watermark: false }).properties?.watermark.generation?.conflict).toBe(false);
  });

  it('switches an image enum to template editing and clears the binding on return to choices', async () => {
    const spec = image({}).properties!.output_format;
    const wrapper = mount(SchemaValue, {
      props: { spec, value: 'png', templateOptions: [] },
      global: { ...global, stubs: { TemplateInput: true } }
    });
    expect(wrapper.findComponent(AppSelect).exists()).toBe(true);
    await wrapper.get('.generation-template').trigger('click');
    wrapper.getComponent(TemplateInput).vm.$emit('change', '${$input/format}');
    expect(wrapper.emitted('change')?.[0]).toEqual(['${$input/format}']);
    await wrapper.setProps({ value: '${$input/format}' });
    await wrapper.get('.generation-template').trigger('click');
    expect(wrapper.emitted('change')?.[1]).toEqual([undefined]);
    await wrapper.setProps({ value: undefined });
    expect(wrapper.findComponent(AppSelect).exists()).toBe(true);
  });

  it('projects discovery enums, preserves zero for validation and never falls back for a stale alias', () => {
    expect(image({ model_alias: 'router' }).properties?.size.enum).toEqual(['2K', '4K']);
    expect(image({ model_alias: 'router' }).properties?.background).toBeUndefined();
    expect(image({ n: 0 }).properties?.n.generation?.conflict).toBe(true);
    expect(image({ n: null }).properties?.n.generation?.conflict).toBe(true);
    expect(image({ model_alias: 'disabled' }).properties?.n).toBeUndefined();
    expect(image({ model_alias: '' }).properties?.model_alias.generation?.conflict).toBe(true);
    expect(generationInput('image', {}, base, []).properties?.model_alias.enum).toEqual([]);
  });

  it('preserves explicit false and distinguishes a cleared field from the model default', async () => {
    const value = { prompt: '纸船', model_alias: 'ark', generate_audio: false, watermark: false };
    const schema = generationInput('video', { arguments: value }, base, models);
    expect(schema.properties?.duration.enum).toContain(-1);
    expect(schema.properties?.duration.enum).not.toContain(0);
    expect(schema.properties?.resolution.enum).toEqual(['480p', '720p']);
    const wrapper = mount(SchemaForm, { global, props: { schema, value } });
    const audio = wrapper.get('[data-field-key="generate_audio"]').getComponent(AppSelect);
    expect(audio.props('value')).toBe(1);
    audio.vm.$emit('update:value', null);
    expect(wrapper.emitted('change')?.[0][0]).toEqual({ prompt: '纸船', model_alias: 'ark', watermark: false });
    const other = generationInput('video', { arguments: { ...value, model_alias: 'video-default' } }, base, models);
    expect(other.properties?.generate_audio.generation?.conflict).toBe(true);
    expect(other.properties?.watermark.generation?.conflict).toBe(false);
    expect(other.properties?.resolution.enum).toEqual(['720P', '1080P']);
  });

  it('excludes the text-only ratio when the bound images must include a first frame', () => {
    const config = { arguments: { model_alias: 'video-default' }, mapping: { references: '$input/frames' } };
    expect(generationInput('video', config, base, models).properties?.ratio).toBeUndefined();
    const retained = { ...config, arguments: { ...config.arguments, ratio: '16:9' } };
    expect(generationInput('video', retained, base, models).properties?.ratio.generation?.conflict).toBe(true);
  });

  it('binds a complete alias and advertises execution-time checks without resetting retained values', () => {
    const config = {
      arguments: { model_alias: 'video-default', duration: -1 },
      mapping: { model_alias: '$input/model' }
    };
    const fields = generationInput('video', config, base, models).properties!;
    expect(fields.model_alias.generation?.dynamic).toBe(true);
    expect(fields.generate_audio.enum).toEqual([true, false]);
    expect(fields.duration.generation?.conflict).toBe(false);
    expect(config.arguments.model_alias).toBe('video-default');
  });
});

it('checks video frame order, repeated sources and mode-specific ratios before publishing', () => {
  const first = { path: '$nodes/draw/media', role: 'first_frame' };
  const last = { path: '$nodes/draw/images/1', role: 'last_frame' };
  function video(references: unknown[], ratio?: string, model_alias = 'ark') {
    return generationInput('video', { arguments: { model_alias, references, ...(ratio && { ratio }) } }, base, models)
      .properties!;
  }
  expect(video([first, last]).ratio.enum).toEqual(['adaptive']);
  expect(video([first], '16:9').ratio.generation?.conflict).toBe(true);
  expect(video([last, first]).references.generation?.conflict).toBe(true);
  expect(video([last]).references.generation?.conflict).toBe(true);
  const ref = { path: '$nodes/draw/images', role: 'reference_image' };
  expect(video([ref], '16:9').references.generation?.conflict).toBe(false);
  for (const rows of [
    [ref, ref],
    [first, ref]
  ])
    expect(video(rows).references.generation?.conflict).toBe(true);
  expect(video([ref], undefined, 'video-default').references.generation?.conflict).toBe(true);
});
