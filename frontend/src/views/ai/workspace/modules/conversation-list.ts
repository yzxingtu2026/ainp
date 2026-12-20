import { formatDayDate, relativeDayGroup, type RelativeDayGroup } from '@/utils/datetime';

export const CONVERSATION_PAGE_SIZE = 20;

/** 滚动触底判定阈值（px） */
export const CONVERSATION_LOAD_MORE_THRESHOLD = 48;

export interface ConversationPageResult {
  items: Api.AI.Conversation[];
  total?: number;
}

export interface ConversationListStoreOptions {
  /** 返回 null 表示请求失败（错误提示由统一请求层展示） */
  fetchPage: (page: number, pageSize: number) => Promise<ConversationPageResult | null>;
  pageSize?: number;
}

export function conversationTime(item: Api.AI.Conversation): string {
  return item.last_message_at || item.updated_at || '';
}

export interface ConversationDayGroup {
  key: RelativeDayGroup;
  items: Api.AI.Conversation[];
}

const DAY_GROUP_ORDER: RelativeDayGroup[] = ['today', 'yesterday', 'earlier'];

/** 已加载会话按「今天 / 昨天 / 更早」聚合，跨页不裂组；空组不返回 */
export function groupConversationsByDay(items: Api.AI.Conversation[], now?: Date): ConversationDayGroup[] {
  const buckets = new Map<RelativeDayGroup, Api.AI.Conversation[]>(DAY_GROUP_ORDER.map(key => [key, []]));
  for (const item of items) {
    buckets.get(relativeDayGroup(conversationTime(item), now))!.push(item);
  }
  return DAY_GROUP_ORDER.filter(key => buckets.get(key)!.length > 0).map(key => ({
    key,
    items: buckets.get(key)!
  }));
}

/** 「更早」条目标题后的日期后缀（同年 MM-DD，跨年 YYYY-MM-DD，非法值 -） */
export function conversationEarlierDate(item: Api.AI.Conversation, now?: Date): string {
  return formatDayDate(conversationTime(item), now);
}

export function shouldLoadMoreOnScroll(
  scrollTop: number,
  clientHeight: number,
  scrollHeight: number,
  threshold = CONVERSATION_LOAD_MORE_THRESHOLD
): boolean {
  return scrollTop + clientHeight >= scrollHeight - threshold;
}

/**
 * 会话列表分页状态：按页聚合追加、按 id 去重、本地增删与总数联动。
 * 纯逻辑对象，可在控制器中用 reactive 包装；方法经 this 访问状态以保持响应式追踪。
 */
export function createConversationListStore(options: ConversationListStoreOptions) {
  const pageSize = options.pageSize ?? CONVERSATION_PAGE_SIZE;
  let generation = 0;
  let stallSkip = 0;

  return {
    items: [] as Api.AI.Conversation[],
    total: 0,
    loading: false,
    error: false,
    exhausted: false,
    loaded: false,

    get done(): boolean {
      return this.exhausted || (this.loaded && this.items.length >= this.total);
    },

    async loadMore(): Promise<void> {
      if (this.loading || this.done) return;
      const requestGeneration = generation;
      const page = Math.floor(this.items.length / pageSize) + 1 + stallSkip;
      this.loading = true;
      this.error = false;
      let result: ConversationPageResult | null = null;
      try {
        result = await options.fetchPage(page, pageSize);
      } catch {
        result = null;
      }
      if (requestGeneration !== generation) return;
      this.loading = false;
      if (!result) {
        this.error = true;
        return;
      }
      this.loaded = true;
      const pageItems = result.items || [];
      this.total = result.total ?? (page - 1) * pageSize + pageItems.length;
      const known = new Set(this.items.map(item => item.id));
      const appended: Api.AI.Conversation[] = [];
      for (const item of pageItems) {
        if (known.has(item.id)) continue;
        known.add(item.id);
        appended.push(item);
      }
      if (pageItems.length < pageSize) {
        this.exhausted = true;
      } else if (appended.length === 0) {
        stallSkip += 1;
      } else {
        stallSkip = 0;
      }
      if (appended.length > 0) {
        this.items = [...this.items, ...appended];
      }
    },

    /** 新建 / 恢复等本地置顶：不重复计数、不产生重复条目 */
    prepend(item: Api.AI.Conversation): void {
      const exists = this.items.some(existing => existing.id === item.id);
      this.items = [item, ...this.items.filter(existing => existing.id !== item.id)];
      if (!exists) this.total += 1;
    },

    /** 异步标题更新按 ID 合并到当前已加载页，不改变列表顺序。 */
    update(item: Api.AI.Conversation): void {
      const index = this.items.findIndex(existing => existing.id === item.id);
      if (index < 0) return;
      this.items = this.items.map(existing => (existing.id === item.id ? { ...existing, ...item } : existing));
    },

    /** 归档 / 移出：仅当条目确实已加载时递减总数 */
    remove(id: string): void {
      const next = this.items.filter(item => item.id !== id);
      if (next.length === this.items.length) return;
      this.items = next;
      this.total = Math.max(0, this.total - 1);
    },

    reset(): void {
      generation += 1;
      stallSkip = 0;
      this.items = [];
      this.total = 0;
      this.loading = false;
      this.error = false;
      this.exhausted = false;
      this.loaded = false;
    }
  };
}

export type ConversationListStore = ReturnType<typeof createConversationListStore>;
