import { flushPromises, mount } from '@vue/test-utils';
import { NPopconfirm } from 'naive-ui';
import { defineComponent, h } from 'vue';
import type { PropType, VNodeChild } from 'vue';
import { afterEach, describe, expect, it, vi } from 'vitest';
import Providers from '@/views/ai/providers/index.vue';
import * as api from '@/service/api';

const grants = ['*'];
vi.mock('vue-router', () => ({ useRouter: () => ({ push: vi.fn() }) }));
vi.mock('@/store/modules/auth', () => ({ useAuthStore: () => ({ userInfo: { buttons: grants } }) }));
vi.mock('@/locales', () => ({ $t: (key: string) => key }));
vi.mock('@/views/ai/models/DiscoveryImportDialog.vue', () => ({ default: { template: '<div />' } }));
vi.mock('@/service/api', () => ({
  fetchProviderTypes: vi.fn(),
  fetchAIProviders: vi.fn(),
  updateAIProvider: vi.fn(),
  createAIProvider: vi.fn(),
  updateAIProviderStatus: vi.fn(),
  deleteAIProvider: vi.fn()
}));
const box = { template: '<div><slot /></div>' };
const Select = defineComponent({
  name: 'AppSelect',
  props: { value: Array, multiple: Boolean, disabled: Boolean },
  emits: ['update:value'],
  template: '<div />'
});
type Column = { key: string; render?: (row: Api.AI.Provider) => VNodeChild };
const Table = defineComponent({
  props: {
    columns: { type: Array as PropType<Column[]>, required: true },
    data: { type: Array as PropType<Api.AI.Provider[]>, required: true }
  },
  setup(props) {
    return () =>
      h(
        'div',
        props.data.map(row =>
          h(
            'section',
            { id: row.id },
            props.columns.map(col => col.render?.(row))
          )
        )
      );
  }
});
const mounted: Array<ReturnType<typeof mount>> = [];
async function renderPage() {
  const protocols = ['openai', 'openai_compatible'];
  vi.mocked(api.fetchProviderTypes).mockResolvedValue({
    data: protocols.map(protocol => ({
      protocol,
      name: protocol,
      model_types: ['chat'],
      model_discovery: true,
      config_schema: protocol === 'openai' ? null : [{ key: 'models_path', type: 'string', required: false }]
    })),
    error: null
  } as Awaited<ReturnType<typeof api.fetchProviderTypes>>);
  vi.mocked(api.fetchAIProviders).mockResolvedValue({
    data: {
      items: (['enabled', 'disabled'] as const).map<Api.AI.Provider>(status => ({
        base_url: '',
        credential_configured: true,
        created_at: '',
        updated_at: '',
        id: status,
        status,
        code: status,
        name: status,
        protocols,
        revision: 3,
        config_json: { models_path: '/models' }
      })),
      total: 2,
      page: 1,
      page_size: 20
    },
    error: null
  } as Awaited<ReturnType<typeof api.fetchAIProviders>>);
  const page = mount(Providers, {
    global: {
      stubs: {
        NCard: box,
        NSpace: box,
        NFormItem: box,
        NTag: box,
        NInput: true,
        NPagination: true,
        NDataTable: Table,
        AppSelect: Select,
        NButton: { template: '<button><slot /></button>' },
        NModal: { props: ['show'], template: '<div v-if="show"><slot/><slot name="footer"/></div>' },
        NForm: { ...box, methods: { validate: vi.fn() } }
      }
    }
  });
  mounted.push(page);
  await flushPromises();
  return page;
}
afterEach(() => {
  mounted.splice(0).forEach(page => page.unmount());
  grants.splice(0, grants.length, '*');
  vi.clearAllMocks();
});

describe('provider management', () => {
  it('renders all tags, edits a copy, and submits a non-empty protocol array on both paths', async () => {
    const result = { data: null, error: null } as unknown as Awaited<ReturnType<typeof api.updateAIProvider>>;
    vi.mocked(api.updateAIProvider).mockResolvedValue(result);
    vi.mocked(api.createAIProvider).mockResolvedValue(result);
    const page = await renderPage();
    const button = (name: string) => page.findAll('button').find(item => item.text() === name)!;
    expect(page.get('#enabled').text()).toContain('openaiopenai_compatible');
    await button('编辑').trigger('click');
    const select = page.getComponent(Select);
    expect(select.props()).toMatchObject({ multiple: true, disabled: false, value: ['openai', 'openai_compatible'] });
    select.vm.$emit('update:value', []);
    await flushPromises();
    expect(button('保存').attributes('disabled')).toBeDefined();
    select.vm.$emit('update:value', ['openai_compatible']);
    await flushPromises();
    expect(page.get('#enabled').text()).toContain('openaiopenai_compatible');
    await button('保存').trigger('click');
    await flushPromises();
    expect(api.updateAIProvider).toHaveBeenCalledWith(
      expect.objectContaining({
        revision: 3,
        protocols: ['openai_compatible'],
        credential: '',
        config: { models_path: '/models' }
      })
    );
    await button('新增供应商').trigger('click');
    page.getComponent(Select).vm.$emit('update:value', ['openai', 'openai_compatible']);
    await button('保存').trigger('click');
    await flushPromises();
    expect(api.createAIProvider).toHaveBeenCalledWith(
      expect.objectContaining({ protocols: ['openai', 'openai_compatible'] })
    );
  });

  it('requires permission, disabled status and positive confirmation for deletion', async () => {
    vi.mocked(api.deleteAIProvider).mockResolvedValue({ data: { deleted: true }, error: null } as Awaited<
      ReturnType<typeof api.deleteAIProvider>
    >);
    const page = await renderPage();
    expect(page.get('#enabled').text()).not.toContain('common.delete');
    expect(page.get('#disabled').text()).toContain('common.delete');
    expect(page.findAllComponents(NPopconfirm)).toHaveLength(1);
    expect(api.deleteAIProvider).not.toHaveBeenCalled();
    page.getComponent(NPopconfirm).vm.$emit('positive-click');
    await flushPromises();
    expect(api.deleteAIProvider).toHaveBeenCalledWith('disabled', expect.any(String));
    expect(api.fetchAIProviders).toHaveBeenCalledTimes(2);
    grants.splice(0, 1, 'ai.provider_update');
    const limited = await renderPage();
    expect(limited.findAllComponents(NPopconfirm)).toHaveLength(0);
    expect(limited.get('#disabled').text()).not.toContain('common.delete');
  });
});
