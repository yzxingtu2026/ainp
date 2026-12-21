# #330 语音合成与音频生成验收

从 `platform/` 执行，使用 go.mod 指定的 Go 版本。

1. 运行 `go test ./tests -count=1 -v -run '^TestAudio(Protocols|Provider|Rejections|Download|Tenant|Ark)'`。本地 TLS 服务核对两套协议的地址、请求、下载、音色说明、输入边界和计量，另测不安全地址、文件上限、MIME、格式及上游 401。
2. 仅使用隔离 PostgreSQL 17+ 和 pgvector，将 `AINP_TEST_DATABASE_DSN` 配为可建临时 schema 的测试库。运行 `go test ./tests -count=1 -v -run '^Test(Audio(Migration|Invocation|Attachment)Postgres|MigrationRunnerAppliesCurrentSchemaOnce|SettingListProjectsGroupsPostgres)$'`。覆盖 0013 旧 CHECK、无 CHECK 且已有视频、缺 AI 表、重复 up、回退及阻止有损回退。检查手工导入、协议固定、目录、调用账本和事件、附件重放与越权拒绝。
3. 真实调用会计费。沿用测试工作流的 `AINP_TEST_VIDEO_BAILIAN_BASE_URL` / `AINP_TEST_VIDEO_BAILIAN_API_KEY` 和 `AINP_TEST_VIDEO_ARK_BASE_URL` / `AINP_TEST_VIDEO_ARK_API_KEY`，分别需有 qwen3-tts-flash、doubao-seed-audio-1-5-261128 权限。使用上一步隔离库，运行 `go test ./tests -count=1 -timeout 15m -v -run '^TestLiveAudioGenerationPostgres$'`。两个子用例各通过 Host 的公共方法发起一次生成，保存到临时对象存储并以 owner 身份逐字节读回。记录 Invocation ID、MIME、字节数、字符数或毫秒数、耗时与回读结果。缺配置会跳过，逐个核对两项结果，不记录凭证、正文或临时地址。
4. 在完整审查环境按 [测试说明](README.md) 执行 `go test ./... -count=1`、CI 门禁及既有图像、视频、聊天回归。勿连接开发库。
