# Eino 升级指引

当前锁定版本以 `platform/go.mod`、`platform/go.sum` 为准：`github.com/cloudwego/eino v0.10.0-alpha.35`，`eino-ext/components/model/claude v0.1.25`，`eino-ext/components/model/openai v0.1.13`；Go 要求 `1.25.6`。Eino 仍为 0.x，升级可能带来破坏性 API 变化。一次 PR 只升级一组兼容的 Eino/eino-ext 版本，保持精确版本与校验和；不使用 `@latest` 或无界升级。

## 升级步骤

1. 从最新 `main` 建分支，记录目标版本及 Eino/eino-ext release notes。核对 ADK `TurnLoop`、`ChatModelAgent`、Runner 流事件、Middleware、`CheckPointStore`、模型组件和回调的变化；评估三种供应商协议的兼容性。
2. 在 `platform/` 用目标版本执行 `go get github.com/cloudwego/eino@<版本> ...`，让 Go 更新 `go.mod`/`go.sum`；执行 `go mod tidy`、`go mod verify`。检查 diff，避免无关依赖漂移。
3. 先只修改 `framework/einoadapter` 及其子包以适配 Eino API。对外仍维持 `ChatModel`、`RuntimeModel`、`MiddlewareConfig`、`RunAgentTurn` 等平台契约；如平台契约确需变更，单独说明原因、调用方迁移和兼容窗口。业务模块不得新增 Eino 直接 import。
4. 在 `platform/` 执行 `go build ./...`、`go test ./tests -run 'TestEino|TestAIModel|TestAIConversation|TestAIMemory|TestMemory|TestNativeMemory'`、`go test ./...`。重点核对三协议 fake 流、模型 Usage/Invocation、结构化输出、工具调用配对、摘要回退、记忆视图、取消/确认恢复、SSE sequence/终态和架构 import 门禁。需要 PostgreSQL 的用例按 `platform/tests/README.md` 的 `AINP_TEST_DATABASE_DSN` 显式启用；真实模型也只按该文件的 `AINP_TEST_LLM_*` 配置运行。
5. 在具备运行环境时按 [交付验收](eino-acceptance.md) 冒烟 API/SSE，核对前端 Workspace 与 Builder Preview；更新版本号、实际变化及受影响行为的文档，再提交 PR。破坏性差异和未验证项写入 PR，待自动与人工评审通过后合入。

回退时将 `go.mod`、`go.sum` 和对应隔离层改动一起还原到上一个已验证提交，不混用新旧 API。迁移、模型调用事实和 Session 数据不能通过降级依赖自动回滚，涉及持久化格式时须另写迁移与回滚方案。

#292 获准使用上述预发布版。正式版升级另行核验。涉及记忆适配时同时检查原生主题选择、暂存提案、Dream 只读规划、七个条件工具和 Job 幂等。下游移除旧 `MiddlewareConfig.NativeMemory` 配置，改接统一召回。0111 的账号水位及回退边界见[记忆运行时](../development/ai-memory-runtime.md)。
