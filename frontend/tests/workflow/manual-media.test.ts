import { flushPromises, mount } from '@vue/test-utils';
import { NButton, NForm, NFormItem, NInput, NInputNumber, NSwitch } from 'naive-ui';
import { describe, expect, it, vi } from 'vitest';
import { fromCanvas, matches, toCanvas } from '@/utils/workflow/graph';
import type { Graph, Schema } from '@/utils/workflow/graph';
import { manualInput, validManualInput } from '@/utils/workflow/manual-input';
import { mediaRef, validMediaValue } from '@/utils/workflow/media-ref';
import { bindingLabel, pickerTree } from '@/views/ai/workflow-editor/labels';
import {
  bindingIssue,
  describe as describeNode,
  endOutputSchema,
  pathSchema,
  scopedBody,
  validDraft
} from '@/views/ai/workflow-editor/catalog';
import type { Catalog, GenerationModel } from '@/service/api/workflows';
import storyboardSample from '../../../platform/tests/testdata/workflow/storyboard-v1.json';
import productGraph from '../../../platform/tests/testdata/workflow/product/graph.json';
import productInput from '../../../platform/tests/testdata/workflow/product/shots.json';
import generationModels from '../../../platform/tests/testdata/workflow/generation.json';
import { prepareAttachmentDownload } from '@/service/api';
import RunInput from '@/views/ai/workflow-editor/run-input.vue';
import { catalog as iterationCatalog } from './iteration-fixture';
import MediaField from '@/views/ai/workflow-editor/media-field.vue';
import ManualPanel from '@/views/ai/workflow-editor/manual-trigger-panel.vue';

vi.mock('@/locales', () => ({ $t: (key: string) => key }));
vi.mock('@iconify/vue', () => ({ Icon: { render: () => null } }));
vi.mock('@/service/api', () => ({ prepareAttachmentDownload: vi.fn() }));
vi.mock('@/hooks/business/attachment', () => ({ useAttachmentGridThumbs: () => ({ urls: {} }) }));
vi.mock('@/hooks/business/attachment-thumb-poll', () => ({ useAttachmentThumbStatusPolling: vi.fn() }));
vi.mock('@/components/common/attachment-picker.vue', () => ({
  default: {
    name: 'AttachmentPicker',
    props: ['show', 'allowedExt', 'allowedMime', 'accept'],
    emits: ['confirm', 'update:show'],
    render: () => null
  }
}));
vi.mock('@/components/common/attachment-preview.vue', () => ({
  default: { name: 'AttachmentPreview', props: ['attachment'], render: () => null }
}));

const id = '10a2cc9d-e194-40ad-95e3-82d018d3e615';
const revision = '1'.repeat(64);
const ref = (kind: string, mime?: string) => ({
  attachment_id: id,
  revision,
  media_type: kind,
  ...(mime ? { mime } : {})
});
const catalog = { actions: [], node_types: [] };
const storyboard: Schema = {
  type: 'object',
  required: ['product', 'shots'],
  properties: {
    product: { type: 'object', title: '商品图', 'x-ainp-media': 'image' },
    shots: {
      type: 'array',
      title: '分镜',
      minItems: 1,
      maxItems: 8,
      items: {
        type: 'object',
        title: '分镜',
        required: ['scene', 'duration'],
        properties: {
          scene: { type: 'string', title: '画面' },
          camera: { type: 'string', title: '运镜' },
          duration: { type: 'number', title: '时长' },
          photo: { type: 'object', title: '图片', 'x-ainp-media': 'image' }
        }
      }
    }
  }
};
const graph: Graph = {
  schema_version: 1,
  edges: [],
  nodes: [{ id: 'start', type: 'trigger.manual', position: { x: 0, y: 0 }, config: { input_schema: storyboard } }]
};

