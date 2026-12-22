import { mount, flushPromises } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import type { AxiosResponse } from 'axios';
import { beforeEach, expect, expectTypeOf, it, vi } from 'vitest';
import Workbench from '@/components/memory-workbench/index.vue';
import { useMemoryManagementStore } from '@/store/modules/memory-management';
import * as api from '@/service/api';

vi.mock('@/locales', () => ({ $t: (key: string) => key.split('.').pop() }));
vi.mock('vue-router', () => ({ useRoute: () => ({ query: {} }), useRouter: () => ({ replace: vi.fn() }) }));
vi.mock('@/store/modules/app', () => ({ useAppStore: () => ({ isMobile: true }) }));
vi.mock('@/utils/datetime', () => ({ formatDateTime: String }));
vi.mock('@/service/request', () => ({ request: vi.fn() }));
vi.mock('@/service/api', () => ({
  clearMemories: vi.fn(),
  correctMemory: vi.fn(),
  fetchMemory: vi.fn(),
  deleteMemory: vi.fn(),
  fetchMemoryList: vi.fn(),
  fetchMemoryProfile: vi.fn(),
  fetchUserPreferences: vi.fn(),
  updateUserPreferences: vi.fn()
}));

const box = { template: '<div><slot/><slot name="footer"/></div>' };
const overlay = { props: ['show'], template: '<section v-if="show"><slot/><slot name="footer"/></section>' };
const input = {
  props: ['value'],
  emits: ['update:value'],
  template: '<input :value="value" @input="$emit(\'update:value\', $event.target.value)" />'
};
const options = {
  props: ['value', 'options'],
  emits: ['update:value'],
  template:
    '<select :value="value" @change="$emit(\'update:value\', $event.target.value)"><option v-for="o in options" :key="o.value" :value="o.value">{{o.label}}</option></select>'
};
function render() {
  return mount(Workbench, {
    global: {
      stubs: {
        NCard: box,
        NTabs: box,
        NTabPane: box,
        NText: box,
        NSpace: box,
        NSpin: box,
        NList: box,
        NEmpty: true,
        NButton: { template: '<button><slot/></button>' },
        NAlert: box,
        NDatePicker: true,
        SvgIcon: true,
        NDrawer: overlay,
        NModal: overlay,
        NSwitch: {
          props: ['value'],
          emits: ['update:value'],
          template: '<button :aria-checked="value" @click="$emit(\'update:value\', !value)" />'
        },
        NInput: input,
        AppSelect: options,
        NPagination: {
          props: ['page', 'pageSize', 'itemCount'],
          emits: ['update:page'],
          template: '<div class="pager"><span class="count">{{ itemCount }}</span><button class="next" @click="$emit(\'update:page\', page + 1)">next</button></div>'
        },
        NThing: true,
        NListItem: box,
        NTag: box,
        NDrawerContent: box,
        NDescriptions: box,
        NDescriptionsItem: box,
        NPopconfirm: true,
        NForm: box,
        NFormItem: box
      }
    }
  });
}

const list = { items: [], total: 0, page: 1, page_size: 20, revision_token: 'first' };
const response = {} as AxiosResponse;
const prefs: Api.Setting.Definition = {
  key: 'profile.runtime_preferences',
  category_key: 'profile',
  title: '',
  order: 0,
  schema_version: 1,
  source: 'user',
  fields: [],
  revision: 3,
  values: { auto_memory_enabled: true, history_reference_enabled: false }
};
beforeEach(() => {
  vi.resetAllMocks();
  setActivePinia(createPinia());
  vi.mocked(api.fetchMemoryList).mockResolvedValue({ data: list, error: null, response } as Awaited<
    ReturnType<typeof api.fetchMemoryList>
  >);
  vi.mocked(api.fetchMemoryProfile).mockResolvedValue({
    data: { profile: {}, source_items: [] },
    error: null,
    response
  } as Awaited<ReturnType<typeof api.fetchMemoryProfile>>);
  vi.mocked(api.fetchUserPreferences).mockResolvedValue({ data: prefs, error: null, response } as Awaited<
    ReturnType<typeof api.fetchUserPreferences>
  >);
});

