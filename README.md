<div align="center">

<img src="frontend/public/brand/ainp-logo.svg" alt="AINP Logo" width="80" />

# AINP · AI Native Platform

**让 AI 和员工用同一套业务规则办事。**

[在线体验](#在线体验) · [5 分钟 Docker Demo](docs/guides/docker-demo.md) · [4 分 22 秒视频](https://www.bilibili.com/video/BV1tcS4zcEMq/) · [开发文档](docs/development/README.md)

[![Release](https://img.shields.io/github/v/release/yzxingtu2026/ainp)](https://github.com/yzxingtu2026/ainp/releases)
[![License](https://img.shields.io/badge/license-source--available-orange)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.25-00ADD8?logo=go&logoColor=white)](platform/go.mod)
[![Vue](https://img.shields.io/badge/Vue-3-4FC08D?logo=vuedotjs&logoColor=white)](frontend/)

</div>

AINP 是面向企业软件和行业 SaaS 团队的 AI 原生开发平台。把一项业务操作注册为 **Action**，就能按需让后台页面、HTTP API、工作流、Agent 和 MCP 客户端复用它。开发者在一处定义权限、业务校验和审计规则，并决定哪些操作对 AI 开放、哪些需要人工确认。

## 在线体验

[打开 AINP 演示站](https://demo.ainp.yzxingtu.com/home) · [哔哩哔哩](https://www.bilibili.com/video/BV1tcS4zcEMq/) · [YouTube](https://www.youtube.com/watch?v=08PJ3qn0v-s)

- 用户名：`demo`
- 密码：`Demo@123`

公共演示站使用共享账号，请只用示例数据。想在自己的环境试用，可以[用 Docker 创建本地管理员](docs/guides/docker-demo.md)，无需模型密钥。

### 工作流动态演示

[![AINP 工作流动态演示：从自然语言需求到可视化流程](docs/demo/assets/ainp-workflow-demo.gif)](https://www.bilibili.com/video/BV1tcS4zcEMq/)

*从工作要求开始，AI 生成工作流节点和参数，开发者在画布中检查并调整流程。*

### 本地可复现示例

[![AINP 工作流试运行成功。手动触发后，并行统计未读数量、读取通知列表，再汇总输出。](docs/demo/assets/ainp-inbox-workflow.png)](docs/guides/docker-demo.md#复现图中的工作流)

*「我的未读通知」工作流在本地 Demo 中试运行。两个只读操作并行执行，汇总未读总数和最近五条未读通知。* [复现这条工作流](docs/guides/docker-demo.md#复现图中的工作流)

## 从一个业务动作看 AINP

员工问 AI「我有几条未读通知？」时，AI 怎么知道该查谁的消息？后台右上角的[通知铃铛](frontend/src/layouts/modules/global-header/components/notification-bell.vue)又该怎么查？

[通知模块](platform/modules/system/notifications/notification_register.go)把这项查询注册成 `system.notification_unread_count`。HTTP 入口是 `POST /api/v1/notifications/unread-count`，上图的「统计未读数量」节点引用同一个 Action。服务端根据登录身份查询当前用户的通知，调用方无需传入用户 ID。经授权的 Agent 和 MCP 客户端也可以调用该工具。

| 开发者定义什么 | 以通知查询为例 |
| --- | --- |
| **Capability** 组织业务能力 | 通知属于 `system` 能力域。 |
| **Action** 实现具体操作 | 统计当前用户的未读通知数，返回 `unread_count`。 |
| **Metadata** 描述谁能调用、如何调用 | 要求登录，声明 HTTP 路径、工具输入输出、只读属性和风险等级。 |

写操作还有额外约束。在[下游订单示例](platform/examples/downstream/modules/orders/catalog/register.go)中，`orders.create_with_image` 要求 `orders:create` 权限和幂等键，记录审计日志，并要求内部 Agent 在写入前请求确认。[订单服务](platform/examples/downstream/modules/orders/catalog/service.go)在同一事务中创建订单并绑定图片。

开发自己的业务模块，可以从 [Action 注册规范](docs/development/action-metadata.md)、[AI 工具开发](docs/development/ai-tool-development.md)和[下游应用装配](docs/development/downstream-composition.md)开始。

## 可以用它做什么

| 场景 | 入口与示例 |
| --- | --- |
| 给业务后台接入助手 | [AI 工作台](docs/development/global-ai-assistant.md)读取经服务端校验的[页面上下文](docs/development/page-context.md)，用户可以查看工具调用、确认操作、继续任务。 |
| 把重复工作编排成流程 | [工作流编辑器](docs/development/workflow.md)可组合业务动作、条件、循环、Agent 和[沙箱脚本](docs/guides/workflow-script-io.md)。[商品短片示例](docs/guides/workflow-product-agent.md)从商品图出发，生成文案、分镜和三段视频素材，需配置相应模型。 |
| 让助手参考企业资料 | [知识库](docs/development/ai-knowledge-runtime.md)支持中文 PDF、分块和向量检索。[个人记忆](docs/development/ai-memory-runtime.md)支持纠正与遗忘。 |
| 在多套行业应用中复用平台 | 通过 Go Module 和[前端基线](docs/development/frontend-downstream-composition.md)装配独立应用，共用[租户隔离](docs/development/tenant-data-access.md)、[角色权限](docs/development/role-management.md)和[审计](docs/development/audit.md)。 |

元智星图及合作伙伴已在医疗、餐饮、电商等领域使用 AINP。仓库包含平台和开发示例，具体行业功能由下游应用装配。

<details>
<summary>选型时可以参考哪些项目？</summary>

构建独立的 AI 应用可以了解 [Dify](https://github.com/langgenius/dify)，跨系统自动化可以了解 [n8n](https://github.com/n8n-io/n8n)，通过数据模型和表单搭建后台可以了解 [NocoBase](https://github.com/nocobase/nocobase)。如果团队正在开发业务系统，希望页面、工作流和 AI 共用一套业务逻辑，可以先用上面的通知和订单示例评估 AINP。

</details>

## 架构与开发

```text
管理后台 / AI 工作台      工作流       MCP 客户端
       │                  │              │
     HTTP API          流程节点       授权工具
       └──────────────────┼──────────────┘
                   Action Registry
               身份与权限 · 校验 · 审计
                          │
                业务模块 / 后台任务
                          │
             PostgreSQL + pgvector · Redis
```

- **后端**使用 Go、Gin、GORM 和 Eino。API 与 Worker 独立运行，[Agent Runtime](docs/development/ai-agent-runtime.md)负责分步执行、暂停与恢复，[后台任务](docs/development/background-jobs.md)通过 Asynq 分队列消费。
- **前端**使用 Vue 3、TypeScript、Vite、Pinia、Naive UI 和 Soybean Admin。工作台通过 SSE 接收执行事件。
- **外部客户端**可通过 [MCP 和 OAuth](docs/development/mcp-oauth.md)发现已授权的工具。工具能否执行还取决于当前身份、授权范围和操作风险。

<details>
<summary>从源码启动开发环境</summary>

准备 Go 1.25.6+、Node.js 20.19+、pnpm 10.5+、PostgreSQL 17（含 pgvector）和 Redis。下面各终端均从仓库根目录开始。

```bash
# 终端 1 · 仅首次复制配置，填写数据库、Redis 和本地密钥后启动 API
cd platform
cp -n configs/config.example.yaml configs/config.yaml
go run ./cmd/ainp
```

```bash
# 终端 2 · 启动前端
cd frontend
pnpm install
pnpm dev
```

访问 [本地开发站](http://localhost:9527)。若进入安装向导，完成初始化后重启 API。启用了后台任务且关闭内嵌 Worker 时，再用独立终端启动 Worker。

```bash
# 终端 3 · 独立 Worker
cd platform
go run ./cmd/ainp-worker
```

</details>

| 目录 | 内容 |
| --- | --- |
| [platform/](platform/) | API、Worker、迁移工具、[框架](platform/framework/)、[业务模块](platform/modules/)和[示例应用](platform/examples/) |
| [frontend/](frontend/) | 管理后台、AI 工作台与工作流画布 |
| [runner/](runner/) | [沙箱执行器](docs/development/sandbox-runner.md) |
| [deploy/](deploy/) · [docker/](docker/) · [scripts/](scripts/) | [Docker Demo](docs/guides/docker-demo.md)、[镜像构建与容器运维](docs/deployment/containers.md)、[二进制部署](docs/development/binary-deployment.md) |
| [docs/](docs/) | [开发规范](docs/development/README.md)、[Eino 运行架构](docs/architecture/eino-runtime.md)、[中间件扩展](docs/guides/eino-middleware.md)与[升级说明](docs/guides/eino-upgrade.md) |

## 路线图与贡献

已发布的变更见 [Releases](https://github.com/yzxingtu2026/ainp/releases)。规划中的方向包括插件市场、组织与部门层级、租户自定义域名和更多行业场景。

欢迎[反馈问题](https://github.com/yzxingtu2026/ainp/issues)或提交 Pull Request。反馈部署问题时，请附系统架构、镜像版本、复现步骤和脱敏日志。请勿上传 `.env`、令牌或业务数据。

`main` 为受保护分支，变更通过 PR 合入。提交前请检查前后端 CI。后端测试通过公开 API 覆盖，放在 [platform/tests](platform/tests/README.md)。调整公共能力时，请同步更新对应的[开发文档](docs/development/README.md)。协作约定见[团队规则](.agents/rules/main.md)。

## 许可证

[AINP License](LICENSE) 是源码可用（source-available）许可，含非商业条款和特定主体排除条款，未获 OSI 开源认证。

- 在许可范围内，个人学习、研究等非商业用途以及单一组织内部业务使用、开发、测试与评估免费。
- 对外销售、提供商业托管或 SaaS 服务、嵌入商业产品分发等用途需要单独书面授权。可通过[仓库 Issue](https://github.com/yzxingtu2026/ainp/issues)联系元智星图。
- 适用 [LICENSE](LICENSE) 第 2 条对 Anthropic 及相关主体和系统的限制。分发和衍生作品须保留许可要求，另有书面商业授权的按约定执行。

完整条件及免责声明以 [LICENSE](LICENSE) 为准。
