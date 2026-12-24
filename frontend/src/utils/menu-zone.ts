/**
 * 菜单 zone 契约（与后端 menu.Registry 对齐）：
 * 跨组排序 = zone rank 优先，区内再按注册 Order；前端不硬编码组名与组顺序。
 */
export const MENU_ZONE_RANK: Record<UnionKey.MenuZone, number> = {
  overview: 0,
  business: 1,
  platform: 2,
  demo: 3
};

export function normalizeMenuZone(zone?: string | null): UnionKey.MenuZone {
  if (zone && zone in MENU_ZONE_RANK) {
    return zone as UnionKey.MenuZone;
  }
  return 'business';
}

export function menuZoneRank(zone?: string | null): number {
  return MENU_ZONE_RANK[normalizeMenuZone(zone)];
}

/** zone rank → Order 比较器；zone 缺省按 business 处理 */
export function compareByZoneOrder(
  a: { zone?: string | null; order?: number | null },
  b: { zone?: string | null; order?: number | null }
): number {
  return menuZoneRank(a.zone) - menuZoneRank(b.zone) || (Number(a.order) || 0) - (Number(b.order) || 0);
}

/** 路由侧比较器：读取 meta.zone / meta.order */
export function compareRoutesByZoneOrder(
  a: { meta?: { zone?: UnionKey.MenuZone | null; order?: number | null } },
  b: { meta?: { zone?: UnionKey.MenuZone | null; order?: number | null } }
): number {
  return compareByZoneOrder({ zone: a.meta?.zone, order: a.meta?.order }, { zone: b.meta?.zone, order: b.meta?.order });
}
