# Issue #345 验证与验收

编码自检（Go 1.25.6，仓库 `platform/`）：

```sh
go test ./tests -run '^TestWebReader' -count=1 -v
go build ./...
go vet ./framework/webreader ./modules/ai/experience/webreading
go test ./tests -run 'Test(ModulePackageArchitecture|AICapabilityDependencyGraph|SystemOperationsContract|RuntimeToolSlot|WorkflowExtensionRegistration|ProductionActionMetadataDeclaresAIClassification|AgentContractActionToolCapabilityCoverage)' -count=1 -v
cd ../frontend && corepack pnpm typecheck
```

本地 TLS wire 夹具在通过公网 URL 校验后注入测试 Transport，只访问测试服务器；生产 Transport 始终禁止 loopback。覆盖 article 去导航、GBK header/meta、full 表格/列表、自动回退、安全链接、无主动内容、UTF-8 输出预算、URL/重定向/大小/MIME/取消守卫，以及 Slot 投影和工作流 Action 调用。跳过不计通过。

审查负责以下环境验收：

1. 隔离 PostgreSQL 17+ / pgvector：运行 `go test ./tests -run '^TestWebReaderToolRuntimePostgres$' -count=1 -v`，核对真实 Scope 投影、签名 Handle 执行、结果 `untrusted`、跨租户拒绝及 Outbox/Invocation 不含响应 Cookie、请求认证头或原始上游异常。使用 `AINP_TEST_DATABASE_DSN`，沿用 `tests/README.md`。保留未跳过输出。
2. 真实网络：`AINP_TEST_WEB_READER_LIVE=1 go test ./tests -run '^TestWebReaderLivePublicPages$' -count=1 -v`。这是测试专用 opt-in，不是部署配置。分别读取百炼、方舟规范域名 docs.volcengine.com 的音色文档及阮一峰中文文章；核对正文具体段落和表格单元格，不以 HTTP 200 或导航壳文本当作验收通过。若供应商仅返回 JS 壳，记录实际静态内容与限制，不得伪报完成 JS 渲染。另用目标表格 URL 的 full 模式核对音色/模型/参数行。
3. 真实模型及浏览器：配置既有 `AINP_TEST_LLM_*` 和租户模型，打开新运营助手会话，要求“读取 https://help.aliyun.com/zh/model-studio/qwen-tts 并概括正文；表格请完整模式”。确认工具 Schema 中仅有 url/mode、返回不可信标记、模型使用资料回答且不执行页面指令。另用包含提示注入的受控公网文章测试。自定义 Agent 显式绑定工具并发布，未绑定 Agent 不投影。
4. API + Redis + 独立 Worker：两进程使用同一 Host 版本和隔离服务。创建手动触发工作流，输入 Schema 声明 `url:string`，加 `ai.web_read` 节点，`mapping.url=$input/url`、`arguments.mode=full`，结束节点映射正文与不可信字段。发布并执行，确认 Outbox→Worker→节点终态及 Markdown；重启 Worker 后重新创建一次运行，核对恢复与隔离。审查还应执行实际多进程自动化 `go test ./tests -run '^TestWebReaderWorkflowWorker$' -count=1 -v`。
5. 全回归与性能：`go test ./...`、前端完整 CI；并发读页与 8 MiB/100,000 节点边界压测，记录 CPU/内存/耗时，确认单 Run 四次预算。静态解析有同步 CPU 阶段，不把 HTTP 超时视为 CPU 硬中断保证。无 PG/Redis/模型/浏览器时仅标未验证，不能计通过。
