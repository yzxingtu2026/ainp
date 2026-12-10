# 租户运行器的节点治理

租户管理员从 AI → AI运行器签发凭据，每个节点使用独立凭据。页面先创建待领取记录，再由创建者领取一次明文。此后平台仅保存 SHA-256 摘要和掩码前缀。若领取时断网且明文已发出，请吊销原凭据并生成新密钥。

## 节点协议 v1

客户端与 Host 共用 `platform/framework/sandboxrunner`。在部署的 HTTPS API 基地址上发起 POST，请求头携带 `Authorization: Bearer <节点凭据>`。租户身份来自凭据哈希查出的有效租户。可选 `tenant_id` 用于核对绑定。服务端使用平台收包时间记录心跳。

| 路径 | 请求字段 | 成功响应的 data |
| --- | --- | --- |
| `/api/v1/sandbox-runners/declare` | `protocol_version`、`name`、`capacity`，可选字符串数组 `labels` | `runner_id`、`protocol_version` |
| `/api/v1/sandbox-runners/heartbeat` | `protocol_version`、注册返回的 `runner_id` | 同上 |

同一凭据重试注册会刷新原节点。协议版本不符、凭据无效、凭据吊销、租户不符、节点不可用分别通过信封的 `message_key` 返回 `runner.version_mismatch`、`runner.invalid_token`、`runner.revoked_token`、`runner.tenant_mismatch`、`runner.node_unavailable`。API 实例按直连来源地址限流至每分钟 600 次，HTTP 429 后应延迟重试。

## 在线状态与审计

`config.yaml` 中的 `sandbox_runner.heartbeat_ttl` 默认 `90s`，API 与 ai-worker 应使用相同设置。建议节点每 30 秒心跳一次。列表与 `App.RunnerDirectory.OnlineRunners(ctx, tenantID)` 在读取时核对期限，后者还核对调用方已认证租户。消费 `ai` 队列的独立 worker 在启动时以及每隔 `min(TTL, 30s)` 将过期行标为离线。普通心跳超时可由下次心跳恢复。强制下线的节点须换新凭据注册。吊销凭据与关联节点下线在同一事务提交。

首次成功注册与审计记录同事务写入。签发、领取、强制下线、吊销经 Action 执行链审计，记录资源 ID。平台运维助手使用现有 `system.operations` Contract 按调用者权限发现治理工具。签发工具经确认后返回待领取记录 ID，明文领取仅通过后台会话，独立于工具输出和幂等缓存。

| 权限组 | Action |
| --- | --- |
| 沙箱节点运维 | `operations.runner_list`（菜单绑定）、`operations.runner_force_offline` |
| 沙箱节点配置 | `operations.runner_token_list`、`operations.runner_token_create`、`operations.runner_token_revoke` |

管理端请求前缀为 `/api/v1/operations/runners/`。创建调用 `tokens/create`（名称、必需的 Idempotency-Key），领取调用 `tokens/issue`（记录 ID、同一创建者和创建权限）。复制的启动脚本使用节点 PATH 中已安装的 `ainp-sandbox-runner` 和 `flock`，通过进程环境提供 API 地址与凭据。同一账号重复启动时保留已有进程。节点二进制与安装包由 #114 提供。

## 验证

后端在 `platform/` 下运行 `go test -v ./tests -run '^TestSandboxRunnerGovernance$'`。设置 `AINP_TEST_DATABASE_DSN` 以使用临时 PostgreSQL schema，同时设置 `AINP_TEST_REDIS_ADDR` 以启动独立 ai-worker 子进程。测试客户端经真实 HTTP 发起声明、心跳和治理请求，并从数据库验证周期下线。前端在 `frontend/` 下运行 `pnpm test:runners` 和 `pnpm test:menu`。
