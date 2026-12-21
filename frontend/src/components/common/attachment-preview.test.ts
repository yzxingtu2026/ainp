// @vitest-environment happy-dom

import { flushPromises, mount, type VueWrapper } from '@vue/test-utils';
import { beforeEach, afterEach, describe, expect, it, vi } from 'vitest';
import { computed, defineComponent, h, ref } from 'vue';
import type { AttachmentPreviewKind, AttachmentPreviewState } from '@/hooks/business/attachment';
import AttachmentPreview from './attachment-preview.vue';

vi.mock('@/locales', () => ({
  $t: (key: string) => key
}));

vi.mock('@/service/api', () => ({
  fetchAttachment: vi.fn(),
  prepareAttachmentDownload: vi.fn()
}));

vi.mock('@/service/attachment/transfer', () => ({
  getAttachmentTransferBlob: vi.fn()
}));

vi.mock('@/service/request', () => ({
  getRequestErrorMessage: (_error: unknown, fallback: string) => fallback,
  getStandaloneErrorMessage: (_error: unknown, fallback: string) => fallback
}));

const fakeObjectUrl = ref<string | null>(null);

const fakePreview = {
  objectUrl: fakeObjectUrl,
  previewBlob: ref<Blob | null>(null),
  previewBuffer: ref<ArrayBuffer | null>(null),
  previewText: ref<string | null>(null),
  previewTextTruncated: ref(false),
  previewName: ref(''),
  previewType: ref(''),
  previewSize: ref(0),
  previewSizeLimit: ref(50 * 1024 * 1024),
  previewKind: ref<AttachmentPreviewKind>('unsupported'),
  state: ref<AttachmentPreviewState>('idle'),
  loading: ref(false),
  error: ref(''),
  visible: computed(() => Boolean(fakeObjectUrl.value)),
  open: vi.fn(),
  close: vi.fn()
};

const mockedDownload = vi.fn();
const mockedTriggerDownload = vi.fn();

vi.mock('@/hooks/business/attachment', async importOriginal => ({
  ...(await importOriginal<typeof import('@/hooks/business/attachment')>()),
  useAttachmentPreview: () => fakePreview,
  downloadAttachmentById: (...args: unknown[]) => mockedDownload(...args),
  triggerBrowserDownload: (...args: unknown[]) => mockedTriggerDownload(...args)
}));

function officeStub(kind: string) {
  return defineComponent({
    name: `Office${kind}Stub`,
    props: { src: { type: [String, Object, Blob], default: null } },
    emits: ['rendered', 'error'],
    setup(props) {
      return () =>
        h('div', {
          'data-test': `office-${kind.toLowerCase()}`,
          'data-bytes': props.src instanceof ArrayBuffer ? props.src.byteLength : -1
        });
    }
  });
}

vi.mock('@vue-office/docx/lib/v3/vue-office-docx.mjs', () => ({ default: officeStub('Docx') }));
vi.mock('@vue-office/docx/lib/v3/index.css', () => ({ default: {} }));
vi.mock('@vue-office/excel/lib/v3/vue-office-excel.mjs', () => ({ default: officeStub('Excel') }));
vi.mock('@vue-office/excel/lib/v3/index.css', () => ({ default: {} }));
vi.mock('@vue-office/pdf/lib/v3/vue-office-pdf.mjs', () => ({ default: officeStub('Pdf') }));

vi.mock('@/components/ai/markdown-renderer.vue', () => ({
  default: defineComponent({
    name: 'MarkdownRendererStub',
    props: { content: { type: String, default: '' } },
    setup(props) {
      return () => h('div', { 'data-test': 'markdown' }, props.content);
    }
  })
}));

const wrappers: VueWrapper[] = [];