it('uses the revision displayed when project clear was opened and keeps failed clears visible in the list', async () => {
  const wrapper = render();
  await flushPromises();
  const button = (label: string) => wrapper.findAll('button').find(b => b.text() === label)!;
  await button('clear').trigger('click');
  await wrapper.get('section select').setValue('project');
  useMemoryManagementStore().revisionToken = 'second';
  await wrapper.get('section input[placeholder="project"]').setValue('acme');
  await wrapper.get('section input[placeholder="confirmHint"]').setValue('confirmWord');
  vi.mocked(api.clearMemories).mockResolvedValue({ data: null, error: new Error('conflict') } as Awaited<
    ReturnType<typeof api.clearMemories>
  >);
  await button('confirmClear').trigger('click');
  await flushPromises();
  expect(api.clearMemories).toHaveBeenCalledWith({ scope: 'project', project_id: 'acme', revision_token: 'first' });
  expect(api.fetchMemoryList).toHaveBeenCalledTimes(2);
  wrapper.unmount();
});

it('changes only the requested preference and preserves server state on conflict', async () => {
  const wrapper = render();
  await flushPromises();
  vi.mocked(api.updateUserPreferences).mockResolvedValue({ data: null, error: new Error('conflict') } as Awaited<
    ReturnType<typeof api.updateUserPreferences>
  >);
  await wrapper.get('[aria-label="history"]').trigger('click');
  await flushPromises();
  expect(api.updateUserPreferences).toHaveBeenCalledWith(3, {
    auto_memory_enabled: true,
    history_reference_enabled: true
  });
  expect(wrapper.get('[aria-label="auto"]').attributes('aria-checked')).toBe('true');
  expect(wrapper.get('[aria-label="history"]').attributes('aria-checked')).toBe('false');
  wrapper.unmount();
});

it('discards private detail arriving after the workbench is reset', async () => {
  const store = useMemoryManagementStore();
  let finish!: (value: Awaited<ReturnType<typeof api.fetchMemory>>) => void;
  vi.mocked(api.fetchMemory).mockReturnValue(
    new Promise(resolve => {
      finish = resolve;
    })
  );
  const pending = store.open('old');
  store.reset();
  finish({ data: { id: 'old' }, error: null, response } as Awaited<ReturnType<typeof api.fetchMemory>>);
  expect(await pending).toBe(false);
  expect(store.detail).toBeNull();
});

it('keeps retired approval controls out of the personal workbench and client contracts', async () => {
  const wrapper = render();
  await flushPromises();
  expect(wrapper.text()).not.toMatch(/pendingReview|approveMemory|rejectMemory|confirmMemory/i);
  expect(wrapper.find('[aria-label="auto"]').exists()).toBe(true);
  expect(wrapper.find('[aria-label="history"]').exists()).toBe(true);
  wrapper.unmount();
  expectTypeOf<Api.Memory.Status>().toEqualTypeOf<
    'active' | 'observing' | 'superseded' | 'revoked' | 'expired' | 'deleted'
  >();
  expectTypeOf<Extract<keyof Api.AI.MemoryPolicy, 'auto_save_low_sensitive' | 'write_approval_mode'>>().toBeNever();
  const client = await import('@/service/api/memory');
  expect(Object.keys(client).sort()).toEqual([
    'clearMemories', 'correctMemory', 'deleteMemory', 'fetchMemory', 'fetchMemoryList', 'fetchMemoryProfile'
  ]);
});

it('paginates personal experiences and opens the experience drawer with sources', async () => {
  vi.mocked(api.fetchMemoryProfile).mockResolvedValue({
    data: {
      profile: {},
      source_items: [],
      experiences: Array.from({ length: 12 }, (_, i) => ({
        kind: i % 2 ? 'failure' : 'success',
        title: `exp-${i}`,
        summary: `summary-${i}`,
        confidence: 'observed',
        sources: [{ id: `item-${i}`, revision: 1 }]
      }))
    },
    error: null,
    response
  } as Awaited<ReturnType<typeof api.fetchMemoryProfile>>);
  const wrapper = render();
  await flushPromises();
  const rows = () => wrapper.findAll('.cursor-pointer');
  expect(rows()).toHaveLength(10);
  expect(wrapper.get('.pager .count').text()).toBe('12');
  await wrapper.get('.pager .next').trigger('click');
  expect(rows()).toHaveLength(2);
  await rows()[0].trigger('click');
  const drawer = wrapper.findAll('section').find(sec => sec.text().includes('exp-10'));
  expect(drawer).toBeTruthy();
  expect(drawer!.text()).toContain('exp-10');
  expect(drawer!.text()).toContain('item-10');
  wrapper.unmount();
});
