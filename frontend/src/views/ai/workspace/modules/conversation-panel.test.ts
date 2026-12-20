// @vitest-environment happy-dom

import { flushPromises, mount } from '@vue/test-utils';
import { reactive } from 'vue';
import { afterEach, describe, expect, it, vi } from 'vitest';
import ConversationPanel from './conversation-panel.vue';
import { createConversationListStore, type ConversationPageResult } from './conversation-list';

vi.mock('@/locales', () => ({
  $t: (key: string) => key
}));

function conversation(id: string, time: string, title = `会话 ${id}`): Api.AI.Conversation {
  return {
    id,
    owner_user_id: 'user-1',
    title,
    agent_id: 'agent-1',
    agent_version_id: 'version-1',
    visibility: 'private',
    status: 'active',
    last_message_at: time,
    revision: 1,
    created_at: time,
    updated_at: time
  };
}

function storeWith(result: ConversationPageResult | null) {
  return reactive(
    createConversationListStore({
      fetchPage: async () => result
    })
  );
}

const mounted: Array<ReturnType<typeof mount>> = [];

function mountPanel(activeList: ReturnType<typeof storeWith>, archivedList = storeWith({ items: [], total: 0 })) {
  const wrapper = mount(ConversationPanel, {
    props: { activeList, archivedList },
    global: {
      stubs: {
        NButton: true,
        NInput: true,
        NEmpty: true,
        NDropdown: true,
        NSpin: true,
        SvgIcon: true,
        DateTimeText: { props: ['value'], template: '<span class="dt-stub" />' }
      }
    }
  });
  mounted.push(wrapper);
  return wrapper;
}

afterEach(() => {
  mounted.splice(0).forEach(wrapper => wrapper.unmount());
  vi.clearAllMocks();
});

describe('WorkspaceConversationPanel grouping and pagination', () => {
  it('renders day groups with earlier date suffixes and backend total badges', async () => {
    const now = new Date();
    const yesterday = new Date(now.getTime() - 24 * 60 * 60 * 1000);
    const activeList = storeWith({
      items: [
        conversation('t-1', now.toISOString()),
        conversation('y-1', yesterday.toISOString()),
        conversation('e-1', '2020-01-02T03:04:00Z')
      ],
      total: 45
    });
    const wrapper = mountPanel(activeList);
    await activeList.loadMore();
    await flushPromises();

    const groups = wrapper.findAll('.conversation-panel__group');
    expect(groups.map(group => group.text())).toEqual([
      'page.aiWorkspace.groupToday',
      'page.aiWorkspace.groupYesterday',
      'page.aiWorkspace.groupEarlier'
    ]);
    const dates = wrapper.findAll('.conversation-item__date');
    expect(dates).toHaveLength(1);
    expect(dates[0].text()).toBe('2020-01-02');
    expect(wrapper.get('.conversation-panel__count').text()).toBe('45');
    expect(wrapper.html()).not.toContain('2020-01-02T03:04:00Z');
  });

  it('auto-loads the next page when content cannot fill the viewport and stops at total', async () => {
    const source = Array.from({ length: 45 }, (_, index) => conversation(`c-${index + 1}`, new Date().toISOString()));
    const activeList = reactive(
      createConversationListStore({
        fetchPage: async (page, pageSize) => ({
          items: source.slice((page - 1) * pageSize, page * pageSize),
          total: source.length
        })
      })
    );
    const wrapper = mountPanel(activeList);
    await activeList.loadMore();
    await flushPromises();

    // happy-dom 中 scrollHeight/clientHeight 均为 0，等价于内容不足一屏
    const autoLoads = wrapper.emitted('loadMore') || [];
    expect(autoLoads.length).toBeGreaterThanOrEqual(1);
    expect(autoLoads.every(payload => payload[0] === 'active')).toBe(true);

    await activeList.loadMore();
    await activeList.loadMore();
    await flushPromises();
    expect(activeList.done).toBe(true);
    expect(activeList.items).toHaveLength(45);
    expect(wrapper.text()).toContain('page.aiWorkspace.noMore');
  });

  it('shows a retry affordance on failure and emits loadMore on click', async () => {
    const activeList = storeWith(null);
    const wrapper = mountPanel(activeList);
    await activeList.loadMore();
    await flushPromises();

    const retry = wrapper.get('.conversation-panel__more--retry');
    expect(retry.text()).toContain('page.aiWorkspace.loadFailedRetry');
    await retry.trigger('click');
    expect(wrapper.emitted('loadMore')).toEqual([['active']]);
  });

  it('switches to the archived tab with its own list and total', async () => {
    const activeList = storeWith({ items: [conversation('c-1', new Date().toISOString())], total: 1 });
    const archivedList = storeWith({
      items: [{ ...conversation('a-1', '2020-01-02T03:04:00Z'), status: 'archived' }],
      total: 3
    });
    const wrapper = mountPanel(activeList, archivedList);
    await activeList.loadMore();
    await archivedList.loadMore();
    await flushPromises();

    const tabs = wrapper.findAll('.conversation-panel__tabs button');
    await tabs[1].trigger('click');
    await flushPromises();

    expect(wrapper.findAll('.conversation-item')).toHaveLength(1);
    expect(wrapper.text()).toContain('会话 a-1');
    expect(wrapper.findAll('.conversation-panel__count')[1].text()).toBe('3');
  });
});
