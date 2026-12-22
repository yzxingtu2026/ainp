# #342 语音与音频指令验收

## 编码自检

在 `platform/` 使用 Go 1.25.6（Go 自动工具链可用），运行：

```sh
go test ./tests -run 'TestAudioInstruction|TestAssistantAudio|TestWorkflowAudio|TestWorkflowVisualSchema' -count=1 -v
go build ./...
go test ./... -count=1
```

离线测试使用本地 HTTP fixture，覆盖百炼新协议、旧协议 qwen-audio 前缀兼容、旧 Qwen3-TTS 忽略，以及 Ark speech/audio 两条路由。断言指令载荷位置、内容原样、空值省略、600 Unicode 字符边界和无效 UTF-8 在网络调用前失败。工作流覆盖按协议隐藏/开放、字面量/绑定与执行透传；助手覆盖 Schema、HTTP、wait/detached 载荷、Worker 和恢复不重付费。图像/视频 Schema 哈希保持兼容。

在 `frontend/` 使用 Node 22、pnpm 10.5，运行 `pnpm install --frozen-lockfile && pnpm typecheck`。表单复用现有生成参数投影及多行输入，读取 JSON Schema `maxLength`。

## 审查负责的环境验收

缺少配置显示 SKIP，不能算通过。变量沿用 tests/README.md，未新增变量。保存脱敏命令、版本、通过/失败/未验证及安全的 Invocation/Run/附件 ID；不要记录指令正文、Key、签名 URL、原始供应商错误。

1. 隔离 PostgreSQL + pgvector：设置 `AINP_TEST_DATABASE_DSN`，执行 `go test ./tests -run '^Test(AudioInvocationPostgres|BailianQwenAudioTTSRoutingPostgres|WorkflowAudioIntegration|AssistantAudioDeliveryPostgres)$' -count=1 -v`。工作流另需 `AINP_TEST_REDIS_ADDR`。断言新旧路由指令到达 wire、计量持久化与同事务 finished 事件，指令不进入账本/Outbox。
2. 真实供应商：沿用 `AINP_TEST_VIDEO_BAILIAN_BASE_URL/API_KEY` 和 `AINP_TEST_VIDEO_ARK_BASE_URL/API_KEY`，执行 `go test ./tests -run '^TestLiveAudioInstructionPostgres$' -count=1 -v -timeout 20m`。百炼固定本工单 Qwen-Audio 模型；Ark 固定现有音频模型。任何非成功响应保留失败，不因文档缺字段改成 skip。核对返回音频、实际计量、附件可读。基线和带指令的百炼音频逐个试听，记录方言/情感/语速的可听差异；自动化只验证链路与计量，不能替代听感。
3. API + 独立 Worker + Outbox + Redis + 存储部署，使用真实登录、真实供应商。分别用工作流语音节点和助手工具完成一次带 instruction 合成（选支持的 Alias），并补音频节点/工具一轮。工作流验证 arguments 字面量、mapping 字符串绑定；助手验证 wait 与 async=true，从确认到任务持久化、Worker 执行、附件播放。重启 Worker 后按现有不重放策略验证只恢复已有附件，无重复付费。
4. 浏览器验证编辑器只对支持模型显示多行指令框、600 字符边界；切到旧 Qwen3-TTS 不显示，残留值可清除且服务端拒绝。助手选旧模型带正常指令仍生成。核对确认、节点错误、日志、审计、Invocation 和 finished 事件均不回显指令；用户内容存储遵循现有任务/会话/图配置策略。
5. 执行完整后端回归、前端 CI，并在相同模型/网络条件对照有无指令的延迟、计费和生成成功率。记录供应商报告计量，不推算 token 或费用。特别保留方舟 `instructions` 是否接受/生效的证据：2026-12-22 指定官方文档当前未列该字段，本次 wire 映射依据 Issue 明确要求。

## 升级与回退

无数据库迁移/环境变量变更。API/Worker 配套升级。回退前停止新任务、等待带 instruction 的任务收尾、从工作流 arguments/mapping 移除 instruction，再回退应用；不删除历史附件、消息和计量记录。契约和官方文档核对见 `docs/development/ai-model-providers.md` 的语音指令章节。
