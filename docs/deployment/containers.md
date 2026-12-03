> **存量兼容文档：** 新项目默认采用 [二进制 + OSS + ECS SOP](../development/binary-deployment.md)。应用镜像发布/自动演示部署工作流已退出主路径；本文保留已有 Compose 运维参考。

# 容器部署基线

AINP 正式版本只使用 Git Tag 对应的两个 GHCR 镜像：`ainp-backend` 同时提供 API 与 Worker 二进制，`ainp-web` 提供静态页面和同源反向代理。部署不得引用 `latest`。

backend 二进制已内嵌与 `platform` 版本一致的 Prompt 和基础 i18n，运行镜像不复制也不挂载 AINP `prompts/`、`i18n/` 目录。正式容器禁止传 `-dev-runtime-assets`；下游业务资源必须由其 Go Module 以 owner-scoped `fs.FS` 编译装配。

backend 镜像在构建期用 `docker/build-mupdf-cjk.sh` 编译固定版本的完整 MuPDF（当前 1.28.2，含 CJK 字体），并以 `extlib,static` 链接 API/Worker/Migrate。头文件与库必须来自同一 MuPDF 版本，禁止混用 go-fitz 捆绑的 1.28.0 头文件。构建会运行未嵌字中文 PDF 合成样本自检；失败则镜像不可发布。下游若自行构建后端，必须遵循 `docs/development/downstream-composition.md` 的同一契约。

## 本地验证镜像

在仓库根目录执行：

```bash
docker build -f docker/backend.Dockerfile --build-arg VERSION=dev --build-arg COMMIT="$(git rev-parse HEAD)" --build-arg BUILD_TIME="$(date -u +%Y-%m-%dT%H:%M:%SZ)" -t ainp-backend:dev .
docker build -f docker/web.Dockerfile --build-arg VERSION=dev --build-arg COMMIT="$(git rev-parse HEAD)" --build-arg BUILD_TIME="$(date -u +%Y-%m-%dT%H:%M:%SZ)" -t ainp-web:dev .
```

基础镜像可通过 `GO_IMAGE`、`RUNTIME_IMAGE`、`NODE_IMAGE`、`NGINX_IMAGE` 构建参数覆盖，便于受限网络使用可信镜像代理；例如本地可传入 `docker.1ms.run/library/golang:1.25.6-alpine`。发布工作流默认使用官方镜像名，代理可用性与镜像摘要必须由部署方自行校验。

## 手动发布 GHCR 镜像

镜像发布已退出正式主路径（正式产物为 OSS 二进制包），但保留手动补发入口：在 Actions 中手动触发 `Publish GHCR Images`（`.github/workflows/publish-ghcr-images.yml`），输入已存在的正式版本 Tag（如 `v0.6.0`）。工作流检出该 Tag 对应 Commit，用工作流内置 `GITHUB_TOKEN`（`packages: write`）构建并推送 `ainp-backend` / `ainp-web` 两个镜像，Tag 为版本号与 `sha-<12位>`，BuildInfo 从 Tag Commit 注入。该入口不做 CI 门禁与不可变发布校验，仅用于存量容器部署兼容；重复触发会覆盖同名镜像 Tag，正式环境仍应以 OSS 发布为准。

## 演示 Compose

复制 `deploy/demo/.env.example` 为 `deploy/demo/.env`，替换其中全部示例密钥，并将 `AINP_IMAGE_TAG` 固定为完整 SemVer Tag。`AINP_IMAGE_REGISTRY` 默认使用 `ghcr.io`；受限网络可改为可信的 GHCR 镜像代理（例如 `ghcr.nju.edu.cn`），Compose 拉取与部署 digest 记录会统一使用该地址。代理必须完整同步 `yzxingtu2026/ainp-backend`、`yzxingtu2026/ainp-web` 的不可变 Tag，且其可用性与内容一致性由部署方验证。然后运行：

```bash
docker compose --env-file deploy/demo/.env -f deploy/demo/compose.yaml config
docker compose --env-file deploy/demo/.env -f deploy/demo/compose.yaml up -d
```

`PUBLIC_BASE_URL` 必须是用户实际访问的 HTTPS 同源地址且不带尾部斜杠。公网入口应由宿主机 TLS 反向代理转发到 `WEB_BIND_ADDR:WEB_PORT`；PostgreSQL 和 Redis 不发布宿主端口。

内置 Web 镜像将 `client_max_body_size` 设为 `256m`，覆盖当前租户附件策略允许的 `200 MB` 上限及 multipart 协议开销，`/api/` 读取超时为 300 秒。宿主机 TLS 代理或 Kubernetes Ingress 必须配置不低于租户有效 `attachment.upload_policy.max_size_mb` 加 64 KiB 的请求体上限，并为最慢合法上传保留足够的读取/发送超时；否则请求会在到达 AINP 前失败。提高代理上限不会扩大应用权限，AINP 仍按 prepare expected size、Transfer Token transport、租户策略和 MIME 探测 fail-closed。代理错误与 AINP JSON 信封不同，部署监控应分别诊断 413/408/499/504 和应用 `message_key`。