describe('manual media kinds and constraints', () => {
  it('accepts image/video/audio/file single and list fields with count and size limits', () => {
    for (const kind of ['image', 'video', 'audio', 'file']) {
      expect(
        validManualInput({ type: 'object', properties: { f: { type: 'object', title: '素材', 'x-ainp-media': kind } } })
      ).toBe(true);
      expect(
        validManualInput({
          type: 'object',
          properties: {
            f: {
              type: 'array',
              title: '素材',
              'x-ainp-media': kind,
              minItems: 1,
              maxItems: 3,
              'x-ainp-max-bytes': 1024
            }
          }
        })
      ).toBe(true);
    }
    expect(validManualInput(storyboard)).toBe(true);
  });
  it('rejects invalid media declarations', () => {
    for (const bad of [
      { type: 'object', properties: { f: { type: 'object', title: '素材', 'x-ainp-media': 'model' } } },
      { type: 'object', properties: { f: { type: 'string', title: '素材', 'x-ainp-media': 'image' } } },
      { type: 'object', properties: { f: { type: 'object', title: '素材', 'x-ainp-media': 'image', default: {} } } },
      {
        type: 'object',
        properties: { f: { type: 'array', title: '素材', 'x-ainp-media': 'image', minItems: 3, maxItems: 1 } }
      },
      { type: 'object', properties: { f: { type: 'object', title: '素材', 'x-ainp-media': 'image', maxItems: 3 } } },
      { type: 'object', properties: { f: { type: 'string', title: '名', 'x-ainp-max-bytes': 10 } } }
    ]) {
      expect(validManualInput(bad)).toBe(false);
    }
  });
  it('matches pinned references and count limits consistently with the backend', () => {
    const image: Schema = { type: 'object', 'x-ainp-media': 'image' };
    expect(matches(image, ref('image', 'image/png'))).toBe(true);
    expect(matches(image, ref('video', 'video/mp4'))).toBe(false);
    expect(matches(image, { ...ref('image'), revision: 'short' })).toBe(false);
    expect(matches(image, { ...ref('image'), mime: 'video/mp4' })).toBe(false);
    const list: Schema = { type: 'array', 'x-ainp-media': 'image', minItems: 1, maxItems: 2 };
    expect(matches(list, [ref('image')])).toBe(true);
    expect(matches(list, [])).toBe(false);
    expect(matches(list, [ref('image'), ref('image'), ref('image')])).toBe(false);
    expect(validMediaValue([ref('audio', 'audio/mpeg')], 'audio', true)).toBe(true);
    expect(validMediaValue(ref('file', 'application/pdf'), 'file', false)).toBe(true);
  });
});

describe('storyboard projection and binding', () => {
  it('projects media sub-fields and keeps them selectable in the variable tree', () => {
    const projected = manualInput(graph)!;
    const shots = projected.properties!.shots;
    expect(shots.items!.properties!.photo['x-ainp-media']).toBe('image');
    expect(shots.items!.properties!.duration.type).toBe('number');
    expect(describeNode(graph.nodes[0], catalog).output!.properties!.product['x-ainp-media']).toBe('image');
    expect(pathSchema(graph, catalog, '$input/shots/0/photo')?.['x-ainp-media']).toBe('image');
    expect(pathSchema(graph, catalog, '$input/shots/0/duration')?.type).toBe('number');
    expect(bindingLabel(graph, catalog, '$input/shots/0/photo')).toContain('图片');
    const labels = pickerTree(graph, catalog, 'end')[0].children?.map(field => field.label);
    expect(labels).toContain('商品图');
    expect(labels).toContain('分镜');
  });
  it('binds a shared product image and per-shot photo into iteration references', () => {
    const item = pathSchema(graph, catalog, '$input/shots/0')!;
    const body = { ...graph, itemSchema: item };
    expect(pathSchema(body, catalog, '$item/photo')?.['x-ainp-media']).toBe('image');
    expect(pathSchema(body, catalog, '$item/duration')?.type).toBe('number');
    expect(pathSchema(body, catalog, '$item/scene')?.type).toBe('string');
  });
});

