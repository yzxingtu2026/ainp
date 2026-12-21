# #331 语音与音频验收

## 轻量检查

在 platform 使用 Go 1.25.6，执行 `go build ./...` 及 `go test ./tests -count=1 -v -run '^Test(AssistantAudio|AudioProviderWireAndDownload|AudioRejectionsAndLimits|SystemOperationsContract|ToolPermissionModeMatrix)'`。核对 HTTP 测试使用本地签发的测试身份、模拟生成服务，覆盖明确授权、未授权、跨租户输入、别名选择及结果最小集。缺库跳过的用例单列。

在 frontend 使用 Node 22 和 pnpm 10.5，执行 `pnpm install --frozen-lockfile && pnpm typecheck && pnpm test:attachment-preview && pnpm test:composer && pnpm build`。核对原生播放器、时长和无权限或版本过期兜底、Blob 释放、历史图片和视频。

## 隔离环境验收

1. 依照 tests/README.md 配置 PostgreSQL 17+、pgvector 和 Redis，设置 `AINP_TEST_DATABASE_DSN`、`AINP_TEST_REDIS_ADDR`。执行 `go test ./tests -count=1 -v -run '^Test(AssistantAudioDeliveryPostgres|AudioAttachmentPostgres|AgentRunConfirmationDecisionResumesModelPostgres|BackgroundTaskRunDeliveryAcrossWorkerProcessesPostgres|ExposedActionOutputContracts)$'`。核对等待水位只放行同 Run 已完成任务、重复投递只产生一条消息、错 revision 与跨用户及跨租户拒绝。另执行 `go test ./...` 和前端完整 CI。
2. 真实调用会计费。按 audio-generation-330.md 复用百炼和方舟测试配置，执行 `go test ./tests -count=1 -timeout 15m -v -run '^TestLiveAudioGenerationPostgres$'`。隔离部署启用 API、Outbox、独立 AI Worker、存储和可用的聊天模型。租户中配置 speech、audio 部署及两个默认 Alias。用真实登录会话驱动 Run，不能用 dev token。
3. 在询问模式说「请用百炼 Cherry 把这句话合成语音：欢迎参加演示」，拒绝一次核对没有计费调用，再批准一次。检查 wait 任务、工具结果、唯一 generated-audio 消息、卡片与实际声音。刷新并在侧边栏和工作台重播。无附件管理权限的原用户也应能播放。
4. 说「后台生成一段 30 秒轻音乐」。检查 detached 回执、可继续对话、终态站内通知、唯一音频附件消息及后续 Run。记录从确认到回执、从回执到附件可播放的耗时。在附件已落库后重投任务，核对 Invocation 数不增加。
5. 故意指定不存在的预置音色，检查失败轨迹中的供应商音色链接，无原始上游响应。检查 WAV、MP3、支持 Opus 的浏览器、超过 50 MiB 的手动下载以及原图和视频播放。
6. 按 docs/development/ai-conversations.md 的 HTTP 示例直调两个 Action。验证缺少授权、false、无权限、缺幂等键均不收费。同键同参只生成一次，用返回的 ID 下载并核对 revision，跨租户同一 ID 应拒绝。保留脱敏的 Run/任务编号、耗时、轨迹及截图，跳过项不计通过。
