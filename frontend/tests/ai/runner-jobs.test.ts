import { flushPromises, mount } from '@vue/test-utils';
import { afterEach, describe, expect, it, vi } from 'vitest';
import JobRecords from '@/views/ai/runners/job-records.vue';
import { listRunnerJobs } from '@/service/api/runners';
import type { RunnerJob } from '@/service/api/runners';

vi.mock('@/service/api/runners', () => ({ listRunnerJobs: vi.fn() }));
vi.mock('@/locales', () => ({
  $t: (key: string, values?: { seconds: string }) => (values ? `${values.seconds} 秒` : key)
}));
vi.mock('@/utils/datetime', () => ({ formatDateTime: (value: string) => `formatted:${value}` }));
const box = { template: '<div><slot/></div>' };
function render(runnerId: string | null = 'node-a') {
  return mount(JobRecords, {
    props: { runnerId },
    global: {
      mocks: { $t: (key: string) => key },
      stubs: {
        NDrawer: { props: ['show'], template: '<section v-if="show"><slot/></section>' },
        NDrawerContent: box,
        NList: box,
        NListItem: box,
        NSpace: box,
        NButton: { template: '<button><slot/></button>' },
        NSpin: true,
        NEmpty: true,
        NPagination: {
          props: ['page'],
          emits: ['update:page'],
          template: '<button @click="$emit(\'update:page\', 2)">page2</button>'
        },
        CodeTag: { props: ['codeSet', 'value'], template: '<span :data-code-set="codeSet">{{ value }}</span>' },
        RouterLink: { props: ['to'], template: '<a :data-target="JSON.stringify(to)"><slot/></a>' }
      }
    }
  });
}
const record: RunnerJob = {
  id: 'job-a',
  runner_id: 'node-a',
  run_id: 'run-a',
  conversation_id: 'conversation-a',
  invocation_id: 'inv-a',
  status: 'failed',
  created_at: '2026-12-10T01:00:00Z',
  started_at: '2026-12-10T01:00:01Z',
  finished_at: '2026-12-10T01:00:03.500Z',
  deadline: '2026-12-10T01:10:00Z',
  exit_code: null,
  failure_category: 'runner.lease_expired',
  summary: '作业租约已过期，未自动重试',
  stdout: '',
  stderr: ''
};
function result(items: RunnerJob[], total = items.length) {
  return { data: { items, total, page: 1, page_size: 20 }, error: null } as Awaited<ReturnType<typeof listRunnerJobs>>;
}
afterEach(() => vi.resetAllMocks());
describe('runner job records', () => {
  it('shows persisted state, duration, Chinese failure and a conversation run link', async () => {
    vi.mocked(listRunnerJobs).mockResolvedValue(result([record]));
    const view = render();
    await flushPromises();
    expect(listRunnerJobs).toHaveBeenCalledWith({ runner_id: 'node-a', page: 1, page_size: 20 });
    expect(view.find('[data-code-set]').attributes('data-code-set')).toBe('operations.sandbox_job_status');
    expect(view.text()).toContain('failed');
    expect(view.text()).toContain('2.5 秒');
    expect(view.text()).toContain('作业租约已过期，未自动重试');
    expect(view.text()).toContain('formatted:2026-12-10T01:00:00Z');
    expect(JSON.parse(view.find('a').attributes('data-target')!)).toEqual({
      path: '/ai/workspace',
      query: { conversation: 'conversation-a', run: 'run-a' }
    });
    expect(view.findAll('button')).toHaveLength(1);
    view.unmount();
  });
  it('discards stale runner responses, clears records on close and resets pagination', async () => {
    let resolveFirst!: (value: ReturnType<typeof result>) => void;
    vi.mocked(listRunnerJobs).mockImplementationOnce(
      () =>
        new Promise(resolve => {
          resolveFirst = resolve;
        })
    );
    const view = render();
    vi.mocked(listRunnerJobs).mockResolvedValue(
      result([{ ...record, id: 'job-b', runner_id: 'node-b', summary: '运行器 B', status: 'completed' }], 21)
    );
    await view.setProps({ runnerId: 'node-b' });
    await flushPromises();
    resolveFirst(result([record]));
    await flushPromises();
    expect(view.text()).toContain('运行器 B');
    expect(view.text()).not.toContain(record.summary);
    await view
      .findAll('button')
      .find(button => button.text() === 'page2')!
      .trigger('click');
    await flushPromises();
    expect(listRunnerJobs).toHaveBeenLastCalledWith({ runner_id: 'node-b', page: 2, page_size: 20 });
    await view.setProps({ runnerId: null });
    expect(view.text()).toBe('');
    await view.setProps({ runnerId: 'node-a' });
    await flushPromises();
    expect(listRunnerJobs).toHaveBeenLastCalledWith({ runner_id: 'node-a', page: 1, page_size: 20 });
    view.unmount();
  });
});
