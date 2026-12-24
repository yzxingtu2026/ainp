import { mount, flushPromises } from '@vue/test-utils';
import { defineComponent } from 'vue';
import { NDataTable } from 'naive-ui';
import { afterEach, describe, expect, it, vi } from 'vitest';
import Runners from '@/views/ai/runners/index.vue';
import * as api from '@/service/api/runners';
import { copyPlainText } from '@/components/ai/clipboard';

vi.mock('@/components/common/code-viewer.vue', () => ({ default: { template: '<div/>' } }));
const grants = new Set<string>();
const push = vi.hoisted(() => vi.fn());
vi.mock('vue-router', async importOriginal => ({
  ...(await importOriginal<typeof import('vue-router')>()),
  useRouter: () => ({ push })
}));
vi.mock('@/hooks/business/auth', () => ({ useAuth: () => ({ hasAuth: (perm: string) => grants.has(perm) }) }));
vi.mock('@/store/modules/auth', () => ({
  useAuthStore: () => ({ userInfo: { userId: 'owner', tenantId: 'tenant', buttons: [...grants] } })
}));
vi.mock('@/locales', () => ({ $t: (key: string) => key }));
vi.mock('@/components/ai/clipboard', () => ({ copyPlainText: vi.fn(async () => true) }));
vi.mock('@/service/api/runners', () => ({
  listNodes: vi.fn(),
  listRunnerJobs: vi.fn(),
  listCredentials: vi.fn(),
  createCredential: vi.fn(),
  issueCredential: vi.fn(),
  revokeCredential: vi.fn(),
  forceOffline: vi.fn()
}));

const box = { template: '<div><slot name="header-extra"/><slot/><slot name="footer"/></div>' };
const overlay = defineComponent({
  props: { show: Boolean },
  emits: ['update:show'],
  template:
    '<section v-if="show"><slot/><slot name="footer"/><button @click="$emit(\'update:show\', false)">close</button></section>'
});
const confirm = defineComponent({
  emits: ['positive-click'],
  template: '<div><slot name="trigger"/><button @click="$emit(\'positive-click\')"><slot/></button></div>'
});
const row: api.Runner = {
  id: 'node',
  name: 'tenant-node',
  protocol_version: 1,
  status: 'offline',
  labels: [],
  capacity: 1,
  created_at: '',
  last_heartbeat_at: '',
  revoked_at: null
};
const nodePage = (items: api.Runner[], credentials: boolean) =>
  ({
    data: {
      items,
      total: items.length,
      page: 1,
      page_size: 20,
      protocol_version: 1,
      has_online: false,
      has_credentials: credentials
    },
    error: null
  }) as Awaited<ReturnType<typeof api.listNodes>>;