function mountPreview(attachment: string | null = 'att-1') {
  const wrapper = mount(AttachmentPreview, {
    props: { show: true, attachment },
    global: {
      stubs: {
        NModal: { template: '<div><slot name="header-extra" /><slot /></div>' },
        NAlert: { template: '<div data-test="alert"><slot /></div>' },
        NEmpty: { props: ['description'], template: '<div data-test="empty">{{ description }}</div>' },
        NButton: { template: '<button @click="$emit(\'click\')"><slot /></button>' },
        NSpin: { template: '<div data-test="spin" />' },
        SvgIcon: { props: ['icon'], template: '<i :data-icon="icon" />' },
        ButtonIcon: { props: ['icon'], template: '<i :data-icon="icon" />' }
      }
    }
  });
  wrappers.push(wrapper);
  return wrapper;
}

function setPreview(patch: Partial<Record<keyof typeof fakePreview, unknown>>) {
  for (const [key, value] of Object.entries(patch)) {
    const target = fakePreview[key as keyof typeof fakePreview];
    if (target && typeof target === 'object' && 'value' in target) {
      (target as { value: unknown }).value = value;
    }
  }
}

beforeEach(() => {
  setPreview({
    objectUrl: null,
    previewBlob: null,
    previewBuffer: null,
    previewText: null,
    previewTextTruncated: false,
    previewName: '',
    previewType: '',
    previewSize: 0,
    previewSizeLimit: 50 * 1024 * 1024,
    previewKind: 'unsupported',
    state: 'idle',
    loading: false,
    error: ''
  });
  mockedDownload.mockResolvedValue({
    blob: new Blob(['fallback']),
    name: 'slides.pptx',
    contentType: 'application/octet-stream',
    variant: 'original'
  });
});

afterEach(() => {
  wrappers.splice(0).forEach(wrapper => wrapper.unmount());
  vi.clearAllMocks();
});

