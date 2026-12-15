import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  isMediaAttachment,
  mediaNodeKind,
  mediaPreviewSource,
  mediaUrl,
  rowMedia
} from '../../src/utils/workflow/media';

test('extension whitelist covers images and videos on http(s) URLs only', () => {
  for (const ext of ['png', 'jpg', 'jpeg', 'gif', 'webp', 'bmp', 'svg'])
    assert.equal(mediaUrl(`https://cdn.example.com/a.${ext}`)?.kind, 'image', ext);
  for (const ext of ['mp4', 'webm', 'mov', 'm4v'])
    assert.equal(mediaUrl(`http://cdn.example.com/a.${ext}`)?.kind, 'video', ext);
  assert.equal(mediaUrl('https://cdn.example.com/a.PNG')?.kind, 'image');
  assert.equal(mediaUrl('https://cdn.example.com/a.mp4?sig=abc&x=1#t=2')?.kind, 'video');
  assert.equal(mediaUrl('https://cdn.example.com/a.exe'), null);
  assert.equal(mediaUrl('https://cdn.example.com/noext'), null);
  assert.equal(mediaUrl('ftp://cdn.example.com/a.png'), null);
  assert.equal(mediaUrl('data:image/png;base64,xx'), null);
  assert.equal(mediaUrl('/relative/a.png'), null);
  assert.equal(mediaUrl('https://'), null);
});

test('schema markers render media url fields without a whitelisted extension', () => {
  assert.equal(mediaNodeKind('image.generate'), 'image');
  assert.equal(mediaNodeKind('video.generate'), 'video');
  assert.equal(mediaNodeKind('script'), null);
  const presigned = 'https://oss.example.com/object?Expires=1&Signature=x';
  assert.deepEqual(rowMedia(presigned, 'url', 'image.generate'), {
    kind: 'image',
    url: presigned,
    contentType: 'image/*'
  });
  assert.equal(rowMedia(presigned, 'url', 'video.generate')?.kind, 'video');
  assert.equal(rowMedia(presigned, 'other', 'image.generate'), null);
  assert.equal(rowMedia(presigned, 'url', 'script'), null);
  assert.equal(rowMedia('https://cdn.example.com/a.png', 'cover')?.kind, 'image');
  assert.equal(rowMedia(42, 'url', 'image.generate'), null);
});

test('url adapter builds a viewer descriptor with the field title and whitelisted kind', () => {
  const media = rowMedia('https://cdn.example.com/a.mp4', 'clip');
  assert.ok(media && !isMediaAttachment(media));
  assert.deepEqual(mediaPreviewSource(media, '演示视频'), {
    url: 'https://cdn.example.com/a.mp4',
    name: '演示视频',
    contentType: 'video/mp4'
  });
});

test('end mappings and array items use MIME, preserve revisions and never preview a provider source', () => {
  const url = 'https://files.example.invalid/original';
  const parent = { mime_type: 'video/mp4', media_type: 'video' };
  assert.deepEqual(rowMedia(url, 'url', undefined, null, parent), { kind: 'video', url, contentType: 'video/mp4' });
  assert.equal(rowMedia(url, 'clip', undefined, { 'x-ainp-media': 'video' })?.kind, 'video');
  assert.equal(rowMedia(url + '.png', 'original_url', 'image.generate'), null);
  const item = { attachment_id: '11111111-2222-3333-4444-555555555555', revision: 'a'.repeat(64), mime: 'image/png' };
  assert.equal(rowMedia(url, 'url', undefined, null, item), null);
  assert.deepEqual(rowMedia(item.attachment_id, 'attachment_id', undefined, null, item), {
    kind: 'image',
    attachmentId: item.attachment_id,
    revision: item.revision,
    contentType: 'image/png'
  });
});
