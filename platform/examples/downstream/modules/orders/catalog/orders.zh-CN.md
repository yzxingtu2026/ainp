---
menu_id: example.orders
version: 1.0.0
locale: zh-CN
use_cases:
  - 查看订单
  - 批量创建订单
permission_refs:
  - orders:read
---

# 订单

使用订单页查看当前租户订单。批量创建需要 `orders:create` 权限，通过 `tool.search` 查找 `orders.batch_create` 并加载 Schema。

调用时提供 `items` 数组，每项包含 `reference`。例如 `{"items":[{"reference":"example-001"},{"reference":"example-002"}]}`。写入按统一风险策略确认，成功结果包含 `created_count` 和按输入顺序返回的 `items`。
