# Issue #6 Eino ADK PoC

运行：从 `platform/` 执行 `go test ./tests/poc -v`。离线用例覆盖流式工具循环、第二轮对话、Responses API SSE fake、摘要触发/重试/备用模型、原始用户消息保留、工具结果缩减和中断/检查点恢复。

真实供应商测试只读取两组环境变量；缺任一变量时对应子用例跳过：

- OpenAI 兼容（`/v1/chat/completions`）：`AINP_TEST_LLM_BASE_URL`、`AINP_TEST_LLM_MODEL`、`AINP_TEST_LLM_API_KEY`。
- Anthropic（`/v1/messages`）：`AINP_TEST_LLM_RESPONSES_BASE_URL`、`AINP_TEST_LLM_RESPONSES_MODEL`、`AINP_TEST_LLM_RESPONSES_API_KEY`。第二组虽含 `RESPONSES` 字样，实际是 Anthropic 协议。

`/v1/responses` 暂无真实供应商，使用 `httptest` 验证适配器的流式文本及工具调用。PoC 的 Eino 导入和薄适配器位于 `framework/einoadapter`，以遵守 #5 的导入边界。测试不启动数据库，也不会输出密钥。

Postgres CheckPointStore 的临时建表建议见 `checkpoint.sql`；适配层的 `PostgresPoCCheckpoint` 使用 `(tenant_id, run_id, checkpoint_id)` 读取与 upsert 原始 checkpoint 字节。当前仅通过内存存储验证 ADK 的中断恢复契约，Postgres 行为需在具备数据库的工作流中验证。
