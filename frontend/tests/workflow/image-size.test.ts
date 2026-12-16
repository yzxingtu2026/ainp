import { mount } from '@vue/test-utils';
import { NInput } from 'naive-ui';
import { describe, expect, it, vi } from 'vitest';
import AppSelect from '@/components/common/app-select.vue';
import type { Catalog, GenerationModel, NodeRun } from '@/service/api/workflows';
import { history } from '@/utils/workflow/graph';
import type { Graph } from '@/utils/workflow/graph';
import { generationInput } from '@/views/ai/workflow-editor/generation';
import { dimensions, newImageArguments, sizeIssue } from '@/views/ai/workflow-editor/image-size';
import ImageSizeField from '@/views/ai/workflow-editor/image-size-field.vue';
import { mediaFailures } from '@/views/ai/workflow-editor/media-failure';
import MediaFailure from '@/views/ai/workflow-editor/media-failure.vue';
import fixture from '../../../platform/tests/testdata/workflow/generation.json';

vi.mock('@/locales', () => ({
  $t: (key: string, args?: Record<string, unknown>) => [key, ...Object.values(args ?? {})].join(' ')
}));
const models = fixture as unknown as GenerationModel[];
const sizing = models.find(model => model.alias === 'image-a')!.parameters.size.sizing!;
const choices = [sizing];
const ratios = ['16:9', '9:16', '1:1', '4:3', '3:4'];
const tiers = ['1K', '1.5K', '2K'];
const sizes = [
  '1536x864',
  '2048x1152',
  '2560x1440',
  '864x1536',
  '1152x2048',
  '1440x2560',
  '1024x1024',
  '1536x1536',
  '2048x2048',
  '1280x960',
  '1792x1344',
  '2304x1728',
  '960x1280',
  '1344x1792',
  '1728x2304'
];
function field(value?: string) {
  return mount(ImageSizeField, { props: { value, choices } });
}

describe('image generation size controls', () => {
  it('creates only supported defaults and never fills a missing legacy value', () => {
    expect(newImageArguments(models)).toEqual({ size: '1024x1024' });
    expect(newImageArguments([{ ...models.find(m => m.alias === 'router')!, default: true }])).toEqual({
      aspect_ratio: '1:1'
    });
    const empty = field();
    expect(empty.emitted('change')).toBeUndefined();
    expect(empty.getComponent(AppSelect).props('value')).toBeNull();
    expect(field('1024*1024').getComponent(AppSelect).props('value')).toBe('1:1');
  });

  it('links every ratio and tier, round trips the exact payload and derives selection on reopen', async () => {
    const wrapper = field('1024x1024');
    const select = wrapper.getComponent(AppSelect);
    expect(select.props('options')?.map(row => row.value)).toEqual([...ratios, 'custom']);
    for (const [i, ratio] of ratios.entries()) {
      select.vm.$emit('update:value', ratio);
      await wrapper.setProps({ value: wrapper.emitted('change')!.at(-1)![0] as string });
      for (const [j, tier] of tiers.entries()) {
        const button = wrapper.findAll('.tiers button')[j];
        expect(button.text()).toBe(tier);
        await button.trigger('click');
        const value = wrapper.emitted('change')!.at(-1)![0];
        expect(value).toBe(sizes[i * 3 + j]);
        const args = JSON.parse(JSON.stringify({ size: value }));
        const reopened = field(args.size);
        expect(reopened.getComponent(AppSelect).props('value')).toBe(ratio);
        expect(reopened.get('[aria-pressed=true]').text()).toBe(tier);
        expect(reopened.text()).toContain(args.size.replace('x', ' × '));
        expect(generationInput('image', { arguments: args }, {}, models).properties?.size.generation?.conflict).toBe(
          false
        );
        reopened.unmount();
        await wrapper.setProps({ value: args.size });
      }
    }
  });

  it('edits two dimensions without a tier, applies a recommendation explicitly and restores history', async () => {
    const wrapper = field('1024x1024');
    wrapper.getComponent(AppSelect).vm.$emit('update:value', 'custom');
    await wrapper.vm.$nextTick();
    expect(wrapper.find('.tiers').exists()).toBe(false);
    expect(wrapper.emitted('change')).toBeUndefined();
    for (const [i, value] of ['1200', '1600'].entries()) {
      wrapper.findAllComponents(NInput)[i].vm.$emit('update:value', value);
      await wrapper.setProps({ value: wrapper.emitted('change')!.at(-1)![0] as string });
    }
    expect(wrapper.props('value')).toBe('1200x1600');
    expect(wrapper.text()).toContain('3:4 · workflow.imagePixelCount 192');
    const stack = history('1200x1600');
    await wrapper.get('.recommend').trigger('click');
    stack.record(wrapper.emitted('change')!.at(-1)![0] as string);
    await wrapper.setProps({ value: stack.undo() });
    expect(wrapper.text()).toContain('1200 × 1600');
    await wrapper.setProps({ value: stack.redo() });
    expect(wrapper.getComponent(AppSelect).props('value')).toBe('3:4');
    expect(wrapper.text()).toContain('960 × 1280');
  });

  it('bounds exact arithmetic, rejects incomplete or incompatible sizes and preserves template and mapping precedence', () => {
    const limits = { min_pixels: 921600, max_pixels: 8294400, max_aspect: 16 };
    for (const v of ['x', '0x1', '1.1x2', '-1x3', '900x900', '4000x240', '2881x2880', '9'.repeat(32) + 'x1'])
      expect(sizeIssue(v, limits)).toBeTruthy();
    for (const v of ['1280x720', '3840x240', '2880x2880']) expect(sizeIssue(v, limits)).toBeNull();
    expect(sizeIssue('1201x800', { step: 16 })).toBe('workflow.imageStepLimit');
    expect(dimensions('100000000000000000x11')?.pixels).toBe(1100000000000000000n);
    const args = { size: '1200x1600', model_alias: 'router' };
    expect(generationInput('image', { arguments: args }, {}, models).properties?.size.generation?.conflict).toBe(true);
    for (const config of [
      { arguments: args, mapping: { size: '$item/size' } },
      { arguments: { size: '${$item/width}x1600' } },
      { arguments: args, mapping: { model_alias: '$input/model' } }
    ]) {
      const before = JSON.stringify(config);
      expect(generationInput('image', config, {}, models).properties?.size.generation?.conflict).toBe(false);
      expect(JSON.stringify(config)).toBe(before);
    }
    const native = mount(ImageSizeField, {
      props: { value: '2K', choices: [{ custom: false, limits: {}, native: ['2K', '4K'] }] }
    });
    expect(native.findComponent(AppSelect).exists()).toBe(false);
    expect(native.text()).not.toContain('px');
    expect(native.findAll('button').map(b => b.text())).toEqual(['2K', '4K']);
  });
});

