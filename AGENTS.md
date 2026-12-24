<!-- 团队统一入口，由 @yzxingtu/agent-rules v0.3.3 分发。请勿手改；更新运行 npx -y @yzxingtu/agent-rules sync。 -->

## 仓库信息

- **项目名称**：`ainp`
- **远端仓库**：`https://gitea.yzxingtu.cn/yzxingtu/ainp`
- **镜像仓库**：`https://github.com/yzxingtu2026/ainp`
- **默认分支**：`main`（受保护，仅接受 PR 合入）
- **团队规则**：`.agents/rules/main.md`（通用协作）及其关联规则

## 远端操作

- 按「代码平台」选工具：GitHub 用 `gh`；自建 Gitea 用官方 `gt`（安装、登录与命令见已安装的 `gitea-gt` 技能）。
- 不得把 token/凭据写入仓库、提交历史或日志。

## 启动规范

- 首次提交前，从当前授权解析操作者身份（本地 git config、`gh auth status` / `gt auth status` 登录态），配置本仓库 Git author；提交邮箱须归属当前授权账号，无法确定时向用户确认一次，不得臆造。
- 开始新 Issue 前先做冲突预检：查看 open PR，重叠较多或命中公共文件时先确认依赖/优先级。
- 技能缺失（`.agents/skills/` 缺少 `gitea-gt`）时，运行 `npx -y @yzxingtu/agent-rules sync` 补齐。
- 团队通用规则与本文件由 CLI 统一分发，不要手改；仓库私有规则写入 `.agents/rules/project.md`（sync 永不覆盖），其他项目专属约定写入 `README.md` 与 `docs/`。
