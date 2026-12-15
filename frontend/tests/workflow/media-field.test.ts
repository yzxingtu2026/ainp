import { flushPromises, mount } from '@vue/test-utils';
import { NButton } from 'naive-ui';
import { describe, expect, it, vi } from 'vitest';
import type { Catalog } from '@/service/api/workflows';
import { prepareAttachmentDownload } from '@/service/api';
import { fromCanvas, readJson, toCanvas, writeJson } from '@/utils/workflow/graph';
import type { Graph, Schema } from '@/utils/workflow/graph';
import { imageRef, validImageSource } from '@/utils/workflow/media-ref';
import { bindingIssue, pathSchema, validDraft } from '@/views/ai/workflow-editor/catalog';
import MediaField from '@/views/ai/workflow-editor/media-field.vue';
import example from '../../../platform/tests/testdata/workflow/media-v1.json';
import models from '../../../platform/tests/testdata/workflow/generation.json';

vi.mock('@/locales', () => ({ $t: (key: string) => key }));
vi.mock('@iconify/vue', () => ({ Icon: { render: () => null } }));
vi.mock('@/service/api', () => ({ prepareAttachmentDownload: vi.fn() }));
vi.mock('@/hooks/business/attachment', () => ({ useAttachmentGridThumbs: () => ({ urls: {} }) }));
vi.mock('@/hooks/business/attachment-thumb-poll', () => ({ useAttachmentThumbStatusPolling: vi.fn() }));
vi.mock('@/components/common/attachment-picker.vue', () => ({
  default: {
    name: 'AttachmentPicker',
    props: ['show', 'allowedExt', 'accept'],
    emits: ['confirm', 'update:show'],
    render: () => null
  }
}));
vi.mock('@/components/common/attachment-preview.vue', () => ({
  default: { name: 'AttachmentPreview', props: ['attachment'], render: () => null }
}));
const sample = example.nodes[1].config.arguments!.references[0];
const item = {
  id: sample.attachment_id,
  sha256: sample.revision,
  content_type: 'image/png',
  original_name: 'product.png',
  status: 'ready',
  size: 128
} as Api.Attachment.Item;
const spec: Schema = { type: 'array', generation: { bindList: true }, maximum: 4 };
const global = {
  components: { NButton },
  stubs: { NPopover: { template: '<div><slot /></div>' }, SourceCascade: true }
};
const catalog: Catalog = {
  actions: [],
  media_models: models as unknown as Catalog['media_models'],
  node_types: example.nodes.map(node => ({
    id: node.type,
    category: 'test',
    title: node.type,
    config_schema: {
      type: 'object',
      properties: node.type === 'image.generate' ? { arguments: { type: 'object' } } : undefined
    },
    output_schema: { type: 'object' }
  }))
};
describe('versioned workflow images', () => {
  it('shares v1 with Go, preserves mixed order and rejects known incompatible paths', () => {
    const graph = readJson(writeJson(example)) as Graph;
    const { nodes, edges } = toCanvas(graph);
    const roundTrip = fromCanvas(nodes, edges);
    expect(validDraft(roundTrip, catalog)).toBe(true);
    expect(roundTrip.nodes[1].config).toEqual(graph.nodes[1].config);
    expect(pathSchema(graph, catalog, '$input/photos/1/attachment_id')?.['x-ainp-media']).toBe('image');
    for (const path of ['$input/photos', '$input/photos/1', '$input/photos/1/attachment_id'])
      expect(bindingIssue(graph, catalog, 'draw', path, spec)).toBeUndefined();
    for (const path of ['$input/flag', '$input/photos/-1', '$nodes/draw/media', '$item'])
      expect(bindingIssue(graph, catalog, 'draw', path, spec)).toBeTruthy();
    const body = { ...graph, itemSchema: pathSchema(graph, catalog, '$input/photos/0') };
    expect(bindingIssue(body, catalog, 'draw', '$item', spec)).toBeUndefined();
    expect(bindingIssue(body, catalog, 'draw', '$index', spec)).toBe('workflow.bindingTypeMismatch');
    expect(
      bindingIssue({ ...body, itemSchema: { type: 'object', 'x-ainp-media': 'video' } }, catalog, 'draw', '$item', spec)
    ).toBe('workflow.bindingTypeMismatch');
    for (const patch of [
      { revision: '' },
      { mime: 'video/mp4' },
      { media_type: 'audio' },
      { url: 'https://invalid.example' },
      { base64: 'bytes' },
      { path: '$input/photos' }
    ]) {
      expect(validImageSource({ ...sample, ...patch }, false)).toBe(false);
    }
  });
  it('accepts only ready images and never writes the download response into the graph', async () => {
    vi.mocked(prepareAttachmentDownload).mockResolvedValue({
      data: { attachment: item, token: 'unused', download_url: '/temporary' }
    } as never);
    const wrapper = mount(MediaField, { global, props: { spec, value: undefined } });
    const picker = wrapper.getComponent({ name: 'AttachmentPicker' });
    expect(picker.props('show')).toBe(false);
    await wrapper.get('button').trigger('click');
    expect(picker.props('show')).toBe(true);
    expect(picker.props('allowedExt')).toContain('.png');
    expect(picker.props('accept')({ ...item, content_type: 'video/mp4' })).toBe(false);
    expect(imageRef({ ...item, status: 'pending' })).toBeUndefined();
    picker.vm.$emit('update:show', false);
    expect(wrapper.emitted('change')).toBeUndefined();
    await wrapper.get('button').trigger('click');
    picker.vm.$emit('confirm', [item]);
    expect(wrapper.emitted('change')?.[0][0]).toEqual([sample]);
    await wrapper.setProps({ value: [sample] });
    await flushPromises();
    expect(wrapper.get('.media-title').text()).toContain('product.png');
    await wrapper.get('.media-title').trigger('click');
    expect(wrapper.getComponent({ name: 'AttachmentPreview' }).props('attachment')).toEqual(item);
    await wrapper.setProps({ value: [{ ...sample, revision: '0'.repeat(64) }] });
    expect(wrapper.get('[role="alert"]').text()).toBe('workflow.mediaExpired');
    expect(wrapper.get('.media-title').attributes('disabled')).toBeDefined();
    wrapper.unmount();
  });
  it('orders variables, replaces and removes entries, and guards read-only state', async () => {
    const a = { path: '$nodes/draw/images/1' },
      b = { path: '$item' };
    const wrapper = mount(MediaField, {
      global,
      props: { spec, value: [a], options: [], display: path => ({ path, label: path, type: 'object' }) }
    });
    wrapper.getComponent({ name: 'SourceCascade' }).vm.$emit('select', b.path);
    expect(wrapper.emitted('change')?.[0][0]).toEqual([a, b]);
    await wrapper.setProps({ value: [a, b] });
    await wrapper.get('[title="workflow.moveDown"]').trigger('click');
    expect(wrapper.emitted('change')?.[1][0]).toEqual([b, a]);
    await wrapper.get('[title="workflow.mediaReplace"]').trigger('click');
    wrapper.getComponent({ name: 'AttachmentPicker' }).vm.$emit('confirm', [item]);
    expect(wrapper.emitted('change')?.[2][0]).toEqual([sample, b]);
    await wrapper.get('[title="common.delete"]').trigger('click');
    expect(wrapper.emitted('change')?.[3][0]).toEqual([b]);
    await wrapper.setProps({ disabled: true });
    expect(wrapper.findComponent({ name: 'AttachmentPicker' }).exists()).toBe(false);
    wrapper.getComponent({ name: 'SourceCascade' }).vm.$emit('select', a.path);
    expect(wrapper.emitted('change')).toHaveLength(4);
    wrapper.unmount();
  });
});