const modalButton = { template: '<button><slot/></button>' };
function renderPage() {
  return mount(Runners, {
    global: {
      components: { NDataTable },
      mocks: { $t: (key: string) => key },
      stubs: {
        RouterLink: { props: ['to'], template: '<a :href="to"><slot/></a>' },
        NCard: box,
        NSpace: box,
        NAlert: box,
        NModal: overlay,
        NDrawer: overlay,
        NDrawerContent: box,
        NFormItem: box,
        NList: box,
        NListItem: box,
        NThing: box,
        NEmpty: true,
        NSpin: true,
        NPagination: true,
        NTag: box,
        NScrollbar: box,
        NTable: { template: '<table><slot/></table>' },
        NButton: modalButton,
        NPopconfirm: confirm,
        Popconfirm: confirm,
        NInput: {
          props: ['value'],
          emits: ['update:value'],
          template: '<input :value="value" @input="$emit(\'update:value\', $event.target.value)"/>'
        }
      }
    }
  });
}
type Page = ReturnType<typeof renderPage>;
async function click(page: Page, text: string) {
  const button = page.findAll('button').find(item => item.text() === text);
  expect(button, text).toBeDefined();
  await button!.trigger('click');
  await flushPromises();
}
afterEach(() => {
  grants.clear();
  vi.clearAllMocks();
});
describe('runner governance', () => {
  it('shows the offline diagnosis and force-offline action to operations staff', async () => {
    grants.add('operations.runner_force_offline');
    vi.mocked(api.listNodes).mockResolvedValue(nodePage([row], true));
    vi.mocked(api.forceOffline).mockResolvedValue({ data: {}, error: null } as Awaited<
      ReturnType<typeof api.forceOffline>
    >);
    const page = renderPage();
    await flushPromises();
    expect(page.text()).toContain('runners.offlineHint');
    expect(page.text()).not.toContain('runners.credentials');
    expect(page.text()).not.toContain('runners.generate');
    await click(page, 'runners.disconnectConfirm');
    expect(api.forceOffline).toHaveBeenCalledWith('node');
    expect(api.listCredentials).not.toHaveBeenCalled();
    page.unmount();
  });
  it('copies a prompt-only template before issuance and forgets the secret after setup', async () => {
    grants.add('operations.runner_token_create');
    vi.mocked(api.listNodes).mockResolvedValue(nodePage([], false));
    const token = 'sr_' + 'a'.repeat(43);
    vi.mocked(api.createCredential).mockResolvedValue({ data: { id: 'credential' }, error: null } as Awaited<
      ReturnType<typeof api.createCredential>
    >);
    vi.mocked(api.issueCredential).mockResolvedValue({ data: { token }, error: null } as Awaited<
      ReturnType<typeof api.issueCredential>
    >);
    const page = renderPage();
    await flushPromises();
    expect(page.text()).toContain('runners.newHint');
    expect(page.text()).toContain('runners.labelsHint');
    await click(page, 'runners.copyScript');
    expect(copyPlainText).toHaveBeenLastCalledWith(expect.stringContaining('read -rsp'));
    await click(page, 'runners.generate');
    await page.get('input').setValue('east');
    await page.get('section button').trigger('click');
    await flushPromises();
    expect(api.createCredential).toHaveBeenCalledWith('east', expect.any(String));
    expect(page.text()).toContain(token);
    await click(page, 'runners.copySecret');
    expect(copyPlainText).toHaveBeenLastCalledWith(token);
    await click(page, 'runners.runOnNode');
    await page.get('section button').trigger('click');
    await flushPromises();
    expect(copyPlainText).toHaveBeenLastCalledWith(expect.stringContaining(token));
    await click(page, 'runners.done');
    expect(page.text()).not.toContain(token);
    await click(page, 'runners.generate');
    expect(page.find('input').exists()).toBe(true);
    expect(api.issueCredential).toHaveBeenCalledTimes(1);
    page.unmount();
  });
  it('lists masked credentials and confirms revocation inside the drawer', async () => {
    grants.add('operations.runner_token_list');
    grants.add('operations.runner_token_revoke');
    vi.mocked(api.listNodes).mockResolvedValue(nodePage([], true));
    vi.mocked(api.listCredentials).mockResolvedValue({
      data: {
        items: [
          {
            id: 'key',
            name: 'east',
            prefix: 'sr_example',
            created_at: '',
            last_used_at: null,
            revoked_at: null,
            can_collect: false
          }
        ],
        total: 1,
        page: 1,
        page_size: 20
      },
      error: null
    } as Awaited<ReturnType<typeof api.listCredentials>>);
    vi.mocked(api.revokeCredential).mockResolvedValue({ data: {}, error: null } as Awaited<
      ReturnType<typeof api.revokeCredential>
    >);
    const page = renderPage();
    await flushPromises();
    await click(page, 'runners.credentials');
    expect(page.text()).toContain('sr_example…');
    await click(page, 'runners.revokeConfirm');
    expect(api.revokeCredential).toHaveBeenCalledWith('key');
    page.unmount();
  });
});

it('opens details with list permission and never requests job output from the list', async () => {
  vi.mocked(api.listNodes).mockResolvedValue(nodePage([row], true));
  grants.add('operations.runner_job_list');
  let page = renderPage();
  await flushPromises();
  expect(page.text()).not.toContain('runners.details');
  expect(api.listRunnerJobs).not.toHaveBeenCalled();
  page.unmount();
  grants.clear();
  grants.add('operations.runner_list');
  page = renderPage();
  await flushPromises();
  await click(page, 'runners.details');
  expect(push).toHaveBeenCalledWith('/ai/runners/node');
  expect(api.listRunnerJobs).not.toHaveBeenCalled();
  page.unmount();
});
