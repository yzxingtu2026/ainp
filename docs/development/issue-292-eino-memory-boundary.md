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

## 本轮实现（评论 17864）

`platform/migrations/0106_native_memory.sql` 增加命名空间、项目授权、主题 head、追加式变更、协调 KV/租约和 Dream 触达表，`down/0106_native_memory.sql` 删除这些可重建或协调表，保留 `ai_memory_items` 事实。生产回退前必须先导出 topic changes 并确认未回放的原生写入；回退会让原生主题入口不可用，但不会清空用户记忆事实。依赖回退基线仍见上文。

`modules/ai/memory.NativeBackend` 将 Eino 文件写入转换成同事务的 Item（新 revision 追加新 Item，旧 Item 标记 superseded）、Version、Evidence、主题 head、变更日志和安全 Outbox 事件。主题 head 与 `MEMORY.md` 都是投影，旧 active normal Item 可按 `legacy/<id>.md` 懒生成主题指针；不复制正文为第二套事实。每个命名空间最多 200 个主题，每个主题最多 64 KiB。修复入口 `RebuildTopicHeads` 只读追加日志和当前 active Item。修改 Index 文件由适配器确认成功但不保存模型给出的索引正文，下次读取从 head 生成。

`TrustedNamespaceAuthorizer` 从已认证服务端上下文解析租户/用户，每次文件与协调操作复核 Agent enabled/可见性和项目实时授权；项目授权由 `ai_memory_project_grants` 提供，撤权后的读取即时拒绝，组织维度保持 fail-closed。项目 grant 的管理入口仍需所属项目服务接入，不允许由模型自行授予。`NativeCoordination` 在 PostgreSQL 保存跨 Worker 锁、KV、游标和 Dream 触达，释放锁比对 owner，游标只允许单调递增且校验 revision。

`framework/einoadapter` 只在适配器内导入 Eino，桥接原生 AutoMemory 的 Read/Write/Coordination 与 Dream Run/Store。正常对话启用用户自主记忆时接入原生读取；Run 完成后由已有持久化提取 Job 读取 committed 用户与助手消息，调用原生提取并持久化 `native-run:<RunID>` 水位，同一 Run 不再走旧候选提取链路。该 Job 记录会话触达并经数据库 Dream Store 做至少五个会话、24 小时间隔及跨 Worker 锁门禁，再调用原生 Dream。`NativeDreamMiddleware` 也提供给后续更细粒度调度入口。

隔离 PostgreSQL 用例 `TestNativeMemoryPostgresFactsIsolationAndCoordination` 覆盖原生 AutoMemory 提取、Dream 实际调用、重建、revision 冲突、跨 Worker 锁和游标、跨用户/Agent/项目撤权以及迁移回退。此用例在临时本机 PostgreSQL 16 上实测通过；CI 中只有配置 `AINP_TEST_DATABASE_DSN` 才运行。原 Issue 所要求的三协议真端点长对话、确认恢复、SSE 与多 Worker 压力回归仍须审查流水线复测，不可从本用例推断通过。

## 后续文件归属

| 范围 | 文件位置 | 责任 |
| --- | --- | --- |
| 平台稳定契约 | `platform/framework/aimemory/` | Namespace、Backend、变更、租约、游标及错误语义 |
| Eino 版本适配 | `platform/framework/einoadapter/` | ADK Runner、TurnLoop、ChatModelAgent、Middleware、SessionStore、CheckPoint、AutoMemory 与 Dream 适配 |
| PostgreSQL 实现 | `platform/modules/ai/memory/` | 可信命名空间解析、授权、主题变更、索引投影和协调服务 |
| 数据库结构 | `platform/migrations/` 与 `platform/migrations/down/` | 租户复合约束、唯一键、索引、可验证回退 |
| 验收 | `platform/tests/` | 隔离 PostgreSQL、多 Worker、授权撤销、原生调用与流式回归 |

不得在 `framework/aimemory`、对话模块或其他业务包中直接导入 Eino。现有 `ai_memory_items` 仍是线上记忆事实；引入主题存储前必须明确迁移/投影关系，避免新旧链路双写出两套事实。
