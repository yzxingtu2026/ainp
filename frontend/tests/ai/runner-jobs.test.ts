import { flushPromises, mount } from '@vue/test-utils';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { NDataTable } from 'naive-ui';
import JobTable from '@/views/ai/runner-detail/job-table.vue';
import { listRunnerJobs } from '@/service/api/runners';
import type { RunnerJob } from '@/service/api/runners';

vi.mock('@/components/common/code-viewer.vue', () => ({
  default: {
    props: ['value', 'language', 'label'],
    template: '<pre :data-language="language" :data-label="label">{{ value }}</pre>'
  }
}));
vi.mock('@/service/api/runners', () => ({ listRunnerJobs: vi.fn() }));
vi.mock('@/locales', () => ({
  getLocale: () => 'zh-CN',
  $t: (key: string, values?: { seconds: string }) => (values ? `${values.seconds} 秒` : key)
}));
vi.mock('@/utils/datetime', () => ({ formatDateTime: (value: string, mode = 'formatted') => `${mode}:${value}` }));
const box = { template: '<div><slot/></div>' };
function render(recent = false) {
  return mount(JobTable, {
    props: { runnerId: 'node-a', recent },
    global: {
      components: { NDataTable },
      mocks: { $t: (key: string) => key },
      stubs: {
        CodeSelect: {
          props: ['codeSet', 'value'],
          emits: ['update:value'],
          template:
            '<button id="filter" :data-set="codeSet" @click="$emit(\'update:value\', \'failed\')">filter</button>'
        },
        NSpace: box,
        NTabs: box,
        NTabPane: { props: ['name', 'tab'], template: '<section :data-tab="name">{{ tab }}<slot/></section>' },
        NAlert: box,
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
  owner_type: 'agent',
  command_full: '  printf test\r\n',
  stdout_full: 'x'.repeat(16384) + '尾部',
  stderr_full: 'error\n',
  command_available: true,
  output_legacy: false,
  script_source: '',
  script_language: 'shell',
  script_kind: 'agent_command',
  source_available: false,
  node_id: '',
  workflow_id: '',
  workflow_name: '',
  version_id: 'version-a',
  trigger_source: 'agent',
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
    expect(view.get('time').text()).toBe('relative:2026-12-10T01:00:00Z');
    expect(view.get('time').attributes('title')).toBe('formatted:2026-12-10T01:00:00Z');
    expect(view.text()).toContain(record.failure_category);
    expect(view.text()).toContain('shell');
    expect(JSON.parse(view.find('a').attributes('data-target')!)).toEqual({
      path: '/ai/workspace',
      query: { conversation: 'conversation-a', run: 'run-a' }
    });
    expect(view.get('#filter').attributes('data-set')).toBe('operations.sandbox_job_status');
    await view.get('a').trigger('click');
    expect(view.find('pre').exists()).toBe(false);
    await view.get('tbody tr').trigger('click');
    expect(view.get('[data-tab="script"] pre').element.textContent).toBe(record.command_full);
    expect(view.get('[data-tab="stdout"] pre').element.textContent).toBe(record.stdout_full);
    expect(view.get('[data-tab="stderr"] pre').element.textContent).toBe(record.stderr_full);
    for (const id of [
      record.id,
      record.version_id,
      record.invocation_id,
      record.conversation_id,
      record.run_id,
      record.runner_id
    ]) {
      expect(view.text()).not.toContain(id);
    }
    await view.get('.n-data-table-expand-trigger').trigger('click');
    expect(view.find('pre').exists()).toBe(false);
    view.unmount();
  });
  it('discards stale runner responses, clears old data and resets pagination on filter or runner change', async () => {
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
    await view.get('#filter').trigger('click');
    await flushPromises();
    expect(listRunnerJobs).toHaveBeenLastCalledWith({ runner_id: 'node-b', page: 1, page_size: 20, status: 'failed' });
    vi.mocked(listRunnerJobs).mockResolvedValue(result([]));
    await view.setProps({ runnerId: 'node-a' });
    expect(view.text()).not.toContain('运行器 B');
    await flushPromises();
    expect(listRunnerJobs).toHaveBeenLastCalledWith({ runner_id: 'node-a', page: 1, page_size: 20 });
    view.unmount();
  });
});

it('switches from workflow source to the wrapped command and identifies legacy output', async () => {
  const workflow = {
    ...record,
    owner_type: 'workflow',
    conversation_id: '',
    invocation_id: '',
    workflow_run_id: 'workflow-run',
    workflow_name: 'Nightly import',
    node_run_id: 'node-run',
    node_id: 'script-node',
    trigger_source: 'draft_debug',
    script_kind: 'workflow_source' as const,
    script_source: 'print("源码")\n',
    script_language: 'python',
    source_available: true,
    output_legacy: true
  };
  vi.mocked(listRunnerJobs).mockResolvedValue(result([workflow]));
  const view = render(true);
  await flushPromises();
  expect(listRunnerJobs).toHaveBeenCalledWith({ runner_id: 'node-a', page: 1, page_size: 10 });
  expect(view.find('#filter').exists()).toBe(false);
  await view.get('tbody tr').trigger('click');
  expect(view.find('a').exists()).toBe(false);
  expect(view.text()).toContain('Nightly import');
  for (const id of [
    workflow.node_id,
    workflow.node_run_id,
    workflow.workflow_run_id,
    workflow.version_id,
    workflow.id
  ]) {
    expect(view.text()).not.toContain(id);
  }
  expect(view.text()).toContain('workflow.source_draft_debug');
  expect(view.get('[data-tab="script"] pre').element.textContent).toBe(workflow.script_source);
  expect(view.get('[data-tab="script"] pre').attributes('data-language')).toBe('python');
  expect(view.get('[data-tab="stdout"]').text()).toContain('runners.legacyOutput');
  expect(view.get('[data-tab="stderr"]').text()).toContain('runners.legacyOutput');
  await view
    .findAll('button')
    .find(button => button.text() === 'runners.rawCommand')!
    .trigger('click');
  expect(view.get('[data-tab="script"] pre').element.textContent).toBe(workflow.command_full);
  expect(view.get('[data-tab="script"] pre').attributes('data-language')).toBe('shell');
  await view
    .findAll('button')
    .find(button => button.text() === 'runners.cleanSource')!
    .trigger('click');
  expect(view.get('[data-tab="script"] pre').element.textContent).toBe(workflow.script_source);
  view.unmount();
});