describe('AttachmentPreview unified dispatch', () => {
  it('renders plain text in a pre without HTML injection and shows the truncation notice', async () => {
    setPreview({
      state: 'ready',
      previewKind: 'text',
      previewText: 'line1\nline2 <script>alert(1)</script>',
      previewTextTruncated: true,
      previewName: 'note.txt',
      previewType: 'text/plain'
    });
    const wrapper = mountPreview();
    await flushPromises();

    const pre = wrapper.find('pre');
    expect(pre.exists()).toBe(true);
    expect(pre.text()).toContain('line1\nline2 <script>alert(1)</script>');
    expect(pre.element.querySelector('script')).toBeNull();
    expect(wrapper.find('[data-test="alert"]').text()).toContain('page.attachment.previewTruncated');
  });

  it('reuses the markdown renderer for markdown previews', async () => {
    setPreview({ state: 'ready', previewKind: 'markdown', previewText: '# 标题', previewName: 'guide.md' });
    const wrapper = mountPreview();
    await flushPromises();

    expect(wrapper.find('[data-test="markdown"]').text()).toBe('# 标题');
    expect(wrapper.find('pre').exists()).toBe(false);
  });

  it.each([
    ['docx', 'office-docx', 'OfficeDocxStub'],
    ['xlsx', 'office-excel', 'OfficeExcelStub'],
    ['pdf', 'office-pdf', 'OfficePdfStub']
  ] as const)('dispatches %s to the vue-office component with an ArrayBuffer', async (kind, testId, stubName) => {
    setPreview({
      state: 'ready',
      previewKind: kind,
      previewBuffer: new ArrayBuffer(8),
      previewName: `report.${kind}`
    });
    const wrapper = mountPreview();
    await flushPromises();

    const office = wrapper.find(`[data-test="${testId}"]`);
    expect(office.exists()).toBe(true);
    expect(office.attributes('data-bytes')).toBe('8');
    expect(wrapper.find('[data-test="spin"]').exists()).toBe(true);

    wrapper.findComponent({ name: stubName }).vm.$emit('rendered');
    await flushPromises();
    expect(wrapper.find('[data-test="spin"]').exists()).toBe(false);
  });

  it('shows a Chinese render failure with download fallback instead of a blank stage', async () => {
    setPreview({
      state: 'ready',
      previewKind: 'docx',
      previewBuffer: new ArrayBuffer(8),
      previewName: 'broken.docx'
    });
    const wrapper = mountPreview();
    await flushPromises();

    wrapper.findComponent({ name: 'OfficeDocxStub' }).vm.$emit('error', new Error('corrupted'));
    await flushPromises();

    expect(wrapper.find('[data-test="empty"]').text()).toContain('page.attachment.previewRenderFailed');
    const downloadButton = wrapper.findAll('button').find(button => button.text().includes('page.attachment.download'));
    expect(downloadButton).toBeTruthy();
    await downloadButton!.trigger('click');
    await flushPromises();
    expect(mockedDownload).toHaveBeenCalledWith('att-1');
    expect(mockedTriggerDownload).toHaveBeenCalled();
  });

  it('renders the unsupported fallback card with name, size, and download for pptx', async () => {
    setPreview({
      state: 'unsupported',
      previewKind: 'unsupported',
      previewName: 'slides.pptx',
      previewType: 'application/vnd.openxmlformats-officedocument.presentationml.presentation',
      previewSize: 2048
    });
    const wrapper = mountPreview();
    await flushPromises();

    expect(wrapper.text()).toContain('slides.pptx');
    expect(wrapper.text()).toContain('2.0 KB');
    expect(wrapper.text()).toContain('page.attachment.previewUnsupported');
    const downloadButton = wrapper.findAll('button').find(button => button.text().includes('page.attachment.download'));
    await downloadButton!.trigger('click');
    await flushPromises();
    expect(mockedDownload).toHaveBeenCalledWith('att-1');
    expect(mockedTriggerDownload).toHaveBeenCalled();
  });

  it('offers the in-memory Blob download after a decode failure', async () => {
    const blob = new Blob(['broken']);
    setPreview({
      state: 'decode-failed',
      previewKind: 'text',
      previewBlob: blob,
      previewName: 'broken.txt',
      previewType: 'text/plain'
    });
    const wrapper = mountPreview();
    await flushPromises();

    expect(wrapper.text()).toContain('page.attachment.previewDecodeFailed');
    const downloadButton = wrapper.findAll('button').find(button => button.text().includes('page.attachment.download'));
    await downloadButton!.trigger('click');
    await flushPromises();
    expect(mockedTriggerDownload).toHaveBeenCalledWith(blob, 'broken.txt');
    expect(mockedDownload).not.toHaveBeenCalled();
  });

  it('reports the applicable office limit when too large', async () => {
    setPreview({
      state: 'too-large',
      previewKind: 'docx',
      previewName: 'huge.docx',
      previewSize: 21 * 1024 * 1024,
      previewSizeLimit: 20 * 1024 * 1024
    });
    const wrapper = mountPreview();
    await flushPromises();

    expect(wrapper.find('[data-test="alert"]').text()).toContain('page.attachment.previewTooLarge');
  });

  it('plays authorized audio with native controls and file details', async () => {
    setPreview({
      state: 'ready',
      previewKind: 'audio',
      objectUrl: 'blob:audio',
      previewName: 'song.wav',
      previewSize: 512
    });
    const wrapper = mountPreview();
    await flushPromises();
    const player = wrapper.get('audio');
    expect(player.attributes('src')).toBe('blob:audio');
    expect(player.attributes()).toHaveProperty('controls');
    expect(wrapper.text()).toContain('song.wav');
    expect(wrapper.text()).toContain('512 B');
  });

  it('keeps native image and video branches unchanged', async () => {
    setPreview({ state: 'ready', previewKind: 'image', objectUrl: 'blob:img', previewName: 'photo.png' });
    const imageWrapper = mountPreview();
    await flushPromises();
    expect(imageWrapper.find('img').attributes('src')).toBe('blob:img');

    setPreview({ state: 'ready', previewKind: 'video', objectUrl: 'blob:video', previewName: 'clip.mp4' });
    const videoWrapper = mountPreview();
    await flushPromises();
    expect(videoWrapper.find('video').attributes('src')).toBe('blob:video');
  });
});
