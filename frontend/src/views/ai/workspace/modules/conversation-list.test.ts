import assert from 'node:assert/strict';
import test from 'node:test';
import {
  CONVERSATION_PAGE_SIZE,
  conversationEarlierDate,
  createConversationListStore,
  groupConversationsByDay,
  shouldLoadMoreOnScroll
} from './conversation-list';

function conversation(id: string, time = '2026-12-20T10:00:00+08:00'): Api.AI.Conversation {
  return {
    id,
    owner_user_id: 'user-1',
    title: `会话 ${id}`,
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

function pagedFetcher(source: Api.AI.Conversation[]) {
  const calls: Array<{ page: number; pageSize: number }> = [];
  return {
    calls,
    fetchPage: async (page: number, pageSize: number) => {
      calls.push({ page, pageSize });
      return {
        items: source.slice((page - 1) * pageSize, page * pageSize),
        total: source.length
      };
    }
  };
}

test('first load requests page 1 with default page size 20 and exposes backend total', async () => {
  const source = Array.from({ length: 45 }, (_, index) => conversation(`c-${index + 1}`));
  const { calls, fetchPage } = pagedFetcher(source);
  const store = createConversationListStore({ fetchPage });

  await store.loadMore();

  assert.deepEqual(calls, [{ page: 1, pageSize: CONVERSATION_PAGE_SIZE }]);
  assert.equal(store.items.length, 20);
  assert.equal(store.total, 45);
  assert.equal(store.done, false);
  assert.equal(store.error, false);
});

test('aggregates pages until total is reached, dedupes by id and stops requesting', async () => {
  const source = Array.from({ length: 45 }, (_, index) => conversation(`c-${index + 1}`));
  const { calls, fetchPage } = pagedFetcher(source);
  const store = createConversationListStore({ fetchPage });

  await store.loadMore();
  await store.loadMore();
  await store.loadMore();
  assert.equal(store.items.length, 45);
  assert.equal(store.done, true);
  assert.deepEqual(
    calls.map(call => call.page),
    [1, 2, 3]
  );

  await store.loadMore();
  assert.equal(calls.length, 3);
  assert.equal(new Set(store.items.map(item => item.id)).size, 45);
});

test('overlapping pages are deduped without losing new items', async () => {
  const source = Array.from({ length: 30 }, (_, index) => conversation(`c-${index + 1}`));
  const fetchPage = async (page: number, pageSize: number) => ({
    // 第二页与第一页重叠 5 条，模拟翻页期间列表位移
    items: page === 1 ? source.slice(0, pageSize) : source.slice(pageSize - 5, pageSize * 2 - 5),
    total: source.length
  });
  const store = createConversationListStore({ fetchPage });

  await store.loadMore();
  await store.loadMore();

  assert.equal(store.items.length, 30);
  assert.equal(new Set(store.items.map(item => item.id)).size, 30);
  assert.equal(store.done, true);
});

test('empty page stops further requests even if total claims more', async () => {
  const fetchPage = async (page: number) => ({
    items: page === 1 ? [conversation('c-1')] : [],
    total: 99
  });
  const store = createConversationListStore({ fetchPage });

  await store.loadMore();
  await store.loadMore();
  assert.equal(store.exhausted, true);
  assert.equal(store.done, true);
});

test('concurrent loadMore calls issue a single request', async () => {
  let resolveFetch: ((value: { items: Api.AI.Conversation[]; total: number }) => void) | null = null;
  let calls = 0;
  const store = createConversationListStore({
    fetchPage: () => {
      calls += 1;
      return new Promise(resolve => {
        resolveFetch = resolve;
      });
    }
  });

  const first = store.loadMore();
  const second = store.loadMore();
  assert.equal(calls, 1);
  resolveFetch!({ items: [conversation('c-1')], total: 1 });
  await Promise.all([first, second]);
  assert.equal(store.items.length, 1);
  assert.equal(store.loading, false);
});

test('failed load sets error and retry resumes from the same page', async () => {
  const source = [conversation('c-1'), conversation('c-2')];
  let fail = true;
  const calls: number[] = [];
  const store = createConversationListStore({
    fetchPage: async page => {
      calls.push(page);
      if (fail) return null;
      return { items: source, total: source.length };
    }
  });

  await store.loadMore();
  assert.equal(store.error, true);
  assert.equal(store.loading, false);
  assert.equal(store.items.length, 0);

  fail = false;
  await store.loadMore();
  assert.deepEqual(calls, [1, 1]);
  assert.equal(store.error, false);
  assert.equal(store.items.length, 2);
});

test('all-duplicate page advances the next requested page instead of looping', async () => {
  const first = Array.from({ length: 20 }, (_, index) => conversation(`c-${index + 1}`));
  const calls: number[] = [];
  const store = createConversationListStore({
    fetchPage: async page => {
      calls.push(page);
      if (page === 1) return { items: first, total: 60 };
      if (page === 2) return { items: first, total: 60 };
      return { items: [conversation('c-21')], total: 21 };
    }
  });

  await store.loadMore();
  await store.loadMore();
  await store.loadMore();

  assert.deepEqual(calls, [1, 2, 3]);
  assert.equal(store.items.length, 21);
  assert.equal(store.done, true);
});

test('prepend adds to top, bumps total once and never duplicates', async () => {
  const source = Array.from({ length: 45 }, (_, index) => conversation(`c-${index + 1}`));
  const { fetchPage } = pagedFetcher(source);
  const store = createConversationListStore({ fetchPage });
  await store.loadMore();

  const created = conversation('new-1');
  store.prepend(created);
  assert.equal(store.items[0].id, 'new-1');
  assert.equal(store.items.length, 21);
  assert.equal(store.total, 46);

  store.prepend(created);
  assert.equal(store.items.length, 21);
  assert.equal(store.total, 46);
});

test('archive-style removal keeps totals and following pages consistent', async () => {
  const source = Array.from({ length: 45 }, (_, index) => conversation(`c-${index + 1}`));
  const { calls, fetchPage } = pagedFetcher(source);
  const store = createConversationListStore({ fetchPage });
  await store.loadMore();
  await store.loadMore();
  assert.equal(store.items.length, 40);

  store.remove('c-1');
  assert.equal(store.items.length, 39);
  assert.equal(store.total, 44);

  // 服务端少了 c-1：下一页重取第 2 页，去重后仍取到 c-41，不丢条
  const shifted = source.filter(item => item.id !== 'c-1');
  const shiftedStore = createConversationListStore({ fetchPage: pagedFetcher(shifted).fetchPage });
  await shiftedStore.loadMore();
  await shiftedStore.loadMore();
  shiftedStore.remove('c-1');
  await shiftedStore.loadMore();
  assert.ok(shiftedStore.items.some(item => item.id === 'c-41'));
  assert.equal(new Set(shiftedStore.items.map(item => item.id)).size, shiftedStore.items.length);
  assert.equal(calls.length, 2);
});

test('remove of an unloaded id leaves state untouched', () => {
  const store = createConversationListStore({ fetchPage: async () => ({ items: [], total: 0 }) });
  store.prepend(conversation('c-1'));
  store.remove('missing');
  assert.equal(store.items.length, 1);
  assert.equal(store.total, 1);
});

test('reset discards in-flight responses', async () => {
  let resolveFetch: ((value: { items: Api.AI.Conversation[]; total: number }) => void) | null = null;
  const store = createConversationListStore({
    fetchPage: () =>
      new Promise(resolve => {
        resolveFetch = resolve;
      })
  });

  const pending = store.loadMore();
  store.reset();
  resolveFetch!({ items: [conversation('stale')], total: 1 });
  await pending;

  assert.equal(store.items.length, 0);
  assert.equal(store.total, 0);
  assert.equal(store.loading, false);
});

test('groups conversations across pages into today / yesterday / earlier without splitting', () => {
  const now = new Date('2026-12-20T12:00:00+08:00');
  const items = [
    conversation('today-1', '2026-12-20T09:00:00+08:00'),
    conversation('yesterday-1', '2026-12-19T22:00:00+08:00'),
    conversation('today-2', '2026-12-20T08:00:00+08:00'),
    conversation('earlier-1', '2026-12-01T08:00:00+08:00'),
    conversation('earlier-2', '2025-12-31T08:00:00+08:00')
  ];

  const groups = groupConversationsByDay(items, now);

  assert.deepEqual(
    groups.map(group => [group.key, group.items.map(item => item.id)]),
    [
      ['today', ['today-1', 'today-2']],
      ['yesterday', ['yesterday-1']],
      ['earlier', ['earlier-1', 'earlier-2']]
    ]
  );
  assert.deepEqual(groupConversationsByDay([], now), []);
});

test('earlier date suffix keeps month-day within year and adds year across years', () => {
  const now = new Date('2026-12-20T12:00:00+08:00');
  assert.equal(conversationEarlierDate(conversation('a', '2026-11-05T09:00:00+08:00'), now), '11-05');
  assert.equal(conversationEarlierDate(conversation('b', '2025-12-31T09:00:00+08:00'), now), '2025-12-31');
  const invalid = conversation('c');
  invalid.last_message_at = 'not-a-date';
  invalid.updated_at = 'not-a-date';
  assert.equal(conversationEarlierDate(invalid, now), '-');
  assert.deepEqual(
    groupConversationsByDay([invalid], now).map(group => group.key),
    ['earlier']
  );
});

test('scroll helper triggers near bottom only', () => {
  assert.equal(shouldLoadMoreOnScroll(1000, 200, 1200), true);
  assert.equal(shouldLoadMoreOnScroll(960, 200, 1200), true);
  assert.equal(shouldLoadMoreOnScroll(100, 200, 1200), false);
  assert.equal(shouldLoadMoreOnScroll(0, 0, 0), true);
});
