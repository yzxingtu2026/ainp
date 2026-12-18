# Issue #292：Eino 版本与记忆存储边界

## 版本核验（2026-12-18）

在 `platform/` 执行 `go list -m -json github.com/cloudwego/eino@v0.10.0` 返回 `invalid version: unknown revision v0.10.0`。`go list -m -versions github.com/cloudwego/eino` 的最新 0.10 标签为 `v0.10.0-alpha.35`，没有正式 `v0.10.0`。负责人在 Issue #292 评论 17800 明确授权本次改用 `v0.10.0-alpha.35`，正式版发布后另单升级。本分支因此将 Eino 锁定到该预发布版。`go.mod` 要求 Go 1.25.6；alpha.35 的 `go.mod` 声明 Go 1.18，不能据此推断正式版及配套 eino-ext 的要求。

现有 `eino-ext/components/model/claude v0.1.26` 使用 alpha.35 已删除的 `CacheWriteTokens` 字段，编译失败；与 alpha.35 可编译的版本为 `v0.1.25`。`eino-ext/components/model/openai v0.1.13` 和 `eino-ext/libs/acl/openai v0.1.17` 保持原锁定版本。`go mod verify` 和 `go build ./...` 已通过。alpha.35 发布于 2026-09-20，而原 `v0.9.23` 发布于 2026-11-09；升级版本号不能代替运行时回归。正式版发布后应重新核验配套扩展、Go 要求、校验和与变更 API。

alpha.35 的 ADK 默认 `GenModelInput` 会去掉输入开头的一个 system message，当作旧 Session 的指令。本平台每轮从持久化事实重新构造输入，开头的 system message 可能是本轮可信附件清单。`framework/einoadapter/runtime_turn.go` 因此使用显式 `GenModelInput`，先放当前 Agent 指令，再保留所有 canonical 输入消息；恢复后页面截图的工具调用/结果配对和图像请求测试已通过。

升级回退的依赖基线为 `eino v0.9.23`、`claude v0.1.26`、`openai v0.1.13`、`acl/openai v0.1.17`。恢复 `go.mod`/`go.sum` 与适配器代码后执行相同回归。数据库迁移须另行验证前向与回退；不得以代码回退代替存量数据处理。Eino 仍只允许在 `framework/einoadapter` 直接导入。

## 已固定的平台契约

`framework/aimemory/autonomy.go` 定义与 Eino 解耦的接口和数据形状：

- `Namespace` 以租户和用户为必填维度，Agent、项目和组织为附加维度。组织仅预留；任何维度都不暗示共享。`NamespaceAuthorizer` 负责从服务端身份解析并在每次操作实时检查 Agent/项目授权。调用者传入的 ID 只能用作选择条件，不能作为授权凭证。
- `ValidatePath` 只接受命名空间内的相对 POSIX Markdown 路径，拒绝绝对路径、`..`、反斜杠和非规范路径。`MEMORY.md` 是索引投影；主题正文是独立文件。未来 Backend 必须在所有读写入口调用此校验，并限制大小、文件数和结果页数。
- `TopicWriteRequest` 和 `EditRequest` 携带预期 revision 与幂等键；`File`、`Topic` 和 `Change` 携带 revision/hash。未来 PostgreSQL 实现应在同一事务内用 revision 条件更新主题、追加不可变变更记录、更新可重建索引。重复幂等键必须返回原结果，过期 revision 必须报冲突；索引不能成为另一套事实源。
- `Coordinator` 固定跨 Worker 的租约、游标接口；释放租约须比对 owner token，游标只能单调前进。后续完整 Run 提取、遗忘水位和 Dream 调度共用该边界，不复用进程内锁。

alpha.35 的原生 AutoMemory 接口位于 `adk/middlewares/automemory`，接受 `MemoryDirectory`、`MemoryBackend`、`Read`、`Write` 和 `Coordination`。其 Backend 使用文件式 `Read`/`GlobInfo`/`Write`/`Edit`，默认 Coordinator 是进程内实现。Dream 位于 `adk/middlewares/automemory/dream`，`Run` 可手动调用，`New` 可自动调度；默认调度 Store 同样只在进程内。生产适配必须让 Eino 的文件操作落到 PostgreSQL 主题变更事务，并将 Coordinator 与 Dream Store 映射到跨 Worker 持久化状态。不能把 `MemoryDirectory` 当作本地磁盘目录使用，也不能使用这些进程内默认值作为生产交付。

当前分支交付纯契约、路径/命名空间测试及依赖版本切换。PostgreSQL Backend、迁移、真实授权、跨 Worker 协调实现、Eino 原生读写与 Dream 调用、旧审批规则调整及三协议回归均未实现或未验收，不能把本分支当作 Issue #292 的完成交付。

## 后续文件归属

| 范围 | 文件位置 | 责任 |
| --- | --- | --- |
| 平台稳定契约 | `platform/framework/aimemory/` | Namespace、Backend、变更、租约、游标及错误语义 |
| Eino 版本适配 | `platform/framework/einoadapter/` | ADK Runner、TurnLoop、ChatModelAgent、Middleware、SessionStore、CheckPoint、AutoMemory 与 Dream 适配 |
| PostgreSQL 实现 | `platform/modules/ai/memory/` | 可信命名空间解析、授权、主题变更、索引投影和协调服务 |
| 数据库结构 | `platform/migrations/` 与 `platform/migrations/down/` | 租户复合约束、唯一键、索引、可验证回退 |
| 验收 | `platform/tests/` | 隔离 PostgreSQL、多 Worker、授权撤销、原生调用与流式回归 |

不得在 `framework/aimemory`、对话模块或其他业务包中直接导入 Eino。现有 `ai_memory_items` 仍是线上记忆事实；引入主题存储前必须明确迁移/投影关系，避免新旧链路双写出两套事实。