持久化卷包括 PostgreSQL、Redis AOF、安装状态和附件对象目录。API 与独立 Worker 共享状态和附件卷，并固定 `jobs.enabled=true`、`jobs.embedded_worker=false`。Demo 同时启动通用 `worker` 与 `ai-worker`：前者只消费 `critical/default/file/notification`，后者只消费 `ai`；两者复用同一镜像和二进制，通过进程环境覆盖队列与并发，不修改共享配置。

通用 Worker 并发由 `WORKER_CONCURRENCY` 控制，AI Worker 并发由 `AI_WORKER_CONCURRENCY` 控制；可分别执行 `docker compose ... up -d --scale worker=N --scale ai-worker=M` 扩容。日志分别写入 `worker.jsonl`、`ai-worker.jsonl`，启动行必须核对最终 queues、weights、concurrency、service 和 instance_id，确保消费者集合没有重叠。

部署后的基础校验必须读取 `PUBLIC_BASE_URL/healthz`，同时确认 `data.status == "ok"` 且 `data.version == AINP_IMAGE_TAG`。仅 HTTP 200 不代表版本部署成功。

## Web 同源代理与外层 TLS

公网入口应终止 TLS 后把完整请求转给 Web 容器（`WEB_BIND_ADDR:WEB_PORT`）。Web 镜像内的 Nginx 再按精确路径分流 API 与 Admin SPA，禁止再套一层宽泛 `/oauth/` 代理。

外层 Nginx、Caddy、BaoTa 或 Ingress 必须原样透传以下路径，不得被“隐藏文件”、静态站点 fallback 或伪静态规则截获：

| 路径 | 必须到达 |
| --- | --- |
| `/.well-known/oauth-protected-resource` | API |
| `/.well-known/oauth-authorization-server` | API |
| `/oauth/register`、`/oauth/token`、`/oauth/revoke` | API |
| 精确 `/mcp` | API；保留 HTTP/1.1、关闭 buffering/cache，读取超时不少于 3600s |
| `/api/` | API |
| `/oauth/authorize`、`/mcp/confirm`、`/setup` | Admin SPA，保留完整 query string |

常见误配：

- `location ~ /\. { deny all; }` 或等价隐藏文件规则会让 Codex 等客户端显示 `Auth: Unsupported`。
- `location /oauth/ { proxy_pass http://api; }` 会把 `GET /oauth/authorize` 转给没有该页面的 API，返回纯文本 `404 page not found`。
- 把 `/mcp` 写成前缀 `/mcp/` 会破坏 Streamable HTTP，也会与确认页 `/mcp/confirm` 冲突。

部署后用公网 `PUBLIC_BASE_URL` 执行：

```bash
BASE="$PUBLIC_BASE_URL"

curl -fsS "$BASE/healthz"
curl -fsS "$BASE/.well-known/oauth-protected-resource"
curl -fsS "$BASE/.well-known/oauth-authorization-server"
curl -fsSI "$BASE/oauth/authorize?response_type=code&client_id=probe"
curl -fsSI "$BASE/mcp/confirm?token=probe"
curl -fsSI "$BASE/setup"
curl -fsS -D- -o /dev/null "$BASE/mcp"
```

核对要点：

- 两个 `/.well-known/` 端点返回 JSON；`resource` 指向 `$BASE/mcp`，authorization server 包含 `/oauth/authorize`、`/oauth/token`、`/oauth/register`、`/oauth/revoke` 与 `S256`。
- `/oauth/authorize`、`/mcp/confirm`、`/setup` 的 `Content-Type` 是 HTML，不是 API 的纯文本 404。
- 未授权 `GET /mcp` 返回 `401`，且 `WWW-Authenticate` 含 `resource_metadata`。

标准 MCP 客户端（如 Codex）验收：

1. 配置 `type=streamable-http`，URL 为 `$PUBLIC_BASE_URL/mcp`，不要填写 Bearer Token 或自定义 Header。
2. 客户端应打开 `/oauth/authorize` 浏览器页；使用已登录的租户后台账号完成授权。
3. 全新会话应能发现工具目录，并成功调用一个只读、无副作用工具。
4. 若客户端显示 `Auth: Unsupported`，先复查外层是否透传 `/.well-known/`；若授权页是纯文本 404，复查是否仍有宽泛 `/oauth/` 代理。

## 数据库迁移与自动更新

正式 Compose 已关闭启动时 GORM AutoMigrate。backend 镜像内置 `ainp-migrate status|up|baseline`，迁移状态保存在 `schema_migrations`，每个 SQL 文件通过编号、名称和 SHA-256 校验和锁定。新安装由安装向导在完整建表后自动 baseline；从旧版升级且尚无迁移账本时，维护者必须先核对 Schema，再执行一次：

