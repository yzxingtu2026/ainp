// @vitest-environment happy-dom
import { defineComponent, nextTick } from 'vue';
import { flushPromises, mount } from '@vue/test-utils';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { importAIDeployments } from '@/service/api';
import { loadDiscoveredModels } from '@/views/ai/models/model-discovery';
import DiscoveryImportDialog from '@/views/ai/models/DiscoveryImportDialog.vue';

vi.mock('@/locales', () => ({ $t: (key: string) => key }));
vi.mock('@/service/api', () => ({ importAIDeployments: vi.fn() }));
vi.mock('@/views/ai/models/model-discovery', () => ({ loadDiscoveredModels: vi.fn() }));

const Modal = defineComponent({
  name: 'NModal',
  props: { show: Boolean },
  template: '<div v-if="show"><slot /><slot name="footer" /></div>'
});
const Table = defineComponent({
  name: 'NDataTable',
  props: { data: Array, checkedRowKeys: Array },
  emits: ['update:checked-row-keys'],
  template: '<div data-test="candidate-table" />'
});
const Button = defineComponent({
  name: 'NButton',
  props: { disabled: Boolean },
  emits: ['click'],
  template: '<button :disabled="disabled" @click="$emit(\'click\')"><slot /></button>'
});
const Select = defineComponent({
  name: 'AppSelect',
  props: { value: String, options: Array },
  emits: ['update:value'],
  template: '<div />'
});
const mounted: Array<ReturnType<typeof mount>> = [];
afterEach(() => {
  mounted.splice(0).forEach(wrapper => wrapper.unmount());
  vi.clearAllMocks();
});

const providerTypes: Api.AI.ProviderType[] = [
  { protocol: 'openai', name: 'OpenAI', model_discovery: true, model_types: ['chat', 'image'], config_schema: null }
];

function openDialog(canImport = true) {
  const wrapper = mount(DiscoveryImportDialog, {
    props: { show: false, providerId: 'provider-1', providerTypes, canImport },
    global: {
      stubs: {
        NModal: Modal,
        NDataTable: Table,
        NButton: Button,
        NInput: true,
        NFormItem: { template: '<div><slot /></div>' },
        NCheckboxGroup: true,
        NCheckbox: true,
        NAlert: true,
        NText: true,
        NCollapse: { template: '<div><slot /></div>' },
        NCollapseItem: { template: '<div />' },
        NSpace: { template: '<div><slot /></div>' },
        AppSelect: Select
      }
    }
  });
  mounted.push(wrapper);
  return wrapper;
}

const candidate = {
  id: 'qwen3.7-plus',
  display_name: 'Qwen',
  suggested_type: 'chat',
  suggested_capabilities: { input_modalities: ['text'], output_modalities: ['text'], features: [] },
  suggested_limits: { context_window: 1000000, max_output_tokens: 131072 },
  metadata_source: 'openrouter',
  metadata_confirmed: true,
  imported: false
} as Api.AI.RemoteModel;