describe('manual panel media editing', () => {
  const global = { components: { NButton, NForm, NFormItem, NInput, NInputNumber, NSwitch } };
  it('switches a field to a video list and edits count limits', async () => {
    const panel = mount(ManualPanel, {
      global,
      props: { value: { input_schema: { type: 'object', properties: { f: { type: 'string', title: '字段' } } } } }
    });
    const select = panel.getComponent({ name: 'AppSelect' });
    select.vm.$emit('update:value', 'videos');
    const next = panel.emitted('change')!.at(-1)![0] as { input_schema: Schema };
    expect(next.input_schema.properties!.f).toMatchObject({ type: 'array', 'x-ainp-media': 'video' });
    expect(validManualInput(next.input_schema)).toBe(true);
  });
});

describe('media field for non-image kinds', () => {
  const global = {
    components: { NButton },
    stubs: { NPopover: { template: '<div><slot /></div>' }, SourceCascade: true }
  };
  const audio = {
    id,
    sha256: revision,
    content_type: 'audio/mpeg',
    original_name: 'voice.mp3',
    status: 'ready',
    size: 128
  } as Api.Attachment.Item;
  it('accepts only ready audio of the declared kind', async () => {
    const spec: Schema = { type: 'object', 'x-ainp-media': 'audio', title: '配音' };
    const wrapper = mount(MediaField, { global, props: { spec, value: undefined } });
    const picker = wrapper.getComponent({ name: 'AttachmentPicker' });
    expect(picker.props('allowedMime')).toContain('audio/mpeg');
    expect(picker.props('accept')({ ...audio, content_type: 'image/png' })).toBe(false);
    expect(picker.props('accept')(audio)).toBe(true);
    expect(mediaRef(audio, 'audio')).toEqual(ref('audio', 'audio/mpeg'));
    await wrapper.get('button').trigger('click');
    picker.vm.$emit('confirm', [audio]);
    expect(wrapper.emitted('change')?.[0][0]).toEqual(ref('audio', 'audio/mpeg'));
    wrapper.unmount();
  });
});

describe('storyboard sample editor bindings', () => {
  const sample = storyboardSample as unknown as Graph;
  const sampleCatalog: Catalog = {
    actions: [],
    media_models: [],
    node_types: sample.nodes.map(node => ({
      id: node.type,
      category: 'test',
      title: node.type,
      config_schema: { type: 'object' },
      output_schema: { type: 'object' }
    }))
  } as unknown as Catalog;
  it('resolves the shared product in the main graph and the shot photo inside the loop', () => {
    expect(bindingIssue(sample, sampleCatalog, 'cover', '$input/product')).toBeUndefined();
    expect(bindingIssue(sample, sampleCatalog, 'loop', '$input/shots')).toBeUndefined();
    const items = pathSchema(sample, sampleCatalog, '$input/shots')?.items;
    const body = { ...(sample.nodes.find(node => node.id === 'loop')!.config.graph as Graph), itemSchema: items };
    expect(bindingIssue(body, sampleCatalog, 'draw', '$item/photo')).toBeUndefined();
    expect(bindingIssue(body, sampleCatalog, 'draw', '$item/scene')).toBeUndefined();
    expect(pathSchema(body, sampleCatalog, '$item/duration')?.type).toBe('number');
  });
});

