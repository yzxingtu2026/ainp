# Issue / PR 工作流

工具按平台选：GitHub `gh`、自建 Gitea `gt`（命令见 `gitea-gt` 技能）。

## Issue / PR

- 大型任务/长期演变才引导建 Issue + 里程碑（`--milestone`，含背景、AC、范围、风险）；小问题/明确改动直接开分支 + PR 追溯，不强制 Issue。
- **必须关联 Issue**：有对应 Issue 的 PR，描述必须含 `Fixes #n`（多个逐一列出）；仅引用、不需关闭的才用 `Refs #n`。PR 描述写动机、变更点、验证方式。
- **必须指派成员**（`--assignee`）：不知指派给谁时问用户，不得留空。
- **必须设截止时间**（`--deadline YYYY-MM-DD`）：先查该成员 open 任务排期避冲突，无法判断时问用户。

## 测试标签与收口（仅运行时变更）

- 运行时变更加 `needs-testing` 并保持 open；纯文档/办公/规则/CI 变更可直接合入。
- 收口顺序：先审批 approve → 再换标签 `tested-pass` → 复核状态；**禁止先打标签后审批**。
- 测试失败：换 `tested-fail` 并建/关联 Bug Issue。
- **合并后必须核验 Issue 已关闭**：未自动关闭的手动 close 并留言附 PR 链接（Gitea 自动关闭只认 PR 描述/提交里的关闭关键词，勿只靠提交信息）；运行时变更的 Issue 在 `tested-pass` 复核通过后才关闭。

## 工作流运行器

- 建/改工作流前先查可用运行器标签：`gt runner list --json name,labels,status`；全局运行器加 `--global` 或 `gt api admin/actions/runners`（需 `read:admin`）。仓库/组织级列表**不含**全局运行器。
- `runs-on` 只选查询到且在线的标签；无可用运行器或权限不足时问用户，不得臆测标签。

## 工作流官方文档与避坑

Gitea Actions 兼容 GitHub Actions 但有差异，写工作流前查官方文档：
- 总览 / 快速开始：<https://docs.gitea.com/usage/actions/overview/>、<https://docs.gitea.com/usage/actions/quickstart/>
- 与 GitHub 差异（避坑必读）：<https://docs.gitea.com/usage/actions/comparison/>
- 作用域工作流：<https://docs.gitea.com/usage/actions/scoped-workflows/>；运行器标签：<https://docs.gitea.com/runner/labels/>
- `GITEA_TOKEN` 权限：<https://docs.gitea.com/usage/actions/token-permissions/>

高频坑：
- `jobs.<id>.environment`、problem matchers、error annotations 被忽略。
- `GITEA_TOKEN` 不能发包到本仓库 package registry，需改用 PAT。
- `permissions` 不支持 GitHub 独有 scope（statuses/checks/id-token 等）；Gitea 另有 code/releases/wiki/projects。
- 无 host 的 `uses:` 默认从 github.com 拉；内部动作用 `self:` 或绝对 URL；`builtin:` 需新版 Gitea，本实例不支持（runner v6 报 invalid action），勿用。