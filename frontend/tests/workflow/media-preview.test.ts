import { flushPromises, mount } from '@vue/test-utils';
import { afterEach, describe, expect, it, vi } from 'vitest';
import SnapshotTree from '@/views/ai/workflow-editor/snapshot-tree.vue';
import AttachmentPreview from '@/components/common/attachment-preview.vue';
import type { Schema } from '@/utils/workflow/graph';

const { resolveMedia, copyPlainText } = vi.hoisted(() => ({
  resolveMedia: vi.fn(),
  copyPlainText: vi.fn(async () => true)
}));
vi.mock('@/service/api/workflows', () => ({ workflows: { resolveMedia } }));
vi.mock('@/components/ai/clipboard', () => ({ copyPlainText }));
vi.mock('@/hooks/business/auth', () => ({ useAuth: () => ({ hasAuth: () => true }) }));
vi.mock('@iconify/vue', () => ({ Icon: { render: () => null } }));
vi.mock('@/locales', () => ({ $t: (key: string) => key }));
vi.mock('@/service/api', () => ({
  fetchAttachment: vi.fn(async () => ({ data: null })),
  prepareAttachmentDownload: vi.fn()
}));
vi.mock('@/service/request', () => ({
  getRequestErrorMessage: (_error: unknown, fallback: string) => fallback,
  getStandaloneErrorMessage: (error: unknown, fallback: string) =>
    error instanceof Error && error.message ? error.message : fallback
}));
const treeGlobal = { stubs: {} };
const schema: Schema = {
  type: 'object',
  properties: { cover: { type: 'string', title: '封面' }, clip: { type: 'string', title: '演示视频' } }
};

