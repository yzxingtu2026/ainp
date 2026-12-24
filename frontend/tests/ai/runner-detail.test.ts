import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushPromises, mount } from '@vue/test-utils';
import type { VueWrapper } from '@vue/test-utils';
import {
  NButton,
  NCard,
  NDataTable,
  NDescriptions,
  NDescriptionsItem,
  NEmpty,
  NPopconfirm,
  NSpace,
  NSpin,
  NTabPane,
  NTabs,
  NText
} from 'naive-ui';
import { reactive } from 'vue';
import Detail from '@/views/ai/runner-detail/index.vue';
import type { RunnerDetail } from '@/service/api/runners';

const api = vi.hoisted(() => ({
  getRunner: vi.fn(),
  listRunnerJobs: vi.fn(),
  deleteRunner: vi.fn(),
  forceOffline: vi.fn()
}));
const router = vi.hoisted(() => ({ push: vi.fn(), replace: vi.fn() }));
const route = reactive({ params: { id: 'node-a' } });
const auth = reactive({ isLogin: true, userInfo: { tenantId: 'tenant', userId: 'owner', buttons: ['*'] } });
vi.mock('@/service/api/runners', () => api);
vi.mock('vue-router', async importOriginal => ({
  ...(await importOriginal<typeof import('vue-router')>()),
  useRoute: () => route,
  useRouter: () => router
}));
vi.mock('@/store/modules/auth', () => ({ useAuthStore: () => auth }));
vi.mock('@/locales', () => ({
  getLocale: () => 'zh-CN',
  $t: (key: string, params?: { seconds: string }) => params?.seconds || key
}));
vi.mock('@/components/common/code-viewer.vue', () => ({ default: { template: '<div/>' } }));

const node: RunnerDetail = {
  id: 'node-a',
  name: 'East',
  status: 'online',
  labels: ['cpu'],
  capacity: 2,
  protocol_version: 2,
  current_protocol_version: 2,
  created_at: '2026-12-10T03:00:00Z',
  last_heartbeat_at: '2026-12-11T01:00:00Z',
  revoked_at: null,
  credential: { prefix: 'sr_example', revoked_at: null },
  stats: {
    total: 31,
    failed: 4,
    running: 3,
    queued: 8,
    success_rate: 80,
    average_duration_ms: 1250,
    last_started_at: '2026-12-10T03:00:00Z'
  }
};
let page: VueWrapper;
async function render() {
  page = mount(Detail, {
    global: {
      components: {
        NButton,
        NCard,
        NDataTable,
        NDescriptions,
        NDescriptionsItem,
        NEmpty,
        NSpace,
        NSpin,
        NTabs,
        NTabPane,
        NText
      },
      stubs: { SvgIcon: true, CodeSelect: true }
    }
  });
  await flushPromises();
}
function confirmFor(label: string) {
  return page.findAllComponents(NPopconfirm).find(c => c.text().includes(label))!;
}
beforeEach(() => {
  vi.clearAllMocks();
  auth.userInfo.buttons = ['*'];
  route.params.id = 'node-a';
  api.getRunner.mockResolvedValue({ data: node });
  api.listRunnerJobs.mockResolvedValue({ data: { items: [], total: 0 } });
  api.deleteRunner.mockResolvedValue({ error: null });
  api.forceOffline.mockResolvedValue({ error: null });
});
afterEach(() => page.unmount());