it('writes slot roles into the single references list for attachments and upstream bindings', async () => {
  const wrapper = mount(MediaField, {
    global: {
      ...global,
      stubs: { ...global.stubs, NPopover: { template: '<div><slot name="trigger"/><slot/></div>' } }
    },
    props: {
      spec: { ...spec, generation: { bindList: true, roles: ['first_frame', 'last_frame', 'reference_image'] } },
      value: undefined,
      options: []
    }
  });
  const first = wrapper.get('[data-role="first_frame"]');
  await first.findAll('button')[1].trigger('click');
  first.getComponent({ name: 'SourceCascade' }).vm.$emit('select', '$nodes/draw/media');
  const refs = [{ path: '$nodes/draw/media', role: 'first_frame' }];
  expect(wrapper.emitted('change')?.[0]).toEqual([refs]);
  await wrapper.setProps({ value: refs });
  expect(wrapper.find('[data-role="reference_image"]').exists()).toBe(false);
  await wrapper.get('[data-role="last_frame"] button').trigger('click');
  wrapper.getComponent({ name: 'AttachmentPicker' }).vm.$emit('confirm', [item]);
  expect(wrapper.emitted('change')?.[1]).toEqual([[...refs, { ...sample, role: 'last_frame' }]]);
  await wrapper.setProps({ value: undefined });
  await wrapper.get('[data-role="reference_image"] button').trigger('click');
  wrapper.getComponent({ name: 'AttachmentPicker' }).vm.$emit('confirm', [item, { ...item, id: 'second' }]);
  expect(wrapper.emitted('change')?.[2]).toEqual([
    [
      { ...sample, role: 'reference_image' },
      { ...sample, attachment_id: 'second', role: 'reference_image' }
    ]
  ]);
  wrapper.unmount();
});

