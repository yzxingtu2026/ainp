# 列表查询、分页与筛选规范

Agent 只读要点：`.agents/rules/list-query.md`。

## 固定协议

请求固定使用 `page` / `page_size`，可选单列排序使用 `sort_by` / `sort_dir`；响应固定使用 `items` / `total` / `page` / `page_size`。默认 `page=1`、`page_size=20`，最大 `page_size=100`，只在 `framework/pagination` 维护。`sort_by` 为空时保持模块默认排序；非空且 `sort_dir` 为空时默认升序，方向只允许 `asc` / `desc`。禁止新增 `records`、`rows`、`list`、`current`、`size` 等平行协议。

## 后端职责

- 领域 List DTO 嵌入 `pagination.Request`，通过 `action.JSON[T]` 执行 Decode、Normalize 和验证。
- Service/Repository 只接收强类型查询；空字符串表示不启用可选筛选，模块可明确额外默认语义。
- 枚举筛选必须校验。排序字段由 List DTO 的 `Validate` 调用 `pagination.ValidateSort` 检查，非法字段或方向返回统一参数错误。声明 `pagination.SortWhitelist` 映射公开字段名到代码常量 SQL 列表达式；GORM 查询使用 `pagination.ApplySort` scope，租户受控 Raw 查询使用 `pagination.OrderClause`，只拼接白名单片段。两者都在启用排序时追加唯一主键作为稳定次序。
- 禁止任意字段、任意操作符或原始 SQL Filter DSL；tenant scope 由 TenantDB/GuardedDatabase 与 Callback 强制，列表 DTO 不接收 tenant。
- 返回 `pagination.Result[T]`；分页类型不依赖 Gin，也不负责 HTTP 输出。

## 前端职责

- 公共表格 Hook 内部可使用 Naive UI 的 `page/pageSize`，通过 `toListPageQuery` 转换为 API 字段。
- `defaultTransform` 统一消费 `items/total/page/page_size`。
- 业务列可声明 `sortField`（API 字段名）；`useTableSort` / `useNaivePaginatedTable` 自动配置 Naive DataTable 的远程 sorter 与受控 `sortOrder`，将点击产生的升序、降序、取消状态转为 `sort_by` / `sort_dir`。页面给 `NDataTable` 设置 `remote` 并绑定 `@update:sorter`；排序变化回第一页，取消时不发送排序参数。
- 筛选提交、重置及页大小变化后回到第一页；请求失败时结束 loading，由统一请求层展示错误。
- `defineTableFilters<Query>` 只描述搜索框、CodeSet 下拉和日期范围等控件及序列化，不承载数据库字段、权限或 SQL 操作符。

## 当前迁移范围

用户、角色、附件、任务运行、Outbox、通知投递和我的通知已统一使用本协议。非分页的简单选项列表不强制包装分页结果。

## 防回退

后端测试扫描业务模块，阻止重新引入 `json:"current"` 或 `"records":` 分页协议；租户数据架构门禁另行阻止裸 DB、手写 tenant 条件和未登记 Raw。新增列表还需覆盖默认值、上限、枚举筛选、空筛选和跨租户不可见。