describe('runner detail', () => {
  it('renders six lifetime metrics and refreshes only the selected table', async () => {
    await render();
    expect(api.getRunner).toHaveBeenCalledWith('node-a');
    expect(page.get('h1').text()).toBe('East');
    expect(page.text()).not.toContain('node-a');
    expect(page.text()).toContain('sr_example…');
    expect(page.get('time').attributes('title')).toMatch(/^\d{4}-\d\d-\d\d \d\d:\d\d$/);
    expect(page.get('time').text()).not.toBe(page.get('time').attributes('title'));
    const cards = page.findAll('.runner-metrics .n-card');
    expect(cards).toHaveLength(6);
    for (const [index, value] of ['31', '80.0%', '4', '3 / 8', '1.3'].entries()) {
      expect(cards[index].text()).toContain(value);
    }
    expect(api.listRunnerJobs).toHaveBeenCalledTimes(1);
    expect(api.listRunnerJobs).toHaveBeenCalledWith({ runner_id: 'node-a', page: 1, page_size: 10 });
    page.getComponent(NTabs).vm.$emit('update:value', 'history');
    await flushPromises();
    expect(api.listRunnerJobs).toHaveBeenLastCalledWith({ runner_id: 'node-a', page: 1, page_size: 20 });
    await page
      .findAll('button')
      .find(b => b.text() === 'runners.refresh')!
      .trigger('click');
    await flushPromises();
    expect(api.getRunner).toHaveBeenCalledTimes(2);
    expect(api.listRunnerJobs).toHaveBeenCalledTimes(3);
    expect(api.listRunnerJobs).toHaveBeenLastCalledWith({ runner_id: 'node-a', page: 1, page_size: 20 });
  });

  it('keeps output and mutation permissions separate from list access', async () => {
    auth.userInfo.buttons = ['operations.runner_list'];
    await render();
    expect(page.text()).toContain('East');
    expect(page.text()).not.toContain('runners.jobRecords');
    expect(page.text()).not.toContain('runners.recent');
    expect(page.findAllComponents(NPopconfirm)).toHaveLength(0);
    expect(api.listRunnerJobs).not.toHaveBeenCalled();
    auth.userInfo.buttons = ['operations.runner_job_list'];
    await flushPromises();
    expect(page.text()).toBe('');
    expect(router.replace).toHaveBeenCalledWith('/403');
    expect(api.listRunnerJobs).not.toHaveBeenCalled();
  });

  it('rejects direct access without list permission before any request', async () => {
    auth.userInfo.buttons = ['operations.runner_job_list'];
    await render();
    expect(router.replace).toHaveBeenCalledWith('/403');
    expect(api.getRunner).not.toHaveBeenCalled();
    expect(api.listRunnerJobs).not.toHaveBeenCalled();
  });

  it('disables online deletion, refreshes after disconnect and returns to the list after confirmed deletion', async () => {
    await render();
    expect(confirmFor('common.delete').getComponent(NButton).props('disabled')).toBe(true);
    confirmFor('common.delete').vm.$emit('positive-click');
    confirmFor('runners.disconnect').vm.$emit('negative-click');
    await flushPromises();
    expect(api.deleteRunner).not.toHaveBeenCalled();
    expect(api.forceOffline).not.toHaveBeenCalled();
    api.getRunner.mockResolvedValue({ data: { ...node, status: 'offline', revoked_at: node.last_heartbeat_at } });
    confirmFor('runners.disconnect').vm.$emit('positive-click');
    await flushPromises();
    expect(api.forceOffline).toHaveBeenCalledWith('node-a');
    expect(api.getRunner).toHaveBeenCalledTimes(2);
    expect(page.text()).toContain('runners.revoked');
    expect(page.text()).not.toContain('runners.disconnect');
    confirmFor('common.delete').vm.$emit('negative-click');
    await flushPromises();
    expect(api.deleteRunner).not.toHaveBeenCalled();
    confirmFor('common.delete').vm.$emit('positive-click');
    await flushPromises();
    expect(api.deleteRunner).toHaveBeenCalledWith('node-a', expect.any(String));
    expect(router.push).toHaveBeenCalledWith('/ai/runners');
  });

  it('discards stale details when navigating between runners', async () => {
    let resolve!: (value: { data: RunnerDetail }) => void;
    api.getRunner.mockImplementationOnce(
      () =>
        new Promise(done => {
          resolve = done;
        })
    );
    await render();
    api.getRunner.mockResolvedValue({ data: { ...node, id: 'node-b', name: 'West' } });
    route.params.id = 'node-b';
    await flushPromises();
    resolve({ data: node });
    await flushPromises();
    expect(page.get('h1').text()).toBe('West');
    expect(api.listRunnerJobs).toHaveBeenCalledTimes(1);
    expect(api.listRunnerJobs).toHaveBeenCalledWith({ runner_id: 'node-b', page: 1, page_size: 10 });
  });
});
