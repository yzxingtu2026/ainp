# 发布版本与构建身份

AINP 正式版本以不可变 Git SemVer Tag 为唯一事实源。`package.json`、Go 源码常量和页面文案都不得作为正式版本源，也不得为发布直接修改 `main`。

`platform` 是独立 Go 子模块。每次根版本 `vX.Y.Z` 必须同时发布 `platform/vX.Y.Z`，且两个 annotated Tag 指向同一 Commit。`scripts/release.py` 在干净、与 `origin/main` 一致且 CI 全绿时一次推送两个 Tag；任一 Tag 已存在或 Tag workflow 检测到 Commit 漂移都必须中止。下游只在 `go.mod` 固定正式模块版本，不长期消费 `main` 或伪版本。

AINP 内置 Prompt 与后端 i18n 属于 `platform` 版本内容，通过 `embed.FS` 编译进 API/Worker；发布包和下游二进制不得依赖复制工作目录资源。构建清单除 Module 版本外应记录 Runtime Assets owner/key/type 摘要，用于核对 API/Worker 一致性，禁止记录资源正文。

公开 Host 还内嵌 IANA timezone 数据。正式 API、Worker 与 migration runner 必须保留 `time/tzdata` 依赖；CI 交叉构建 Windows/amd64 三个独立 EXE 并检查嵌入符号，同时在 Windows Runner 的无效 `ZONEINFO`/`GOROOT` 环境中执行时区行为测试，不能只依赖安装 Go SDK 或系统 zoneinfo 的开发机结果。以 Go 1.26.5、Windows/amd64、`CGO_ENABLED=0`、`-trimpath` 的本仓库基线测量，API 增加 418,304 字节（408.5 KiB）、Worker 增加 412,160 字节（402.5 KiB）、Migrate 增加 410,112 字节（400.5 KiB），属于可接受的自包含成本；Go 版本、链接参数或依赖变化后应重新测量。

## BuildInfo 协议

API、Worker、migration runner 与 Web 必须由同一 Tag、Commit 和 UTC RFC3339 构建时间生成，并暴露以下字段：

- `version`：正式构建使用完整 Tag（如 `v0.2.0`），本地默认为 `dev`。
- `commit`：可追溯 Git SHA，本地默认为 `unknown`。
- `build_time`：UTC RFC3339 时间，本地默认为 `unknown`。

Go 构建通过 `-ldflags -X` 注入 `framework/buildinfo` 的私有变量；`ainp`、`ainp-worker` 与 `ainp-migrate` 必须使用完全相同的 flags。前端通过 `VITE_BUILD_VERSION`、`VITE_BUILD_COMMIT`、`VITE_BUILD_TIME` 注入，并且只允许 `src/utils/build-info.ts` 读取这些变量。

`/healthz` 返回服务状态及三个 BuildInfo 字段。部署验证必须同时检查 `data.status=ok` 、`data.version` 等于目标 Tag、`data.commit` 等于目标 SHA，并确认持久 state 已 installed，不能只检查 HTTP 200。

## CI 与发布阶段

`.github/workflows/ci.yml` 是 Pull Request 运行时测试事实源，只保留 backend、frontend 两个门禁（运行器并发优先留给自动编码/审查）；纯文档/规则类变更两门禁检测 diff 后秒级空转成功，保留检查名供发布回溯。repository-gates（发布/部署契约与 Nginx 路由）、原生 Ubuntu/CJK/打包构建、下游原生夹具移入 `daily-verification.yml` 每日 07:00（服务器时区）与手动触发兜底；发布工作流在构建前另跑同一套契约单测，防止契约回归漏到发布后。正式 Tag 工作流从对应的已合并 PR head 读取 `required_checks` 的成功检查；Gitea commit status context 为全名（如 `CI / backend (pull_request)`），配置须用全名。Windows 时区覆盖由 backend 的 Windows 交叉编译 `time/tzdata` 符号检查与 Linux 下移除外部 zoneinfo 的嵌入时区行为测试承担，不设独立 Windows job。Go 编译缓存用容器本地盘 + actions/cache：`go build ./...` 后立即提前落盘（取消不丢），job 结束按 run_id 唯一键存全量；不得改挂 agent-workspaces 共享卷（实测小文件 IO 慢数倍）。集成测试包超时上限 15m（本地 runner 慢于托管 runner）。发布任务 `cancel-in-progress: false`，不能中途取消已开始的上传。

正式 Linux 产物为同一包内的 API/Worker/migrate 二进制 + 静态 Web，私有 OSS 保存不可变版本对象。通用/AI Worker 共用同一可执行文件。`release-binaries.yml` 替换旧镜像发布工作流；不依赖 ACR/GHCR，不再自动 SSH 部署演示/生产。ainp 平台仓库的项目身份已迁移到自建 Gitea（`deploy/linux/project.json` `forge=gitea`，repository `yzxingtu/ainp`）；CI 漂移门禁与发布校验读取同一配置，GitHub 仅为镜像远端与 Go 分发端：module path 保持 `github.com/yzxingtu2026/ainp/platform` 不变，发布工作流在发布成功（或已发布跳过）后向 GitHub 镜像快进 main、原子同步配对 Tag 并镜像 Release 元数据（含 `deployment-baseline.json`），读回校验、只补不移动，且仅限平台仓库运行；下游 `go get` 与 go.sum 零改动，无需 GOPRIVATE 或凭据配置，部署基线 importer 可从 GitHub Published Release 核验清单。