describe('shared discovery import dialog', () => {
  it('lets the provider entry select a discovered candidate and import its automatic metadata', async () => {
    vi.mocked(loadDiscoveredModels).mockResolvedValue([candidate]);
    vi.mocked(importAIDeployments).mockResolvedValue({ error: null } as Awaited<
      ReturnType<typeof importAIDeployments>
    >);
    const wrapper = openDialog();
    await wrapper.setProps({ show: true });
    await flushPromises();
    expect(loadDiscoveredModels).toHaveBeenCalledWith('provider-1', undefined, 'openai');
    expect(wrapper.getComponent(Table).props('data')).toEqual([candidate]);
    wrapper.getComponent(Table).vm.$emit('update:checked-row-keys', [candidate.id]);
    await nextTick();
    await wrapper
      .findAll('button')
      .find(button => button.text() === '导入所选')
      ?.trigger('click');
    await flushPromises();
    expect(importAIDeployments).toHaveBeenCalledWith([
      expect.objectContaining({
        provider_id: 'provider-1',
        protocol: 'openai',
        remote_model_id: candidate.id,
        model_type: 'chat',
        limits: candidate.suggested_limits,
        capabilities: candidate.suggested_capabilities,
        config: { metadata_source: 'openrouter' }
      })
    ]);
    expect(wrapper.emitted('imported')).toHaveLength(1);
  });

  it('routes an uncatalogued selection to the manual configuration form without importing it', async () => {
    const uncatalogued = {
      ...candidate,
      id: 'vendor/private-model',
      suggested_type: 'chat',
      suggested_capabilities: { input_modalities: [], output_modalities: [], features: [] },
      suggested_limits: {},
      metadata_source: '',
      metadata_confirmed: false
    } as Api.AI.RemoteModel;
    vi.mocked(loadDiscoveredModels).mockResolvedValue([uncatalogued]);
    const wrapper = openDialog();
    await wrapper.setProps({ show: true });
    await flushPromises();
    wrapper.getComponent(Table).vm.$emit('update:checked-row-keys', [uncatalogued.id]);
    await nextTick();
    await wrapper
      .findAll('button')
      .find(button => button.text() === '导入所选')
      ?.trigger('click');
    await flushPromises();
    expect(wrapper.emitted('configure')).toEqual([[uncatalogued, [], 'openai']]);
    expect(importAIDeployments).not.toHaveBeenCalled();
  });

  it('preserves the remaining manual queue when handing off to another page', async () => {
    const first = { ...candidate, id: 'private-one', metadata_source: '' } as Api.AI.RemoteModel;
    const second = { ...candidate, id: 'private-two', metadata_source: '' } as Api.AI.RemoteModel;
    vi.mocked(loadDiscoveredModels).mockResolvedValue([first, second]);
    const wrapper = openDialog();
    await wrapper.setProps({ show: true });
    await flushPromises();
    wrapper.getComponent(Table).vm.$emit('update:checked-row-keys', [first.id, second.id]);
    await nextTick();
    await wrapper
      .findAll('button')
      .find(button => button.text() === '导入所选')
      ?.trigger('click');
    await flushPromises();
    expect(wrapper.emitted('configure')).toEqual([[first, [second.id], 'openai']]);
  });

  it('opens route-provided manual models in order and continues the queue', async () => {
    const first = { ...candidate, id: 'private-one', metadata_source: '' } as Api.AI.RemoteModel;
    const second = { ...candidate, id: 'private-two', metadata_source: '' } as Api.AI.RemoteModel;
    vi.mocked(loadDiscoveredModels).mockResolvedValue([first, second]);
    const wrapper = mount(DiscoveryImportDialog, {
      props: {
        show: true,
        providerId: 'provider-1',
        providerTypes,
        configureModelIds: [first.id, second.id]
      },
      global: {
        stubs: {
          NModal: Modal,
          NDataTable: Table,
          NButton: Button,
          NInput: true,
          NFormItem: { template: '<div><slot /></div>' },
          NCheckboxGroup: true,
          NCheckbox: true,
          NAlert: true,
          NText: true,
          NCollapse: { template: '<div><slot /></div>' },
          NCollapseItem: { template: '<div />' },
          NSpace: { template: '<div><slot /></div>' },
          AppSelect: Select
        }
      }
    });
    mounted.push(wrapper);
    await flushPromises();
    expect(wrapper.emitted('configure')).toEqual([[first, [second.id], 'openai']]);
    wrapper.vm.configureNextManualModel();
    expect(wrapper.emitted('configure')).toEqual([
      [first, [second.id], 'openai'],
      [second, [], 'openai']
    ]);
  });

  it('prefers compatible, ignores video discovery and discards stale pages on a protocol switch', async () => {
    let finishFirst!: (models: Api.AI.RemoteModel[]) => void;
    vi.mocked(loadDiscoveredModels)
      .mockImplementationOnce(
        () =>
          new Promise(resolve => {
            finishFirst = resolve;
          })
      )
      .mockResolvedValueOnce([candidate]);
    vi.mocked(importAIDeployments).mockResolvedValue({ error: null } as Awaited<
      ReturnType<typeof importAIDeployments>
    >);
    const wrapper = openDialog();
    await wrapper.setProps({
      show: true,
      providerTypes: [
        ...providerTypes,
        { ...providerTypes[0], protocol: 'ark_video', name: 'Video', model_discovery: false, model_types: ['video'] },
        { ...providerTypes[0], protocol: 'openai_compatible', name: 'Compatible' }
      ]
    });
    await flushPromises();
    expect(loadDiscoveredModels).toHaveBeenCalledWith('provider-1', undefined, 'openai_compatible');
    const selector = wrapper.getComponent(Select);
    expect(selector.props('options')).toEqual([
      { label: 'OpenAI', value: 'openai' },
      { label: 'Compatible', value: 'openai_compatible' }
    ]);
    selector.vm.$emit('update:value', 'openai');
    await flushPromises();
    expect(loadDiscoveredModels).toHaveBeenLastCalledWith('provider-1', undefined, 'openai');
    finishFirst([{ ...candidate, id: 'obsolete' }]);
    await flushPromises();
    expect(wrapper.getComponent(Table).props('data')).toEqual([candidate]);
    wrapper.getComponent(Table).vm.$emit('update:checked-row-keys', [candidate.id]);
    await nextTick();
    await wrapper
      .findAll('button')
      .find(button => button.text() === '导入所选')!
      .trigger('click');
    await flushPromises();
    expect(importAIDeployments).toHaveBeenCalledWith([expect.objectContaining({ protocol: 'openai' })]);
  });

  it('keeps import unavailable without deployment import permission', async () => {
    vi.mocked(loadDiscoveredModels).mockResolvedValue([candidate]);
    const wrapper = openDialog(false);
    await wrapper.setProps({ show: true });
    await flushPromises();
    expect(wrapper.findAll('button').some(button => button.text() === '导入所选')).toBe(false);
  });
});
