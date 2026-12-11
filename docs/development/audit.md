# 审计日志规范（最小集）

Agent 只读要点：`.agents/rules/audit.md`。本文档定义审计与运行日志的边界，以及 Phase 1 字段最小集。

## 目标

- 回答：谁、在哪个租户、对哪个 Action、结果如何。
- 与 `logging`、`auth-context`、`action-metadata`（`meta.audit`）对齐。
- 不替代排障用的运行日志。

## 与运行日志分工

| | 运行日志 | 审计 |
|--|----------|------|
| 用途 | 排障、观测 | 合规、追责、安全追溯 |
| 落点 | stdout / 采集 | DB 或专用存储（可查询、保留策略） |
| 内容 | 可含 debug、耗时、错误栈（脱敏后） | 稳定业务事实，字段固定 |

禁止用 `Info` 日志冒充审计。

MCP OAuth 注册、授权、换 Token、Refresh、撤销、逐次确认和后续 Action 调用必须写安全事件/审计事实；Action 调用记录 `actor_type/client=mcp`、`mcp_client_id`、`mcp_grant_id`、tenant/actor、request/trace、Action、permission、结果与 replay。待确认 Action 使用 `result=failure` 和安全摘要表达未执行，批准/拒绝与 Grant 撤销记录独立治理事件。Code、Token、确认恢复凭证、PKCE verifier、Cookie、完整参数及原始结果不得进入日志或审计摘要。

## 何时写入

- Action 的 `meta.audit == true` 时，在 **Action 执行链统一写入**（成功与失败都写）。
- 写操作建议默认 `audit=true`；只读 list/get 可 `false`。
- 鉴权失败（已能识别身份或至少有 request）：建议记一条 `result=failure`，便于审计「谁试图做什么」。
- 业务 Handler **禁止**自行插入审计表；只通过框架 Audit API。

## 字段最小集（必填）

| 字段 | 类型 | 说明 |
|------|------|------|
| `id` | string | 审计记录唯一 ID |
| `occurred_at` | time | 发生时间，存 UTC |
| `tenant_id` | string | 租户；System 操作可空或平台约定值，须可区分 |
| `actor_id` | string | 操作发起者；系统任务可空 |
| `actor_type` | string | `account` / `system` / `agent` / `job` / `mcp` / `workflow` |
| `action_id` | string | 如 `purchase.order_create` |
| `result` | string | `success` / `failure` |
| `request_id` | string | 与 API 信封、运行日志关联 |

Agent 代表认证主体执行 Action 时，`actor_id` 保留责任与授权归属账号，`actor_type=agent`、`client=agent`。审计同时保存服务端生成的 `trace_id`、`agent_run_id` 与 `tool_invocation_id`，用于从审计详情定位 Run、工具调用和运行日志；这些关联字段不得来自模型参数或 Tool Arguments。

## 强烈建议（Phase 1 建议具备）

| 字段 | 说明 |
|------|------|
| `permission` | 实际校验的权限码（通常 = `action_id`） |
| `error_code` | 失败时的业务错误码；成功为空 |
| `resource_type` | 如 `purchase_order` |
| `resource_id` | 业务主键 |
| `client` | `web` / `mcp` / `agent` / `job` / `workflow` |
| `summary` | 短句摘要，无密钥与大段敏感正文 |
| `trace_id` | 跨请求、Run、ToolInvocation 与日志的稳定追踪 ID |
| `agent_run_id` | 发起本次 Action 的 Agent Run；非 Agent 调用为空 |
| `tool_invocation_id` | 发起本次 Action 的 ToolInvocation；非工具调用为空 |

## 禁止写入审计的内容

- 密码、Token、Authorization 全量
- 完整 Request/Response Body、Prompt/Tool 全文
- 完整 Tool Arguments、模型响应与工具结果
- Stack trace、SQL 原文

上述走运行日志并按 `logging.md` 脱敏/截断。

## 与 AuthContext 的关系

审计字段从执行时的 `AuthContext` 与 Action 结果填充，不信任客户端上报的「审计内容」。Service 在确认受租户约束的资源后，可设置 `AuditResourceType`、`AuditResourceID` 与不含敏感信息的 `AuditSummary`；Action 执行链在成功或失败时统一写入 Recorder，Handler 不得直接插入审计表。

## 保留与查询（原则）

- 租户侧只读查询统一经 `system.audit_log_list/get`，保持 `permission` 模式；查询行为本身 `audit=true`。
- Repository/Service 必须从 AuthContext 构造 TenantDB，并通过 TenantRaw 固定查询注入可信 tenant；禁止请求参数切换租户或手写 ORM tenant 条件，跨租户详情统一返回不存在。
- 列表默认最近 24 小时，最大跨度 31 天，默认倒序，分页上限 100；须支持用户名/用户昵称模糊查询，以及 `action_id`、`actor_type`、`result`、资源、`request_id`、`client` 筛选；不以用户 ID 作为筛选条件。
- 查询响应只包含审计稳定字段与操作人辅助名称；账号不存在时保留并展示原始 `actor_id`。
- 审计数据只读，不提供修改、删除、补录或重放 Action。高频普通 list/get、轮询、未读数默认 `audit=false`。
- 当前不开放运行日志中心 Action、权限和菜单；未来恢复时，来源列表、查询和详情均属安全敏感读取，必须 `audit=true`，运行日志仍由外部 Provider 查询，不进入 `audit_logs`。
- 保留周期与归档策略后续在运维/合规文档中定；实现上预留按租户清理的能力。

## 检查清单

- [ ] `meta.audit=true` 的 Action 有统一审计写入
- [ ] 最小集字段齐全；失败含 `result=failure`
- [ ] 无敏感大字段；未用 Logger 冒充审计
- [ ] 业务代码未直接写审计表
- [ ] resource_type/resource_id 来自服务端已校验资源，不信任客户端原值
- [ ] 查询强制租户范围、有限时间跨度和分页上限，且不泄露跨租户记录存在性

## 变更

调整字段或写入时机时，同步更新本文档与 `.agents/rules/audit.md`，并 `agent-rules sync`。