describe('snapshot media thumbnails', () => {
  it('resolves a fresh original on each explicit copy without putting links into history or markup', async () => {
    const value = {
      attachment_id: '11111111-2222-3333-4444-555555555555',
      revision: 'a'.repeat(64),
      mime_type: 'image/png'
    };
    const wrapper = mount(SnapshotTree, { props: { value }, global: treeGlobal });
    expect(resolveMedia).not.toHaveBeenCalled();
    const button = wrapper.get('[aria-label="workflow.resultPanel.copyOriginal"]');
    for (const marker of ['first', 'second']) {
      const url = `https://files.example.invalid/original?token=${marker}`;
      resolveMedia.mockResolvedValueOnce({ data: { url, url_expires_at: '2027-01-01T00:00:00Z' } });
      await button.trigger('click');
      await flushPromises();
      expect(resolveMedia).toHaveBeenLastCalledWith(value.attachment_id, value.revision);
      expect(copyPlainText).toHaveBeenLastCalledWith(url);
      expect(wrapper.html()).not.toContain(marker);
      expect(value).not.toHaveProperty('url');
    }
    resolveMedia.mockResolvedValueOnce({ error: true });
    await button.trigger('click');
    await flushPromises();
    expect(copyPlainText).toHaveBeenCalledTimes(2);
    wrapper.unmount();
  });

  it('renders a lazy image thumbnail and opens the viewer descriptor with the field title', async () => {
    const wrapper = mount(SnapshotTree, {
      props: { value: { cover: 'https://cdn.example.com/a.png?sig=1' }, schema },
      global: treeGlobal
    });
    const thumb = wrapper.get('.tree-thumb.image img');
    expect(thumb.attributes('loading')).toBe('lazy');
    expect(thumb.attributes('src')).toBe('https://cdn.example.com/a.png?sig=1');
    await wrapper.get('.tree-thumb').trigger('click');
    expect(wrapper.emitted('preview')?.[0]).toEqual([
      { url: 'https://cdn.example.com/a.png?sig=1', name: '封面', contentType: 'image/png' }
    ]);
    await wrapper.get('.tree-copy').trigger('click');
    expect(wrapper.emitted('copy')?.[0]).toEqual(['/cover']);
  });

  it('falls back to a plain link when the thumbnail fails to load', async () => {
    const wrapper = mount(SnapshotTree, {
      props: { value: { cover: 'https://cdn.example.com/expired.png' }, schema },
      global: treeGlobal
    });
    await wrapper.get('.tree-thumb img').trigger('error');
    expect(wrapper.find('.tree-thumb').exists()).toBe(false);
    const link = wrapper.get('a.tree-media-link');
    expect(link.attributes('href')).toBe('https://cdn.example.com/expired.png');
    expect(link.attributes('title')).toBe('workflow.resultPanel.mediaFallback');
    expect(link.attributes('rel')).toContain('noopener');
  });

  it('renders a video placeholder thumbnail and opens the video descriptor', async () => {
    const wrapper = mount(SnapshotTree, {
      props: { value: { clip: 'https://cdn.example.com/a.mp4' }, schema },
      global: treeGlobal
    });
    const thumb = wrapper.get('.tree-thumb.video');
    expect(thumb.text()).toContain('workflow.resultPanel.videoThumb');
    await thumb.trigger('click');
    expect(wrapper.emitted('preview')?.[0]).toEqual([
      { url: 'https://cdn.example.com/a.mp4', name: '演示视频', contentType: 'video/mp4' }
    ]);
  });

  it('renders schema-marked media urls without a whitelisted extension', () => {
    const wrapper = mount(SnapshotTree, {
      props: {
        value: { url: 'https://oss.example.com/object?Expires=1' },
        nodeType: 'image.generate'
      },
      global: treeGlobal
    });
    expect(wrapper.find('.tree-thumb.image').exists()).toBe(true);
  });

  it('renders attachment-id media as a thumbnail placeholder and opens the viewer by id', async () => {
    const id = '11111111-2222-3333-4444-555555555555';
    const wrapper = mount(SnapshotTree, {
      props: {
        value: { cover: id },
        schema: { type: 'object', properties: { cover: { type: 'string', title: '封面', 'x-ainp-media': 'image' } } }
      },
      global: treeGlobal
    });
    await flushPromises();
    const thumb = wrapper.get('.tree-thumb.image');
    expect(thumb.attributes('aria-label')).toBe('workflow.resultPanel.openViewer');
    await thumb.trigger('click');
    expect(wrapper.emitted('preview')?.[0]).toEqual([id]);
    expect(wrapper.find('a.tree-media-link').exists()).toBe(false);
  });

  it('marks media node attachment_id outputs without a schema and keeps plain ids untouched', async () => {
    const id = '11111111-2222-3333-4444-555555555555';
    const wrapper = mount(SnapshotTree, {
      props: { value: { attachment_id: id }, nodeType: 'video.generate' },
      global: treeGlobal
    });
    await flushPromises();
    const thumb = wrapper.get('.tree-thumb.video');
    expect(thumb.text()).toContain('workflow.resultPanel.videoThumb');
    await thumb.trigger('click');
    expect(wrapper.emitted('preview')?.[0]).toEqual([id]);
    const plain = mount(SnapshotTree, { props: { value: { reference: id } }, global: treeGlobal });
    expect(plain.find('.tree-thumb').exists()).toBe(false);
    expect(plain.text()).toContain('11111111-2222-3333');
  });

  it('shows ordered image groups as per-item thumbnails and opens each original in order', async () => {
    const ids = [1, 2, 3, 4].map(n => `11111111-2222-3333-4444-${String(n).padStart(12, '0')}`);
    const value = {
      images: ids.map((id, index) => ({
        attachment_id: id,
        revision: String(index).repeat(64),
        mime_type: 'image/png'
      }))
    };
    const groupSchema: Schema = {
      type: 'object',
      properties: {
        images: {
          type: 'array',
          title: '生成图片',
          items: {
            type: 'object',
            title: '生成图片',
            'x-ainp-media': 'image',
            properties: { attachment_id: { type: 'string', 'x-ainp-media': 'image' } }
          }
        }
      }
    };
    const wrapper = mount(SnapshotTree, { props: { value, schema: groupSchema }, global: treeGlobal });
    await flushPromises();
    await wrapper.get('.tree-toggle').trigger('click');
    await flushPromises();
    const thumbs = wrapper.findAll('.tree-thumb.image');
    expect(thumbs).toHaveLength(4);
    for (const [index, thumb] of thumbs.entries()) {
      await thumb.trigger('click');
      expect(wrapper.emitted('preview')?.[index]).toEqual([ids[index]]);
    }
    expect(wrapper.findAll('[aria-label="workflow.resultPanel.copyOriginal"]')).toHaveLength(4);
    await wrapper.findAll('.tree-toggle')[1].trigger('click');
    await flushPromises();
    expect(wrapper.findAll('.tree-thumb.image')).toHaveLength(5);
    wrapper.unmount();
  });

  it('keeps legacy id-only image arrays viewable in order through the marked item schema', async () => {
    const ids = [1, 2, 3, 4].map(n => `11111111-2222-3333-4444-${String(n).padStart(12, '0')}`);
    const wrapper = mount(SnapshotTree, {
      props: {
        value: { images: ids },
        nodeType: 'image.generate',
        schema: {
          type: 'object',
          properties: {
            images: { type: 'array', items: { type: 'string', 'x-ainp-media': 'image' } }
          }
        }
      },
      global: treeGlobal
    });
    await flushPromises();
    await wrapper.get('.tree-toggle').trigger('click');
    const thumbs = wrapper.findAll('.tree-thumb.image');
    expect(thumbs).toHaveLength(4);
    await thumbs[3].trigger('click');
    expect(wrapper.emitted('preview')?.[0]).toEqual([ids[3]]);
    wrapper.unmount();
  });
});