发布顺序：同提交 CI 验证 → 原生构建（同一 commit 时间生成 build_time）→ 私有 OSS 包及 SHA256 核验上传 → reference.json 完成标记 → GitHub Draft → Published。已 Published 的版本重跑不修改，部分上传重试只允许相同字节，不能移动 Tag、覆盖正式对象或用 latest 部署。

Release 只附元数据，不公开应用包或环境秘密。中文发布说明固定使用 `commit-record` 版式，按 first-parent 顺序列出上一个正式 SemVer Tag 至本次 Tag 的最多 100 条主干提交，并保留发布产物、构建信息和 Compare 链接，不调用模型。AI 分类摘要（`sections`）路径与 `RELEASE_NOTES_*` 配置已整体移除，发布说明完全由 Git 提交事实生成。

`scripts/release.py` 仍从干净、同步 main 推送配对 Tag，但会先将 `main` 合并提交追溯到唯一的已合并 PR；`required_checks` 非空时检查该 PR head 的必需 CI，显式为空时不查询 commit status。两种模式都同时检查 OSS 发布配置而非 DEMO_URL。生产更新/回滚是管理员单独显式动作，与创建 Release 解耦。

Gitea Release 读取附件时使用 metadata 中与配置 Gitea 完全同源的下载 URL；逐跳重定向不得跨 origin 或转发凭据，并校验大小、可用 digest 与 `reference.json` 内容契约；annotated Tag 必须 peel 到最终 commit。Draft 重跑先删除全部受管 metadata 附件，再整组上传并复核 Release 身份、稳定状态、完整受管集合、唯一性及大小，之后才允许 Published。已 Published Release 仅在稳定状态和必需受管附件完整唯一时允许幂等跳过，损坏状态必须失败并人工修复。只有 API 404 表示资源不存在，认证、网络与服务端错误不得降级为创建新 Release。

部署命令、RAM/OIDC、基础设施准备、SSL 生命周期与下游接入见 [原生部署 SOP](binary-deployment.md)。分支保护与 `required_checks` 须指向现行 PR 门禁全名（`CI / backend (pull_request)`、`CI / frontend (pull_request)`）；旧 [容器部署基线](../deployment/containers.md) 仅用于存量兼容，不是新项目主路径。

## 操作入口

正式首发和后续发版二选一：从干净、同步的 `main` 运行 `python3 scripts/release.py vX.Y.Z`（替换为未使用的稳定版本；该命令会在确认后推送两个 Tag，并非 dry-run），或在 Actions 页面对 Release Binaries to OSS 手动输入未使用的版本号一键发布——工作流先校验默认分支 HEAD 的已合并 PR 必需 CI 与 OSS 配置，再以固定 CI 身份（`ainp-release`）原子创建配对 annotated Tag，然后构建/发布。Tag 不可变，构建/发布失败或中断后不能重推 Tag，而是对已存在的配对 Tag 手动重跑工作流：GitHub 用 `python3 scripts/release.py vX.Y.Z --dispatch`（校验远端两个 Tag 存在且同提交后经 `gh workflow run` 触发 `workflow_dispatch`），Gitea 在 UI 输入同一版本号。手动重跑仍执行同一 CI/同提交校验，已 Published 的版本重跑不修改。工作流完成且 Release Published 后，直接用 `python3 scripts/deployment/cloud.py init --target deploy/linux/target.production.local.json --version vX.Y.Z` 查看计划，确认后加 `--apply`。更新/回滚分别换成 `update`/`rollback`，回滚仍需 `--confirm-schema-compatible`。

`--version` 通过已认证的 GitHub CLI 自动取得发布后的 `reference.json`，验证 Tag commit 并在 apply 时留存到 `.deploy-state/releases/OWNER/REPO/vX.Y.Z/reference.json`，不用手动下载；默认仓库 `yzxingtu2026/ainp`，下游使用 `--repository OWNER/REPO`。`gh release download` 仅作为可选存档方式。测试工作流的构建附件不是发布后的引用，测试包应从 OSS 获取发布后的引用并继续使用 `--release`，因为 `v0.0.0-ci` 不能唯一标识 commit。

完整的生产环境准备、plan/apply、更新、兼容回滚、失败恢复边界及实际验收记录见 [原生部署 SOP 第 5 节](binary-deployment.md#5-一键操作)。发布只生成不可变产物；只有管理员另行运行 `cloud.py ... --apply` 才修改环境。
