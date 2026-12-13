import assert from 'node:assert/strict';
import { test } from 'node:test';
import { formatRelativeDayTime } from '../../src/utils/datetime';
import { describe, endOutputSchema } from '../../src/views/ai/workflow-editor/catalog';
import { isMediaAttachment, rowMedia } from '../../src/utils/workflow/media';
import type { Catalog } from '../../src/service/api/workflows';
import type { Graph } from '../../src/utils/workflow/graph';

const labels = { today: '今天', yesterday: 'Yesterday' };
const now = new Date('2026-12-13T12:00:00Z');

test('relative day time covers today, yesterday, older days and cross-year days', () => {
  assert.equal(formatRelativeDayTime('2026-12-13T08:37:00Z', labels, now), '今天 08:37');
  assert.equal(formatRelativeDayTime('2026-12-12T20:37:00Z', labels, now), 'Yesterday 20:37');
  assert.equal(formatRelativeDayTime('2026-12-11T20:37:00Z', labels, now), '12-11 20:37');
  assert.equal(formatRelativeDayTime('2025-12-11T20:37:00Z', labels, now), '2025-12-11 20:37');
  assert.equal(formatRelativeDayTime(null, labels, now), '-');
  assert.equal(formatRelativeDayTime('', labels, now), '-');
  assert.equal(formatRelativeDayTime('not-a-date', labels, now), '-');
});

const catalog: Catalog = {
  actions: [],
  node_types: [
    {
      id: 'image.generate',
      title: '生成图片',
      category: 'action',
      config_schema: {},
      output_schema: { type: 'object', properties: { attachment_id: { type: 'string', title: '生成附件标识' } } }
    },
    {
      id: 'video.generate',
      title: '生成视频',
      category: 'action',
      config_schema: {},
      output_schema: { type: 'object', properties: { attachment_id: { type: 'string', title: '生成附件标识' } } }
    },
    { id: 'end', title: '结束输出', category: 'control', config_schema: {}, output_schema: {} }
  ]
};

function graphWith(mapping?: Record<string, string>): Graph {
  return {
    schema_version: 1,
    nodes: [
      { id: 'img', type: 'image.generate', config: {}, position: { x: 0, y: 0 } },
      { id: 'clip', type: 'video.generate', config: {}, position: { x: 0, y: 0 } },
      { id: 'out', type: 'end', config: mapping ? { mapping } : {}, position: { x: 0, y: 0 } }
    ],
    edges: [
      { source: 'img', target: 'out' },
      { source: 'clip', target: 'out' }
    ]
  };
}

test('media node outputs mark attachment_id for thumbnail rendering', () => {
  const graph = graphWith();
  const image = describe(graph.nodes[0], catalog, graph).output;
  const video = describe(graph.nodes[1], catalog, graph).output;
  assert.equal(image?.properties?.attachment_id['x-ainp-media'], 'image');
  assert.equal(video?.properties?.attachment_id['x-ainp-media'], 'video');
});

test('end output schema derives mapped fields with titles and media markers', () => {
  const graph = graphWith({ cover: '$nodes/img/attachment_id', trailer: '$nodes/clip/attachment_id' });
  assert.deepEqual(endOutputSchema(graph, catalog), {
    type: 'object',
    properties: {
      cover: { type: 'string', title: 'cover', 'x-ainp-media': 'image' },
      trailer: { type: 'string', title: 'trailer', 'x-ainp-media': 'video' }
    }
  });
  const input = graphWith({ prompt: '$input/prompt' });
  assert.deepEqual(endOutputSchema(input, catalog), { type: 'object', properties: { prompt: { title: 'prompt' } } });
});

test('runs without a usable end mapping keep the plain value tree', () => {
  const noEnd: Graph = { schema_version: 1, nodes: [], edges: [] };
  assert.equal(endOutputSchema(noEnd, catalog), undefined);
  assert.equal(endOutputSchema(graphWith(), catalog), undefined);
  assert.equal(endOutputSchema(graphWith({}), catalog), undefined);
});

test('attachment ids become media only with a schema marker or the media node field', () => {
  const id = '11111111-2222-3333-4444-555555555555';
  assert.deepEqual(rowMedia(id, 'cover', undefined, { type: 'string', 'x-ainp-media': 'image' }), {
    kind: 'image',
    attachmentId: id,
    contentType: 'image/*'
  });
  assert.deepEqual(rowMedia(id, 'attachment_id', 'image.generate'), {
    kind: 'image',
    attachmentId: id,
    contentType: 'image/*'
  });
  assert.equal(rowMedia(id, 'attachment_id', 'video.generate')?.kind, 'video');
  assert.equal(rowMedia(id, 'cover'), null);
  assert.equal(rowMedia('not-a-uuid', 'cover', undefined, { 'x-ainp-media': 'image' }), null);
  assert.equal(rowMedia(42, 'cover', undefined, { 'x-ainp-media': 'image' }), null);
  const url = rowMedia('https://cdn.example.com/a.png', 'cover', undefined, { 'x-ainp-media': 'image' });
  assert.ok(url && !isMediaAttachment(url));
  assert.equal(url.url, 'https://cdn.example.com/a.png');
});