describe('product storyboard handoff', () => {
  const storyGraph = productGraph as unknown as Graph;
  const models: Catalog = {
    ...iterationCatalog,
    media_models: generationModels as unknown as GenerationModel[],
    node_types: [
      ...iterationCatalog.node_types,
      ...(['image', 'video'] as const).map(kind => ({
        id: `${kind}.generate`,
        title: kind,
        category: 'test',
        config_schema: { type: 'object', properties: { arguments: { type: 'object' } } },
        output_schema: {
          type: 'object',
          properties: {
            media: { type: 'object', 'x-ainp-media': kind, properties: { attachment_id: { type: 'string' } } },
            duration: { type: 'number' }
          }
        }
      }))
    ]
  };

  it('preserves the graph, loop scope and video list through a canvas round trip', () => {
    const canvas = toCanvas(storyGraph);
    const reopened = fromCanvas(canvas.nodes, canvas.edges);
    expect(validDraft(reopened, models)).toBe(true);
    const loop = reopened.nodes.find(node => node.id === 'loop')!;
    const body = scopedBody(reopened, loop, models);
    expect(body.nodes.map(node => node.config)).toEqual(
      scopedBody(storyGraph, storyGraph.nodes[1], models).nodes.map(node => node.config)
    );
    expect(bindingIssue(body, models, 'draw', '$input/shots/0/photos')).toBeTruthy();
    expect(pathSchema(body, models, '$item/photos')?.items?.['x-ainp-media']).toBe('image');
    expect(endOutputSchema(reopened, models)?.properties?.clips.items?.['x-ainp-media']).toBe('video');
  });

  it('allows an unfinished image size in a saved iteration but blocks execution and publishing', () => {
    const draft = structuredClone(storyGraph);
    const loop = draft.nodes.find(node => node.id === 'loop')!;
    const draw = (loop.config.graph as Graph).nodes.find(node => node.id === 'draw')!;
    const args = draw.config.arguments as Record<string, unknown>;
    args.size = '1200x';
    expect(validDraft(draft, models, true)).toBe(true);
    expect(validDraft(draft, models)).toBe(false);
    args.size = '1200x1600';
    expect(validDraft(draft, models)).toBe(true);
  });

  it('pastes the shot list and pins the same product in all three pickers with a second detail image', async () => {
    const product = {
      id,
      sha256: revision,
      content_type: 'image/png',
      original_name: 'product.png',
      status: 'ready',
      size: 100
    };
    const detail = {
      ...product,
      id: '20a2cc9d-e194-40ad-95e3-82d018d3e615',
      sha256: '2'.repeat(64),
      original_name: 'detail.png'
    };
    vi.mocked(prepareAttachmentDownload).mockImplementation(
      async key =>
        ({
          data: { attachment: key === id ? product : detail },
          error: null
        }) as unknown as Awaited<ReturnType<typeof prepareAttachmentDownload>>
    );
    const view = mount(RunInput, {
      global: {
        components: { NButton, NForm, NFormItem, NInput, NInputNumber, NSwitch },
        stubs: { NPopover: { template: '<div><slot /></div>' }, SourceCascade: true }
      },
      props: { catalog: models, contract: manualInput(storyGraph), value: { input: {} } }
    });
    const last = () => view.emitted('change')!.at(-1)![0] as { input: typeof productInput };
    await view.get('.mode-json').trigger('click');
    await view.get('textarea').setValue(JSON.stringify(productInput));
    await view.setProps({ value: last() });
    await view.get('.mode-structured').trigger('click');
    await flushPromises();
    expect(view.emitted('valid')?.at(-1)).toEqual([false]);
    const pickers = view.findAllComponents({ name: 'AttachmentPicker' });
    expect(pickers).toHaveLength(3);
    for (const [index, picker] of pickers.entries()) {
      picker.vm.$emit('confirm', index === 1 ? [product, detail] : [product]);
      await view.setProps({ value: last() });
      await flushPromises();
    }
    expect(view.emitted('valid')?.at(-1)).toEqual([true]);
    expect(last().input.shots).toEqual(
      productInput.shots.map((shot, index) => ({
        ...shot,
        photos: [
          ref('image', 'image/png'),
          ...(index === 1 ? [{ ...ref('image', 'image/png'), attachment_id: detail.id, revision: detail.sha256 }] : [])
        ]
      }))
    );
    view.unmount();
  });
});