it('mixes authorized documents with images and variables without retaining download data', async () => {
  const pdf = {
    ...item,
    id: '317462fb-440f-408b-a541-f97dd97d8281',
    content_type: 'application/pdf',
    original_name: 'manual.pdf',
    sha256: 'b'.repeat(64)
  };
  const doc = { attachment_id: pdf.id, revision: pdf.sha256, media_type: 'file', mime: 'application/pdf' };
  vi.mocked(prepareAttachmentDownload).mockImplementation(
    async id =>
      ({ data: { attachment: id === pdf.id ? pdf : item, download_url: '/temporary', token: 'private' } }) as never
  );
  const wrapper = mount(MediaField, {
    global,
    props: {
      value: undefined,
      options: [],
      spec: { type: 'array', maxItems: 4, generation: { bindList: true, agentImages: 2 } }
    }
  });
  const picker = wrapper.getComponent({ name: 'AttachmentPicker' });
  expect(picker.props('allowedExt')).toContain('.docx');
  expect(picker.props('accept')(pdf)).toBe(true);
  expect(picker.props('accept')({ ...pdf, content_type: 'application/zip' })).toBe(false);
  picker.vm.$emit('confirm', [item, pdf]);
  expect(wrapper.emitted('change')?.at(-1)).toEqual([[sample, doc]]);
  await wrapper.setProps({ value: [sample, doc] });
  await flushPromises();
  await wrapper.findAll('.media-title')[1].trigger('click');
  expect(wrapper.getComponent({ name: 'AttachmentPreview' }).props('attachment')).toEqual(pdf);
  wrapper.getComponent({ name: 'SourceCascade' }).vm.$emit('select', '$item');
  expect(wrapper.emitted('change')?.at(-1)).toEqual([[sample, doc, { path: '$item' }]]);
  await wrapper.get('[title="workflow.moveDown"]').trigger('click');
  expect(wrapper.emitted('change')?.at(-1)).toEqual([[doc, sample]]);
  await wrapper.setProps({ value: [{ ...doc, revision: 'c'.repeat(64) }] });
  await flushPromises();
  expect(wrapper.text()).toContain('workflow.mediaExpired');
  wrapper.unmount();
});
