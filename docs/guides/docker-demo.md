# 5 分钟 Docker Demo

在本机创建一个租户，用自己的管理员账号登录，调用第一个带权限校验的 Action。这个体验无需模型密钥。**5 分钟是镜像就绪后的预计操作时间**，首次下载和 ARM 仿真可能更久。只想先看界面，可以直接用 [在线演示](../../README.md#在线体验)。

本指南适用于全新的本地环境。`v0.8.1` 的 AINP 镜像仅提供 `linux/amd64`，Apple Silicon 等 ARM 主机需启用 amd64 仿真。已有数据的实例请保留原来的 `.env` 和数据卷，升级前先看[容器部署基线](../deployment/containers.md)。生产部署请参考[二进制部署指南](../development/binary-deployment.md)。

## 1. 准备本地配置

需要 Git、Python 3.6+、curl、Docker 24+ 和支持 `up --wait` 的 Docker Compose 插件。启动 Docker，确认本机 `8080` 端口可用，能从 GHCR 和 Docker Hub 拉取镜像。以下命令在 macOS、Linux 或 WSL 的 Bash 中执行。

```bash
git clone --depth 1 https://github.com/yzxingtu2026/ainp.git
cd ainp/deploy/demo
```

已有这份代码时，从仓库根目录执行 `cd deploy/demo` 即可。请确认 `.env.example` 中的 `AINP_IMAGE_TAG` 为 `v0.8.1`，并且包含 `AINP_IMAGE_PLATFORM`。**后续命令都在 `deploy/demo` 里运行。** 示例使用 Compose 项目 `ainp-demo`。若已有同名实例，请在新 `.env` 中另设 `COMPOSE_PROJECT_NAME` 并按下文修改端口，避免复用旧数据卷。

下面的命令从 [`.env.example`](../../deploy/demo/.env.example) 读取镜像版本和端口，为数据库、JWT 和凭据加密分别生成随机密钥。它只创建新文件，已有 `.env` 时会停止。请保留 `.env`，勿提交或分享。

```bash
python3 - <<'PY'
from pathlib import Path
import base64, os, secrets

os.umask(0o077)
settings = Path('.env.example').read_text().splitlines()
keys = {
    'POSTGRES_PASSWORD': secrets.token_hex(24),
    'JWT_SECRET': secrets.token_hex(32),
    'CREDENTIAL_ENCRYPTION_KEY': base64.b64encode(secrets.token_bytes(32)).decode(),
}
with open('.env', 'x') as env:
    for line in settings:
        name = line.partition('=')[0]
        print(f'{name}={keys[name]}' if name in keys else line, file=env)
PY
```

## 2. 启动安装向导

```bash
docker compose config --quiet && docker compose up -d --wait web
```

Compose 会拉取缺少的镜像，启动 PostgreSQL、Redis、API 和 Web。`storage-init` 完成目录授权后会正常退出。首次安装由向导建表并记录迁移基线，**等安装完成后再启动 Worker**。

打开 [系统安装向导](http://127.0.0.1:8080/setup)，按页面顺序操作。

| 步骤 | 操作 |
| --- | --- |
| 环境检查 | 确认 DSN 来源为 `env`，Redis 兼容后台任务队列。 |
| 数据库配置 | Compose 已注入连接信息，直接点「测试连接」，成功后点「下一步」。 |
| 后台任务 | 打开「启用后台任务」，Redis 地址填 `redis:6379`，DB 选 `0`。保持「内嵌 Worker（开发）」关闭，点「测试 Redis」。 |
| 管理员创建 | 自定租户名和用户名，设置含字母和数字的 8–72 位密码。确认密码后点「开始初始化」。 |

## 3. 重启 API，启动两个 Worker

看到「安装完成」后，回到刚才的终端执行以下命令，让 API 读取新配置，同时启动通用 Worker 和 AI Worker。

```bash
docker compose restart api && docker compose up -d --wait
docker compose ps
```

`api`、`web`、`postgres` 和 `redis` 应为 `healthy`，`worker` 和 `ai-worker` 应持续处于 `Up` 状态。回到向导点「前往登录」，用刚创建的账号登录。在线演示账号只在公共演示站有效。

## 4. 试一次带权限的操作

打开 [演示 → Hello](http://127.0.0.1:8080/demo/hello)，点「打个招呼」。页面应显示问候语、当前租户 ID 和用户 ID。这个按钮调用 `POST /api/v1/demo/hello`，对应的权限码是 `demo.hello`。可以对照[前端按钮](../../frontend/src/views/demo/hello/index.vue)和[后端注册代码](../../platform/modules/demo/showcase/register.go)查看权限与身份从哪里来。

也可以在[工作流](http://127.0.0.1:8080/ai/workflows)里点「创建工作流」，填写编码和名称，进入画布。要让 Agent 对话或生成图片、视频，需要另行[配置模型服务](../development/ai-model-providers.md)，供应商可能按调用收费。

## 复现图中的工作流

[我的未读通知](../demo/inbox-overview.json)是 [README 截图](../demo/assets/ainp-inbox-workflow.png)所用的创建请求。它并行查询未读总数和最多五条未读通知，不会把消息标为已读，也不调用外部模型。

<details>
<summary>在本地创建示例草稿（可选）</summary>

仍在 `deploy/demo` 目录中执行。在终端提示时输入本地管理员账号和密码。命令只向本机 API 登录并创建一份草稿，不会发布工作流。若已经创建过 `inbox-overview`，直接打开下方的画布即可。

```bash
python3 -c '
import getpass, http.client, json, uuid
from pathlib import Path

port = next(line.partition("=")[2] for line in Path(".env").read_text().splitlines() if line.startswith("WEB_PORT="))
api = http.client.HTTPConnection("127.0.0.1", int(port), timeout=15)
headers = {"Content-Type": "application/json"}
def post(path, body):
    api.request("POST", "/api/v1/" + path, json.dumps(body), headers)
    result = json.load(api.getresponse())
    if result["code"] != 0:
        raise SystemExit(result.get("message", "请求失败"))
    return result["data"]

draft = json.loads(Path("../../docs/demo/inbox-overview.json").read_text())
user = input("本地用户名: ")
auth = post("system/auth/login", {"username": user, "password": getpass.getpass("本地密码: ")})
headers["Authorization"] = "Bearer " + auth["access_token"]
headers["Idempotency-Key"] = str(uuid.uuid4())
post("workflows/create", draft)
print("已创建草稿", draft["name"])
'
```

</details>

登录后打开[示例画布](http://127.0.0.1:8080/ai/workflows/inbox-overview/edit)，点「试运行」并确认。无需填写输入。四个节点应显示成功，在「运行历史」里查看 `unread_count` 和 `items`。新账号没有通知时，返回 `0` 和空列表也算成功。

## 停止与再次启动

用 `docker compose down` 停止并保留数据卷。下次回到 `deploy/demo`，执行 `docker compose up -d --wait` 即可，沿用原来的 `.env` 和管理员账号。

**仅在确认可以丢弃整个演示环境时**才执行 `docker compose down -v`。这会删除该项目的数据库、Redis、附件和安装状态卷。宿主机的 `.env` 和 `runtime/` 下的日志、备份会保留。重置后从第 2 步重新安装。

## 遇到问题

```bash
curl -fsS http://127.0.0.1:8080/healthz | python3 -m json.tool
curl -fsS http://127.0.0.1:8080/api/v1/setup/status | python3 -m json.tool
docker compose ps -a
docker compose logs --tail=50 api web worker ai-worker
```

| 现象 | 处理方法 |
| --- | --- |
| 端口冲突 | 在 `.env` 同时修改 `WEB_PORT` 和 `PUBLIC_BASE_URL`，例如 `18080` 与 `http://127.0.0.1:18080`，重新执行启动命令。浏览器和 curl 也要换端口。 |
| 镜像拉取失败 | 单独执行 `docker compose pull`，根据镜像名检查 GHCR 或 Docker Hub 的网络访问。示例固定使用 `v0.8.1`，GitHub Release 与容器镜像分开发布。 |
| ARM 主机提示 `no matching manifest` 或 `exec format error` | 该版本的 AINP 镜像仅提供 `linux/amd64`。确认 Docker 支持 amd64 仿真，`.env` 包含 `AINP_IMAGE_PLATFORM=linux/amd64`。该设置只作用于 AINP 镜像，避免全局设置 `DOCKER_DEFAULT_PLATFORM`。 |
| 健康检查成功却不能登录 | `/healthz` 应返回 `data.status=ok` 和与 `AINP_IMAGE_TAG` 一致的 `data.version`。另查安装状态，`data.installed=false` 时须先完成向导，已安装则确认已重启 API。 |
| Worker 报 `worker requires installed platform` | 先执行 `docker compose stop worker ai-worker`，完成向导后执行第 3 步。若提示 `worker requires jobs.enabled=true`，说明安装时未启用后台任务。空白演示环境可以按上文重置后重新安装。 |
