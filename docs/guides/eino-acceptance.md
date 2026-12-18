# Eino 重构交付验收（Issue #19）

## 无数据库的代码门禁

在有 Go 1.25.6 工具链的环境执行：

```bash
cd platform
go mod verify
go build ./...
go test ./tests -run 'TestEino|TestAIModel|TestAIConversation|TestAIMemory|TestMemory|TestNativeMemory' -count=1
go test ./...
```

数据库集成测试与真实模型回归按 `platform/tests/README.md` 显式配置。这里的 Go 用例覆盖协议 fake、Eino 适配边界、长任务与摘要行为；它们不能代替运行中的 HTTP 冒烟。

## API 与 SSE 冒烟

当前前端是 Vue SPA，没有服务端渲染（SSR）入口。Issue 中的“API/SSR 冒烟”若指实时输出，应按现有 SSE 入口验收。下列步骤在已经部署、拥有测试租户和有效用户令牌的环境执行，无需本地启动数据库或浏览器；令牌只放环境变量，不写入文档、日志或仓库。

1. `GET /healthz` 检查响应信封的 `data.status` 与版本；`degraded` 时先检查服务依赖。
2. 在同一租户用 Action API 建立 `workspace` Conversation、提交 user Message（`Idempotency-Key`），调用 `POST /api/v1/ai/agent-runs/start`。核对返回的 Run ID、状态及会话固定 Agent Version。具体请求字段以 `platform/modules/ai/conversation/service.go`、`runtime_service.go` 的 DTO 为准。
3. 以相同用户授权对 `POST /api/v1/ai/agent-runs/subscribe` 提交 `{"id":"<run-id>","after_sequence":0,"limit":200}`，检查 `Content-Type: text/event-stream`；模型输出期间逐帧收到 `run.delta`，`sequence` 单调且没有空洞，最终收到一次终态事件。前端实现使用带 Authorization 的 POST fetch，见 `frontend/src/service/ai-run-stream.ts`。
4. 调用 `POST /api/v1/ai/agent-runs/events` 用上次序号分页重放，确认无重复和丢失；断开订阅再用 `after_sequence` 重连；用 Run `get` 和 Conversation 消息列表核对最终 assistant Message 只写一次，文本与增量聚合一致。触发一个工具调用与一条需要确认的操作时，还应验证 Step、Tool Result、暂停及恢复的顺序。
5. 前端人工验收由 @yangmingfeng 在本地完成：Workspace 和 Builder Preview 的逐字显示、断线恢复、工具确认、错误/取消终态、刷新后历史消息与移动端布局。通过后在 Issue 留下结论，再关闭 Issue 与里程碑。

没有部署实例、Go 工具链或测试租户时，需在 PR 明确记录未运行的项，交由具备环境的审查方执行；不能把静态代码检查写成 API/SSE 冒烟已通过。自动审查也不能替代 @yangmingfeng 的前端验收。

## 六单自主记忆验收

执行 [Memory Evaluation Suite](../../platform/tests/memory-evaluation.md) 和其中的十项手验。将三个协议的供应商实测与本地 SSE 替身分列。数据库与多进程、真实模型、浏览器验收由审查执行。质量分母不足、任一泄露或尚未复测的失败均不能签为通过。杨明锋负责最终产品结论。
