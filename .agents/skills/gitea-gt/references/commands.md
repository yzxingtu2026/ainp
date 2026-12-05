# gt 仓库操作命令总表

> 约定：`<n>` 为 Issue/PR 编号（也接受 URL 或分支名）；在仓库根目录运行；公司实例固定 `--host https://gitea.yzxingtu.cn/`（gt 通常从 remote 自动发现，可省）；跨仓库加 `-R OWNER/REPO`。脚本解析用 `--json <字段>`（字段名 snake_case）或 `--jq`。任意命令完整参数用 `gt <命令> <子命令> -h` 查。本表随 gt 2.0.0 逐条 `-h` 核实。

## 全局通用参数

```
--host URL            指定 Gitea 实例（公司：https://gitea.yzxingtu.cn/）
--user name           指定该实例下的账号（多账号时）
-R, --repo OWNER/REPO 覆盖仓库：OWNER/REPO 或 URL
--remote remote       从指定 git remote 发现仓库
--cwd directory       仓库发现的工作目录
--json fields         输出指定字段的 JSON（如 --json number,title）
-q, --jq expression   jq 表达式过滤（gt 内置 jq，无需安装）
--csv fields          输出 CSV
--template text       Go 模板格式化输出
--no-input            禁提示 / 禁隐式编辑器与浏览器交互
-y, --yes             免确认
--dry-run             预览将发送的写请求（仅改 Gitea 的命令支持）
--debug               把每个 HTTP 请求的方法/URL/状态打到 stderr
```

仓库发现：`--repo` / `GITEA_CLI_REPO` / git remote / `gt repo set-default`。实例发现：remote URL / `--host` / `GITEA_CLI_HOST` / `default_host`。

## Issue

```bash
gt issue list --state open                          # --state open|closed|all；--kind issues|pulls|all
gt issue list -l bug --json number,title            # -l 标签 -a 指派 -A 作者 -m 里程碑 -S 搜索 -L 上限 --page
gt issue view <n> --comments                        # -c 含评论；-w 浏览器打开
gt issue create -t "标题" -b "正文" -l bug -a someone -m v1
#   -F 从文件/stdin 读正文；--deadline YYYY-MM-DD；--attachment 附件；-T 模板；-w 网页
gt issue edit <n> --add-label tested-pass --remove-label needs-testing
#   --set-labels 整体替换；--add-assignee/--remove-assignee；-m 里程碑；--remove-milestone；-t 标题；-b 正文
gt issue close <n> -c "关闭说明"                     # 可多编号；reopen 重开
gt issue comment <n> -b "正文"                       # -F 文件；--edit-last 改上一条；--delete-last 删上一条
gt issue attachment list|upload|download|delete <n>  # 附件管理
```

## Pull Request（审查 / 合并全生命周期）

```bash
gt pr list --state open                             # --state open|closed|merged|all
gt pr list -A @me -l needs-testing --json number,title,state
gt pr view <n> --comments                           # -c 含评论与审查；-w 浏览器
gt pr checkout <n>                                  # -b 本地分支名；--update 快进；--detach 只检出提交
gt pr diff <n>                                      # 看变更；gt pr checks <n> 看状态检查

gt pr create --base main --head feat/x -t "标题" -b "正文" -l needs-testing -r reviewer
#   -d 草稿；-f 从提交取标题正文（--fill-first/--fill-verbose）；-F 文件；-a 指派；-m 里程碑；-w 网页
#   分支未推送时先推送（无终端加 --yes）；origin 是 fork 时推到 fork

# 审查与合并
gt pr review <n> --approve -b "代码审查通过，测试已通过，允许合并。"   # -a approve
gt pr review <n> --request-changes -b "需要修改：<原因>"              # -r 请求变更（须带正文）
gt pr review <n> --comment -b "..."                                  # -c 仅评论；--pending 存草稿待提交
gt pr merge <n> --squash --delete-branch
#   --method merge|rebase|rebase-merge|squash|fast-forward-only|manually-merged
#   -s squash / -r rebase / -m merge；--auto 检查通过后自动合并；--admin 绕过保护（高风险，先确认）
#   -t 合并提交标题；-b 合并提交正文

# 编辑 / 状态
gt pr edit <n> --add-label tested-pass --remove-label needs-testing
gt pr edit <n> --add-reviewer someone --ready        # --ready 去草稿；--draft 反之
gt pr ready <n>                                      # 标记可审查；--undo 退回草稿
gt pr close <n> / reopen <n>
gt pr clean <n>                                      # 删已合并/关闭 PR 的分支
gt pr comment <n> -b "正文"                          # 同 issue comment（--edit-last/--delete-last）
```

## 标签 / 里程碑

```bash
gt label list                                       # --org 管理组织标签
gt label create tested-pass -c 0e8a16 -d "测试通过"   # 颜色为 6 位十六进制（不带 #）；--force 同名更新；--exclusive
gt label edit <name> ... / gt label delete <name>
gt label export / import                            # 标签集导出 / 从文件导入

gt milestone list
gt milestone create -t v1 -d "..." --deadline 2026-12-31   # --force 同名更新；--state open|closed
gt milestone close <id> / reopen <id> / delete <id> / edit <id>
gt milestone issue add|remove|list <id>             # 管理里程碑下的 issue/pr
```

## 发布 / 附件

```bash
gt release list
gt release create <tag> -t "v1.0" -n "发布说明" --asset ./dist/app.zip
#   -F 从文件读说明；-d 草稿；-p 预发布；--target 新标签指向的分支/提交；--verify-tag 标签须已存在
gt release upload <tag> <file>...                   # --clobber 同名覆盖；--name 资产名
gt release download <tag>                           # 下载资产
gt release edit <tag> ... / publish <tag> / delete <tag>
gt release view <tag>
```

