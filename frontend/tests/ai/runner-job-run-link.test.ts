import { flushPromises, shallowMount } from '@vue/test-utils';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ref } from 'vue';
import Workspace from '@/views/ai/workspace/index.vue';
import { fetchAIConversation, fetchAIAgentRun } from '@/service/api/ai';

const state = vi.hoisted(() => ({ query: {} as Record<string, string>, workspace: null as any }));
vi.mock('vue-router', async importOriginal => ({
  ...(await importOriginal<typeof import('vue-router')>()),
  useRouter: () => ({ push: vi.fn() }),
  useRoute: () => ({ query: state.query })
}));
vi.mock('@/store/modules/app', () => ({ useAppStore: () => ({ isMobile: true }) }));
vi.mock('@/locales', () => ({ $t: (key: string) => key }));
vi.mock('@/views/ai/workspace/use-workspace', () => ({ useWorkspace: () => state.workspace }));
vi.mock('@/service/api/ai', () => ({ fetchAIConversation: vi.fn(), fetchAIAgentRun: vi.fn() }));
vi.mock('@/components/common/code-tag.vue', () => ({ default: { template: '<div/>' } }));
vi.mock('@/components/common/date-time-text.vue', () => ({ default: { template: '<div/>' } }));
vi.mock('@/components/ai/background-task-indicator.vue', () => ({ default: { template: '<div/>' } }));
vi.mock('@/views/ai/workspace/modules/conversation-panel.vue', () => ({ default: { template: '<div/>' } }));
const box = { template: '<div><slot/><slot name="trigger"/></div>' };
function render() {
  const view = shallowMount(Workspace, {
    global: {
      mocks: { $t: (key: string) => key },
      stubs: {
        NDrawer: { props: ['show'], template: '<section v-if="show"><slot/></section>' },
        NDrawerContent: box,
        NTooltip: box,
        NTimeline: box,
        NTimelineItem: box,
        NEmpty: true,
        NModal: true,
        SvgIcon: true,
        NInput: true,
        AiConversationSurface: true,
        AgentRunStatus: { props: ['run'], template: '<span data-run>{{ run.id }}</span>' }
      }
    }
  });
  return view;
}
function prepare() {
  state.query = { conversation: 'conversation-a', run: 'historical-run' };
  state.workspace = {
    slot: ref(null),
    busy: ref(false),
    newTemporaryConversation: vi.fn(),
    conversation: ref(null),
    activeConversations: ref([]),
    archivedConversations: ref([]),
    runDetail: ref({ run: { id: 'current-run', status: 'running' }, steps: [] }),
    initialize: vi.fn(async () => {}),
    selectConversation: vi.fn(async (value: unknown) => {
      state.workspace.conversation.value = value;
    }),
    stop: vi.fn(),
    resumeRun: vi.fn(),
    retryRun: vi.fn(),
    newConversation: vi.fn()
  };
}
afterEach(() => vi.resetAllMocks());
describe('runner job conversation run links', () => {
  it('opens the authorized historical run without replacing the active run controller', async () => {
    prepare();
    vi.mocked(fetchAIConversation).mockResolvedValue({ data: { id: 'conversation-a' } } as any);
    vi.mocked(fetchAIAgentRun).mockResolvedValue({
      data: { run: { id: 'historical-run', conversation_id: 'conversation-a', status: 'completed' }, steps: [] }
    } as any);
    const view = render();
    await flushPromises();
    expect(fetchAIConversation).toHaveBeenCalledWith('conversation-a');
    expect(fetchAIAgentRun).toHaveBeenCalledWith('historical-run');
    expect(view.find('[data-run]').text()).toBe('historical-run');
    expect(state.workspace.runDetail.value.run.id).toBe('current-run');
    view.unmount();
  });
  it('leaves the drawer closed when conversation access is denied', async () => {
    prepare();
    vi.mocked(fetchAIConversation).mockResolvedValue({ data: null } as any);
    const view = render();
    await flushPromises();
    expect(fetchAIAgentRun).not.toHaveBeenCalled();
    expect(view.find('[data-run]').exists()).toBe(false);
    view.unmount();
  });
  it('rejects a run belonging to another conversation', async () => {
    prepare();
    vi.mocked(fetchAIConversation).mockResolvedValue({ data: { id: 'conversation-a' } } as any);
    vi.mocked(fetchAIAgentRun).mockResolvedValue({
      data: { run: { id: 'historical-run', conversation_id: 'other' }, steps: [] }
    } as any);
    const view = render();
    await flushPromises();
    expect(view.find('[data-run]').exists()).toBe(false);
    view.unmount();
  });
});
