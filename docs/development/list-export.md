# 列表导出契约

## 请求与权限

列表导出复用对应 List DTO 的筛选、`sort_by` / `sort_dir` 和租户上下文，另带 `format` 与可选 `visible_columns`。`visible_columns` 只能选择服务端声明的列；传空数组拒绝，省略时使用全部声明列。客户端不能提供 tenant ID、SQL 字段或任意过滤表达式。导出 Action 的 `Permission` 必须指向列表 Action 的权限点。

账号示范使用 `POST /api/v1/system/accounts/export`（直接下载）、`POST /api/v1/system/accounts/export/async`（返回 `job_id`），以及 `POST /api/v1/system/accounts/export/options`（返回当前注册的格式和异步能力）。列表和导出共享 `accountListRequest`、`accountSortFields`、状态/角色/关键词条件及 `tenant.TenantDB`。排序与列表一样，按主键作稳定次序；导出查询通过游标而非 OFFSET 每批读取 500 行。新列表应沿用此模式，不能按请求传入的 `sort_by` 直接拼 SQL。

## 格式与列

`framework/export` 的 `Exporter` 只要求 `Format() string` 和 `Export(context.Context, io.Writer, RowIterator) error`。`app.App.Exporters` 启动时注册 CSV 和 XLSX；下游 Module 的 `Register` 可调用 `application.RegisterExporter(custom)`。重复格式注册会拒绝并阻止启动。自定义格式可额外实现 `ContentType() string`，否则响应为 `application/octet-stream`。`platform/examples/downstream/modules/orders/register.go` 给出 JSONL 示例。

列用 `ExportColumn{Header, Field, Formatter}` 一次声明，多种格式共用。Formatter 处理日期、CodeSet 和枚举展示值。CSV 使用 UTF-8 BOM；XLSX 使用 excelize `StreamWriter`，每个 sheet 最多 1,048,576 行（含表头），自动建下一 sheet。`BatchIterator` 对每次抓取设 1,000 行上限，并要求游标推进，避免一次加载全部数据。

## 同步与异步

同步 Action 返回 `action.BinaryResult`；HTTP 适配器以 RFC 5987 文件名写 `Content-Disposition`，按流写响应。写入中途失败只能中止连接，因此筛选、格式和列名须在写响应前验证。前端使用 blob 下载，携带当前筛选、排序和已勾选列。

异步由独立 Action 显式声明。账号示范把请求排到文件队列，Worker 通过同一迭代器生成临时文件，调用附件服务 `CreateGenerated` 存到 ObjectStore/MinIO，随后写 `notification.requested.v1` Outbox 事件；通知入口指向带附件 ID 的站内下载路由。Job result ref 保存附件 ID，通知事件使用 Job ID 去重。无文件任务或 Outbox 时不暴露异步选项。临时文件在任务结束后删除；业务不得直接拼对象存储 key 或绕过附件授权。

审计记录格式、筛选、排序和实际行数；同步流写结束后记录，异步任务完成后记录。下载仍经附件 `download/prepare` 授权。新增导出实现需要覆盖空结果、游标不重不漏、非法格式、BOM、XLSX 分 sheet 及租户隔离；大数据量必须保持有界批次。