```bash
docker compose --env-file deploy/demo/.env -f deploy/demo/compose.yaml run --rm --no-deps \
  --entrypoint /usr/local/bin/ainp-migrate api -config /app/config/config.yaml baseline
```

若旧环境未建立迁移账本、且当前代码已经包含晚于该环境 Schema 的迁移，禁止使用无范围的 baseline。先从该环境原部署版本确认最后已具备的 migration，再显式登记，例如旧 Schema 对应 0053：

```bash
ainp-migrate -config /app/config/config.yaml -through 53 baseline
ainp-migrate -config /app/config/config.yaml up
```

`-through` 只登记 AINP 内置历史到指定已知版本，并保留后续迁移为 pending；它不推断或 baseline 下游模块迁移。执行前必须备份数据库并核对目标版本，填错版本可能造成不可恢复的 Schema/账本不一致。

服务器将 `deploy/demo` 固定到低权限 deploy 用户目录，填写 `.env` 后执行 `./deploy-demo.sh <tag>`。脚本使用 `flock` 串行部署，拉取指定 Tag、记录镜像 digest、在迁移前创建 `pg_dump`、执行 forward-only migration、原子更新 Tag，并同时校验 `/healthz` 的状态和版本。启动或健康校验失败时恢复旧应用镜像；数据库不执行 down migration，依赖升级前备份和向后兼容 Schema。

部署日志与备份位于 `runtime/logs`、`runtime/backups`。备份按 `BACKUP_RETENTION_DAYS` 清理；失败日志和当次备份不会因为应用回滚而丢失。

## 维护者发布

在干净且与 `origin/main` 完全一致的 `main` 根目录运行 `./scripts/release.py vMAJOR.MINOR.PATCH`。脚本会检查分支、工作区、remote、GitHub CLI 登录、重复 Tag 及该 Commit 的四项 CI，只创建 annotated Tag 并仅推送该 Tag。

Tag workflow 在镜像与 digest 完成后创建 Draft Release，再通过 `demo` Environment 的固定 SSH host key 调用服务器 `deploy-demo.sh`。Actions 会再次从公网验证目标版本，成功后才把 Release 转为 Published。已发布 Tag 的 rerun 跳过全部镜像与发布写操作。

GitHub `demo` Environment 需要配置 Secret `DEMO_SSH_PRIVATE_KEY`，以及 Variables `DEMO_HOST`、`DEMO_PORT`、`DEMO_USER`、`DEMO_PATH`、`DEMO_URL`、`DEMO_SSH_HOST_KEY`。建议 Environment 启用人工审批；部署用户不得拥有交互式 root 权限。

GitHub `release` Environment 可配置 Secret `RELEASE_NOTES_API_KEY`，以及 Variables `RELEASE_NOTES_BASE_URL`、`RELEASE_NOTES_MODEL`、`RELEASE_NOTES_STYLE`。发布说明默认使用不调用模型的 `commit-record` 提交记录版式；将 style 显式设为 `sections` 才启用原六段分类版式及可选模型。Base URL 应指向 OpenAI-compatible API 根路径（例如以 `/v1` 结尾），workflow 调用其 `/chat/completions`。`sections` 下模型未配置、超时、重试后失败、Schema 非法或包含未知引用时，自动使用确定性提交列表，发布继续。

模型只接收最多 100 条 first-parent commit 及由这些合并提交识别出的受控 PR 字段，输入总量有硬上限。Prompt 与 Schema 位于 `.github/prompts/`；模型 Job 只有 `contents: read`、`pull-requests: read`，不能创建 Tag、镜像或 Release。最终 Markdown 模板固定写入 Tag、Commit、构建时间、Compare URL 和两个 digest，模型输出禁止提供这些字段。

## GHCR 发布

推送格式为 `vMAJOR.MINOR.PATCH` 的 Tag 后，`release-images.yml` 先确认该提交的 `backend`、`frontend`、`repository-gates`、`containers` 四项 CI 成功，再构建镜像。每个镜像发布 `<tag>` 和 `sha-<short-sha>` 两个标签，Actions Summary 记录不可变 digest。

workflow 的构建 Job 仅使用仓库内置 `GITHUB_TOKEN` 和 `packages: write`。公开发布前，需要在 GitHub Package 设置中确认两个 Package 的可见性为 Public；部署服务器不应保存具有写权限的 GHCR Token。

仓库或 Package 仍为 Private 时，首次演示部署前需由 deploy 用户执行 `docker login ghcr.io`，使用仅有 `read:packages` 的凭据；不得把该凭据写入 Compose、`.env`、部署日志或 GitHub Release。两个 Package 改为 Public 并验证匿名拉取后，应移除服务器上的临时私有拉取凭据。