describe('attachment viewer url adapter', () => {
  const viewerStubs = {
    NModal: {
      props: ['show'],
      template: '<section v-if="show"><slot name="header-extra" /><slot /></section>'
    },
    NSpin: { template: '<div class="spin" />' },
    NEmpty: { props: ['description'], template: '<div class="empty">{{ description }}</div>' },
    NAlert: { template: '<div class="alert"><slot /></div>' },
    ButtonIcon: {
      props: ['icon', 'disabled', 'loading'],
      template: '<button :disabled="disabled" :data-icon="icon" @click="$emit(\'click\')" />'
    }
  };
  const originalCreate = URL.createObjectURL;
  const originalRevoke = URL.revokeObjectURL;
  afterEach(() => {
    vi.unstubAllGlobals();
    URL.createObjectURL = originalCreate;
    URL.revokeObjectURL = originalRevoke;
  });
  function stubFetch(contentType: string, ok = true) {
    URL.createObjectURL = vi.fn(() => 'blob:mock-preview');
    URL.revokeObjectURL = vi.fn();
    const fetchMock = vi.fn(async () => ({
      ok,
      blob: async () => new Blob(['media'], { type: contentType }),
      headers: { get: () => contentType }
    }));
    vi.stubGlobal('fetch', fetchMock);
    return fetchMock;
  }

  it('opens a plain image url in the shared viewer with zoom-ready img and blob download', async () => {
    const fetchMock = stubFetch('image/png');
    const wrapper = mount(AttachmentPreview, {
      props: {
        show: true,
        attachment: { url: 'https://cdn.example.com/a.png', name: '封面', contentType: 'image/png' }
      },
      global: { stubs: viewerStubs }
    });
    try {
      await flushPromises();
      expect(fetchMock).toHaveBeenCalledWith('https://cdn.example.com/a.png', expect.anything());
      const image = wrapper.get('img');
      expect(image.attributes('src')).toBe('blob:mock-preview');
      expect(image.attributes('alt')).toBe('封面');
      const download = wrapper.get('[data-icon="mdi:download-outline"]');
      expect(download.attributes('disabled')).toBeUndefined();
    } finally {
      wrapper.unmount();
    }
  });

  it('plays a plain video url in the shared viewer', async () => {
    stubFetch('video/mp4');
    const wrapper = mount(AttachmentPreview, {
      props: {
        show: true,
        attachment: { url: 'https://cdn.example.com/a.mp4', name: '演示视频', contentType: 'video/mp4' }
      },
      global: { stubs: viewerStubs }
    });
    try {
      await flushPromises();
      const video = wrapper.get('video');
      expect(video.attributes('src')).toBe('blob:mock-preview');
      expect(video.attributes('controls')).toBeDefined();
    } finally {
      wrapper.unmount();
    }
  });

  it('shows the error state when an expired presigned url rejects the fetch', async () => {
    stubFetch('image/png', false);
    const wrapper = mount(AttachmentPreview, {
      props: {
        show: true,
        attachment: { url: 'https://cdn.example.com/expired.png', name: '封面', contentType: 'image/png' }
      },
      global: { stubs: viewerStubs }
    });
    try {
      await flushPromises();
      expect(wrapper.find('img').exists()).toBe(false);
      expect(wrapper.get('p.text-13px').text()).toBe('page.attachment.previewFailed');
    } finally {
      wrapper.unmount();
    }
  });

  it('rejects non image/video url sources without fetching', async () => {
    const fetchMock = stubFetch('application/pdf');
    const wrapper = mount(AttachmentPreview, {
      props: {
        show: true,
        attachment: { url: 'https://cdn.example.com/a.pdf', name: '文档', contentType: 'application/pdf' }
      },
      global: { stubs: viewerStubs }
    });
    try {
      await flushPromises();
      expect(fetchMock).not.toHaveBeenCalled();
      expect(wrapper.find('iframe').exists()).toBe(false);
      expect(wrapper.get('p.text-13px').text()).toBe('page.attachment.previewUnsupported');
    } finally {
      wrapper.unmount();
    }
  });
});
