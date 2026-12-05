# 项目背景与文档规范

## 动手前

- 先读 `README.md`，必要时查 `docs/`，避免与既有结构、业务目标或既有交付物冲突。
- README/docs 与实际内容不一致时，先澄清或同步文档，再扩大实施。
- 模板创建的项目首次启动：README 仍为模板样板（残留模板标记）或缺失时，提醒用户按实际项目重写 README，不得把项目当作模板源仓库。

## 文档与交付物位置

- 人工维护文档与办公交付物放 `docs/`，根目录只保留 `README.md` 与工具入口文件；测试脚本/文档例外，归 `tests/`（见 `development-constraints`）。
- 常用目录：`docs/architecture/`、`docs/api/`、`docs/development/`、`docs/guides/`、`docs/decisions/`、`docs/research/`；办公类交付物按主题在 `docs/` 下分目录存放。
- AI 生成的代码知识索引可放 `.qoder/repowiki/`，用于辅助理解代码，不替代 `docs/`。

## 公共规范沉淀

- 新增或调整通用封装、统一组件、公共工具、跨模块约定或团队流程时，必须同步记录。
- 面向团队使用者的说明优先写入 `docs/`；会影响 Agent 行为的硬约束提交到团队规则源仓库（见 README「团队规则」）。
- PR/Issue 中要说明新增规范的位置和适用范围。