## 分支 / 仓库 / 组织

```bash
gt branch list                                      # 含保护状态
gt branch protect main --required-approvals 1       # --status-check 必过检查；--pattern glob；unprotect 取消
gt branch protection list                           # 查看保护规则
gt branch create <name> / rename <old> <new> / delete <name>

gt repo list                                        # 我有权访问的仓库；--visibility --topic --language
gt repo view                                        # 当前仓库；--json full_name,default_branch,private
gt repo create --name new-repo --org yzxingtu --private --auto-init --readme Default
#   --template OWNER/REPO 从模板创建；--source 目录 发布本地仓库；--clone 创建后克隆
gt repo clone OWNER/REPO [dir]                      # 免本地 git 克隆；--depth 浅克隆
gt repo fork OWNER/REPO --add-remote                # --clone 克隆 fork；--org fork 到组织
gt repo edit OWNER/REPO --description "..."         # --visibility --default-branch --enable-actions 等
gt repo delete OWNER/REPO                           # 危险：执行前确认
gt repo migrate ...                                 # 迁移外部仓库进来
gt repo set-default OWNER/REPO                      # 设本克隆的默认仓库

gt org list / view / create / edit / delete
gt org member list|remove|publicize|conceal
gt team ...                                         # 组织团队与访问
```

## Actions（CI）/ 通知 / 其它

```bash
gt run list                                         # 运行记录；-b 分支 -w 工作流 -s 状态 -L 上限
gt run view <id> / logs <id> / watch <id>            # 详情 / 日志 / 跟踪到完成
gt run cancel <id> / rerun <id> / delete <id>
gt run artifact list|download <id>                  # 制品
gt workflow list / view <wf>
gt workflow run <wf> -r main -f key=value            # 触发；--follow 跟日志
gt workflow enable <wf> / disable <wf>
gt secret list / set <name> -b "值" / delete <name>  # -o 组织 --account 账号；-F 文件 -f dotenv
gt variable list / set <name> -b "值" / get <name> / delete <name>

gt notification list                                # --this-repo 仅当前仓库
gt notification view <id> / mark-read / mark-unread / pin / unpin
gt browse                                           # 浏览器打开当前仓库/文件/提交
gt search <关键字>                                   # 实例内搜索
gt ssh-key list / add / delete                      # 账号 SSH 公钥
gt time ...                                         # 工时追踪
gt admin ...                                        # 实例管理员操作（需管理员权限）
```

## gh ↔ gt 命令对照

gt 风格接近 gh，多数命令一一对应（注意 gt 用单数 `issue`/`pr`/`repo`，输出用 `--json`）：

| 场景 | GitHub `gh` | Gitea `gt` |
| --- | --- | --- |
| 列 open PR | `gh pr list` | `gt pr list --state open` |
| 看 PR 详情(JSON) | `gh pr view <n> --json ...` | `gt pr view <n> --json ...` |
| 检出 PR 分支 | `gh pr checkout <n>` | `gt pr checkout <n>` |
| 建 PR | `gh pr create` | `gt pr create --base ... --title ...` |
| 批准 | `gh pr review <n> --approve` | `gt pr review <n> --approve -b "..."` |
| 请求变更 | `gh pr review <n> --request-changes` | `gt pr review <n> --request-changes -b "..."` |
| 加/去标签 | `gh pr edit <n> --add-label/--remove-label` | `gt pr edit <n> --add-label/--remove-label` |
| 合并 | `gh pr merge <n> --squash` | `gt pr merge <n> --squash` |
| 建 Issue | `gh issue create` | `gt issue create -t ... -b ...` |
| 评论 | `gh pr comment <n> --body` | `gt pr comment <n> -b "..."` |
| 原始 API | `gh api <path>` | `gt api <path>` |
| 登录 | `gh auth login` | `gt auth login --host https://gitea.yzxingtu.cn/ --oauth` |

**收口顺序**（主分支保护要求审批时）：先 approve，再改标签，最后复核——

```bash
gt pr review <n> --approve -b "代码审查通过，测试已通过，允许合并。"
gt pr edit <n> --remove-label needs-testing --add-label tested-pass
gt pr view <n> --json number,state,labels      # 复核状态
```

## tea → gt 迁移要点

| tea（旧） | gt（官方后继） |
| --- | --- |
| `tea logins add --oauth --url ...` | `gt auth login --host ... --oauth` |
| `tea logins list` / `status` | `gt auth status` |
| `tea logins default <名>` | `gt auth switch <用户>`（按账号，非 login 名） |
| `tea issues` / `pulls` / `repos` | `gt issue` / `pr` / `repo`（单数） |
| `tea pulls approve <n> "..."` | `gt pr review <n> --approve -b "..."` |
| `tea pulls merge <n> --style squash` | `gt pr merge <n> --squash`（或 `--method squash`） |
| `tea comments <n> "..."` | `gt issue comment <n> -b "..."` / `gt pr comment <n> -b "..."` |
| `-o json` / `-f 字段` | `--json 字段` / `--jq` / `--csv` / `--template` |
| `-l <login名>` / `-r <slug>` | `--host` + `--user` / `-R OWNER/REPO` |
| `tea api -f k=v`（字符串）`-F`（类型化） | `gt api -f k=v`（字符串）`-F k=v`（类型化），含义一致 |

gt 凭据存系统 keyring（tea 存加密文件）；gt 写操作普遍支持 `--dry-run` 预览，tea 无。