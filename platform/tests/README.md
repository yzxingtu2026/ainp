# Platform 测试

后端测试统一放在本目录，使用外部测试包 `tests`，通过公开 API 验证 `framework` 与 `modules` 的行为。不要在业务包目录中散落 `_test.go` 文件，也不要为测试新增生产导出 API。

`test_placement_architecture_test.go` 扫描 `platform/framework` 与 `platform/modules`，阻止散落测试回流。历史测试迁移或合并必须留下原文件到集中覆盖的对照记录；Issue #164 的首轮记录见 `issue_164_test_migration.md`。

## 执行

```bash
go test ./...
```

需要 PostgreSQL 的集成测试通过 `AINP_TEST_DATABASE_DSN` 显式启用；测试使用随机临时 schema，并在结束时清理：

```bash
AINP_TEST_DATABASE_DSN='host=127.0.0.1 user=ainp password=ainp dbname=ainp port=5433 sslmode=disable' \
  go test ./tests -run TestUserTenantUsernameMigration -v
```

## 真实大模型测试

涉及内置模型供应商与 AI 智能体的端到端测试需要真实 OpenAI 兼容供应商，通过以下环境变量显式启用；任一未设置时相关测试必须 `t.Skip`，不得失败，也不得回退到硬编码地址或密钥：

| 环境变量 | 内容 | 来源 |
| --- | --- | --- |
| `AINP_TEST_LLM_BASE_URL` | OpenAI 兼容 API 根地址（HTTPS，不含凭据，**不带 `/v1`**，框架 Adapter 自动拼接 `/v1/chat/completions` 等路径） | Gitea Actions Variables |
| `AINP_TEST_LLM_MODEL` | 测试用模型名称 | Gitea Actions Variables |
| `AINP_TEST_LLM_API_KEY` | 供应商密钥 | Gitea Actions Secrets |

- 变量在 Gitea 组织或仓库级 Actions Variables/Secrets 配置（建议组织级便于多仓库复用），由工作流 job `env` 以 `${{ vars.* }}` / `${{ secrets.* }}` 注入；容器内智能体只能经此途径感知，本地开发自行 export。
- 这个契约与编码代理（Codex）自身的 `OPENAI_API_BASE` / `OPENAI_API_KEY` / `OPENAI_MODEL` 严格区分：前者驱动本仓库被测应用，后者驱动编码代理，不得混用。
- 密钥禁止写入仓库、提交历史、日志或测试输出；测试断言与报错信息不得回显密钥。
- 新增依赖真实模型的测试时，沿用 `AINP_TEST_DATABASE_DSN` 的 skip 模式，并在测试内只从环境变量读取供应商配置。
