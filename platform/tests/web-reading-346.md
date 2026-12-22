# Issue #346 网页渲染验收

## 编码自检

Go 1.25.6，命令从 `platform/` 执行。前端用 Node 22 和 pnpm 10.5.0。单独统计 SKIP。

```sh
go build ./...
go vet ./framework/aimodel ./framework/webreader ./modules/ai/experience/webreading
(cd examples/downstream && go build -mod=readonly ./...)
go test ./tests -run 'Test(WebReader|ModulePackageArchitecture|AICapabilityDependencyGraph|SystemOperationsContract|RuntimeToolSlot|WorkflowExtensionRegistration|ProductionActionMetadataDeclaresAIClassification|AgentContractActionToolCapabilityCoverage|SafeEndpointRejectsLocalTargets)' -count=1 -v
(cd ../frontend && corepack pnpm install --frozen-lockfile && corepack pnpm typecheck)
```

Linux 下 `TestWebReaderRender*` 使用短命令替身记录启动参数，覆盖默认关闭、无效开关、充足静态正文、危险 URL 和预算拒绝、浏览器不可用时返回静态内容或保留空页错误、父进程环境隔离、调试管道、五个请求竞争两个名额、取消和临时目录回收。替身不验证真实浏览器行为。

## 审查环境实测

1. 在隔离容器安装 Chromium 及运行库（例如 Debian 的 `chromium chromium-sandbox fonts-noto-cjk`），使用非 root 用户、正常可用的沙箱、可写私有 tmpfs、充足的 /dev/shm 和进程资源限额。记录系统、浏览器版本、容器限制和沙箱状态。禁止传禁用沙箱的参数。浏览器依赖未部署时，先在默认关闭的镜像按 [#345](web-reading-345.md) 验证静态入口和真实站点，确认没有浏览器进程或下载。
2. 真实浏览器运行受控 SPA。主文档只有空的挂载点，外部脚本异步取数据，网络通过测试 Transport 注入，真实浏览器必须生成中文表格和长文。检查无头部转发、隐藏内容剔除、12,000 字节截断、标记、下载、内网请求与重定向、跨次存储、超时强杀和磁盘清理。

   ```sh
   export AINP_WEB_READER_CHROMIUM_PATH=/usr/bin/chromium
   export AINP_TEST_WEB_READER_BROWSER=1
   go test ./tests -run '^TestWebReaderBrowser(SPA|Isolation|Timeout)$' -count=1 -v
   AINP_TEST_WEB_READER_LIVE=1 go test ./tests -run '^TestWebReaderBrowserLiveQuotes$' -count=1 -v
   ```

   最后一条还需要公网 HTTPS，静态对照页不得含目标引文，开启后必须出现引文。第三方异常保留错误和同环境静态对照。监测临时目录、用户下载目录、子进程和网络，确认无下载文件、残留 profile、内网请求或可用调试端口。
3. 按 [测试环境契约](README.md) 提供独立 PostgreSQL 17+、pgvector 与 Redis，配置 `AINP_TEST_DATABASE_DSN` 和 `AINP_TEST_REDIS_ADDR`。保留上一步的浏览器变量，执行下列命令。独立 Worker 子进程继承测试环境，静态和动态路径分别校验实际节点终态与内容。

   ```sh
   go test ./tests -run '^TestWebReader(ToolRuntimePostgres|WorkflowWorker|BrowserWorkflowWorker)$' -count=1 -v
   ```

4. 实际 API 和独立 Worker 容器都设置 `AINP_WEB_READER_RENDER=1` 及浏览器绝对路径，复用 #345 第 3、4 步的真实模型、新助手会话与发布工作流，读取 `https://quotes.toscrape.com/js/`。核对工具与节点仍只接受 url/mode，Outbox、日志和摘要不泄漏头部、正文或 URL。对并发运行观察每进程同时活跃的浏览器实例不超过两个，记录 RSS、耗时、容器限额与清理结果。在两进程关闭开关、重启并移除浏览器后，重跑静态文章和 SPA，核对静态正文与脚本限制警告。
5. 执行 `go test ./...`、前端完整回归以及 #345 的资源边界压测。环境缺失、被跳过或仅完成替身测试的项不得记为验收通过。
