---
name: gitea-gt
description: 使用官方 gt CLI 操作自建 Gitea 仓库（公司实例 https://gitea.yzxingtu.cn/）。当远端 host 非 github.com 时使用：涵盖 gt 全平台安装、浏览器 OAuth 优先 / 无浏览器令牌或 SSH 密钥登录、Issue/PR/仓库/发布/标签/Actions 等命令，以及 gt api + Swagger 自探测。gt 是 tea 的官方后继者，命令风格接近 gh；GitHub 仓库仍用 gh。
---

# Gitea gt CLI

## Overview

面向**自建 Gitea** 的远端操作技能。`gt` 是 Gitea 官方 CLI（`tea` 的后继者），命令风格接近 `gh`。GitHub 仓库用 `gh`；host 非 github.com 的 Gitea 用 `gt`。gt 像 gh 一样从 git remote 自动发现实例与仓库，**命令一般在仓库根目录内运行**。公司实例固定 `--host https://gitea.yzxingtu.cn/`。

## 何时用 gt

```bash
git remote get-url origin
```

- host 是 `github.com` → 用 `gh`，**不**用本技能。
- host 是公司 Gitea（`gitea.yzxingtu.cn`）→ 用 `gt`，按下文操作。

## 安装 gt

先检查 `gt --version`（有输出即已安装，跳过本节）。gt 是 Linux/macOS/Windows/FreeBSD 的单二进制。官方安装文档 <https://docs.gitea.com/cli/installation/>。

**macOS / Linux / FreeBSD**（安装脚本，自动校验 checksum）

```bash
curl -fsSL https://gitea.com/gitea/cli/raw/branch/main/scripts/install.sh | sh
```

**Windows**（PowerShell）

```powershell
irm https://gitea.com/gitea/cli/raw/branch/main/scripts/install.ps1 | iex
```

- 指定版本：设环境变量 `GITEA_CLI_VERSION=<版本>`，或 `nightly`（main 最新构建）。
- 其它方式：二进制下载 <https://dl.gitea.com/gitea-cli/>；Docker 镜像 `gitea/gitea-cli`（入口即 gt）；Go 安装 `go install gitea.dev/cli/cmd/gt@latest`。
- 补全 `gt completion <shell>`（bash/zsh/fish/powershell，`--help` 看加载方法）；手册 `gt man`。

安装后 `gt --version` 验证；命令找不到时查二进制目录是否在 `PATH`（Go 安装查 `$(go env GOPATH)/bin`）。

## 登录与授权

官方文档 <https://docs.gitea.com/cli/authentication/>。**gt 从不问密码**。凭据存系统 keyring（无 keyring 的机器用 `--credential-store file` 存配置目录）；macOS 配置在 `~/Library/Application Support/gitea-cli/`（`config.yml`/`hosts.yml`），Linux 在 `$XDG_CONFIG_HOME/gitea-cli/`。一个实例一个活跃账号，`--user` 或 `gt auth switch` 切换。

先查已有登录，避免重复：

```bash
gt auth status        # 列出账号：实例 / 用户 / 是否默认 / 登录方式 / 凭据存储
```

> 本机可能已登录公司实例（`https://gitea.yzxingtu.cn`，OAuth）。`gt auth status` 通过就直接用。

### 方式 A：浏览器 OAuth（有浏览器时优先）

```bash
gt auth login --host https://gitea.yzxingtu.cn/ --oauth
```

gt 打开实例授权页，SSO / 两步验证与网页一致；**浏览器须与 gt 同机**。由用户本人在能看到浏览器的终端执行，Agent 负责把命令给到用户并说明步骤。`--scopes` 限定权限（默认除管理外全部写权限）；gt 自动刷新 OAuth 令牌（手动刷新 `gt auth refresh`）。完成后 `gt auth status` 验证。

### 方式 B：无浏览器（远程服务器 / CI / Agent）——令牌或 SSH 密钥

纯命令行环境**不要强行走 OAuth**，二选一：

**访问令牌**（Agent / CI 首选）

1. 引导用户浏览器打开 `https://gitea.yzxingtu.cn/user/settings/applications`（设置 → 应用）新建令牌，勾 `read:user` 及所需写权限（`write:repository`、`write:issue` 等），生成后复制（只显示一次）。
2. 令牌走 stdin / 环境变量，**不写进仓库 / 提交 / 日志 / 命令行明文**：

```bash
printf '%s' "$GITEA_TOKEN" | gt auth login --host https://gitea.yzxingtu.cn/ --with-token
```

> `GITEA_TOKEN` 环境变量也可直接被 gt 使用（免 login）；须含 `read:user` 才能识别账号，否则 `@me`、`--user` 等失败（退出码 4）。

**SSH 密钥**（账号已登记对应公钥时）

```bash
gt auth login --host https://gitea.yzxingtu.cn/ --ssh-key ~/.ssh/id_ed25519
# 或用 ssh-agent 中的密钥：--ssh-agent-key <指纹>
```

让 HTTPS 的 `git push`/`fetch` 复用 gt 登录：`gt auth setup-git`（gt 自己的 clone/checkout 无需此步）。

### 验证与排障

```bash
gt auth status                 # 各账号有效性
gt api user --jq .login        # 当前登录用户
```

- 401 / 未登录 → 令牌过期或范围不足：重登或 `gt auth refresh`；令牌方式重新生成并勾足够写权限（须含 `read:user`）。
- 多账号串了 → `--user <名>` 或 `gt auth switch`。
- 内网自签证书 TLS 报错 → 登录加 `--insecure`（仅可信内网）。
- 实例 / 仓库识别错 → 确认在仓库根目录、`origin` 指向 Gitea；必要时 `--host` / `-R OWNER/REPO` 显式指定。

## 仓库操作命令

Issue、PR（create/review/merge/checkout 全生命周期）、评论、标签、里程碑、发布、分支保护、仓库 create/fork/clone/migrate、组织、Actions（run/secret/variable/workflow）、通知等——**完整命令见 `references/commands.md`**，执行具体操作前先读取。

脚本化输出用 `--json <字段>` / `-q/--jq` / `--csv` / `--template`（字段名 snake_case，如 `full_name`）；只改 Gitea 的写操作可加 `--dry-run` 预览请求。

## 能力不足时自行探测

**不要凭记忆猜命令**：先 `gt <命令> <子命令> -h` 查帮助（直接跑，勿塞进循环变量），再用 `gt api` 打 Gitea REST API；完整接口以实例 Swagger 为准 <https://gitea.yzxingtu.cn/swagger.v1.json>（交互文档 `/api/swagger`）。**详见 `references/api-probing.md`**。

## 硬约束（与团队规则一致）

- **禁止把 token/密码/凭据写入仓库、提交历史、日志或命令行明文**；令牌用 stdin / 环境变量或 gt keyring 存储。
- **禁止直改 main**：遵循团队分支策略，从最新 `main` 开短分支、PR 合入。
- 提交信息用中文，关联 Issue/PR。
- `repo delete`、分支保护变更、`admin`、`pr merge --admin` 等**高风险 / 不可逆操作**执行前先向用户确认。
- 只有 host 非 github.com 的 Gitea 仓库才用本技能；GitHub 仓库用 `gh`。

## Resources

- `references/commands.md`：全部操作命令 + gh↔gt 对照表 + 全局参数 + tea→gt 迁移要点。执行任何具体远端操作前读取。
- `references/api-probing.md`：`gt api` 详细用法、Swagger 端点与检索示例、`-h` 自探测流程。gt 能力不足时读取。