it('uses the historical loop name, one-based round and actual child, hiding raw errors and stale targets', async () => {
  const failure = {
    category: 'invalid_request',
    stage: 'provider',
    http_status: 400,
    model: 'alias',
    reason: 'Request rejected',
    suggestion: 'Check input',
    provider_request_id: 'req-1234'
  };
  const parent = { id: 'p', node_id: 'loop', status: 'failed', input_json: { input_length: 3 } } as NodeRun;
  const child = {
    id: 'r',
    node_id: 'draw',
    parent_run_id: 'p',
    item_index: 0,
    status: 'failed',
    media_failure: failure,
    error: 'SECRET_MARKER'
  } as NodeRun;
  const graph: Graph = {
    schema_version: 1,
    nodes: [
      {
        id: 'loop',
        name: 'Shots',
        position: { x: 0, y: 0 },
        type: 'iteration',
        config: { graph: { nodes: [{ id: 'draw', name: 'Draw', type: 'image.generate', config: {} }], edges: [] } }
      }
    ],
    edges: []
  };
  const catalog = { node_types: [], actions: [] } as Catalog;
  const errors = mediaFailures([parent, child], graph, catalog);
  expect(errors).toHaveLength(1);
  const wrapper = mount(MediaFailure, { props: errors[0] });
  expect(wrapper.text()).toContain('Shots · workflow.mediaRound 1/3 · Draw');
  expect(wrapper.text()).toContain('alias');
  expect(wrapper.text()).not.toContain('SECRET_MARKER');
  expect(wrapper.get('details').text()).toContain('HTTP 400');
  await wrapper.get('button').trigger('click');
  expect(wrapper.emitted('locate')?.[0]).toEqual(['@body/loop/draw']);
  expect(mediaFailures([parent, child], undefined, catalog)[0].target).toBeUndefined();
  const legacy = mount(MediaFailure, { props: { record: { ...child, media_failure: undefined } } });
  expect(legacy.text()).toContain('workflow.mediaUnknown');
  expect(legacy.text()).not.toContain('SECRET_MARKER');
});
