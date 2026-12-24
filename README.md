<div align="center">

<img src="frontend/public/brand/ainp-logo.svg" alt="AINP Logo" width="128" />

# AINP

**AI Native Platform — 面向企业业务的 AI 原生 SaaS 能力平台**

让 AI 成为企业系统的一级参与者：理解业务能力、编排标准动作、遵守治理边界。

[![Release](https://img.shields.io/badge/release-v0.8.0-blue)](https://github.com/yzxingtu2026/ainp/releases)
[![License](https://img.shields.io/badge/license-MITNC--NC-orange)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.25-00ADD8?logo=go&logoColor=white)](platform/go.mod)
[![Vue](https://img.shields.io/badge/Vue-3-4FC08D?logo=vuedotjs&logoColor=white)](frontend/)

</div>

---

## 简介

AINP 是一个以**业务能力（Capability）、标准动作（Action）和元数据（Metadata）**为核心的企业级应用平台。它提供一套可持续扩展的基础框架，让 CRM、OA、WMS、MES、SRM、BI、Agent Studio、Workflow Studio 和插件市场等产品共享统一的开发模型、运行时与治理体系。

传统企业软件围绕页面、接口和数据表组织功能，AI 只能作为外围助手接入。AINP 从一开始就把 AI 视为系统的一级参与者：AI 面向业务能力理解和规划，通过统一注册的标准动作执行操作，并始终遵守权限、租户、审批与审计边界。

AINP 已在元智星图及合作伙伴的多个系统中落地应用，涵盖医疗、餐饮、电商等多个领域，真实推动企业应用全面向智能组织转型。

## 产品演示

[![AINP 完整产品演示](docs/demo/assets/ainp-cover-1280x720.jpg)](https://www.bilibili.com/video/BV1tcS4zcEMq/)

完整演示（4 分 22 秒），涵盖 AI 操作业务系统、一句话搭建工作流、多模态生成与长期记忆：

- 📺 [哔哩哔哩（国内推荐）](https://www.bilibili.com/video/BV1tcS4zcEMq/)
- 🌏 [YouTube（海外）](https://www.youtube.com/watch?v=08PJ3qn0v-s)

### 在线演示

- 演示地址：https://demo.ainp.yzxingtu.com/home
- 用户名：`demo`
- 密码：`Demo@123`

## 核心特性

- **常驻 AI Workspace**：AI 工作区与业务工作区长期并存，在当前业务上下文中对话、发起任务、检查 Tool Call、处理审批。
- **Agent Runtime**：基于 [Eino](https://github.com/cloudwego/eino) 的 Run/Step 状态机、工具确认暂停、可靠恢复与分进程 Worker 拓扑。
- **Workflow Studio**：可视化流程编排，每个 Action 都是工作流节点，可组合人工操作、规则判断、AI 分析、审批与通知，并配有工作流 Copilot。
- **知识库**：多格式文档摄取（含中文 PDF）、CJK 友好分块、pgvector 向量检索、在线预览与编辑。
- **多模态生成**：图像、视频、音频生成统一接入多家供应商，同步/后台异步任务自动选路。
- **自主记忆**：索引 + 主题文件的长期记忆模型，支持观察沉淀、纠正更新与经验积累。
- **MCP 开放接口**：Streamable HTTP + OAuth 2.1（PKCE）授权，标准 MCP 客户端可直接发现并调用平台工具。
- **沙箱脚本执行器**：工作流脚本节点在隔离沙箱中运行，标准输入/输出契约，作业记录全程可查。
- **多租户与治理内建**：租户隔离、RBAC 权限、菜单自动生成、审计日志、高风险操作审批，从第一天生效。
- **下游组装**：业务项目以 Go Module + 前端基线组合出独立产品，共享平台内核并独立发布。

## 核心理念

平台围绕三个 Registry 构建统一的业务描述与运行机制：

| Registry | 回答的问题 | 内容 |
| --- | --- | --- |
| **Capability** | 企业「具备什么业务能力」 | 采购、库存、销售、审批、知识库、AI 对话等业务领域 |
| **Action** | 业务能力「如何执行」 | 所有操作的唯一标准入口，如 `purchase.create`、`inventory.in` |
| **Metadata** | 能力如何「治理与展示」 | 权限、菜单、审计、OpenAPI、AI/MCP 暴露策略、工作流配置 |

HTTP API、工作流、Agent Tool 和 MCP Tool 最终都调用同一个 Action。AI 不直接访问数据库，也不绕过业务规则。基于统一元数据，平台自动生成或装配路由、菜单、权限、文档、工具定义与审计能力。

业务开发者只需注册 Capability、Action 与 Menu：

```go
app.RegisterCapability(Capability{ID: "purchase", Name: "采购", Module: "erp"})

app.RegisterAction(Action{
    ID:      "purchase.order_create",
    Handler: CreatePurchaseOrder,
    Meta: Metadata{
        Capability: "purchase",
        Audit:      true,
        HTTP:       &HTTPMeta{Method: "POST", Path: "/api/v1/purchase/orders"},
        AI:         &AIMeta{ExposeTool: true, Risk: "medium"},
    },
})
```

字段约定见 [Action / Metadata 注册规范](docs/development/action-metadata.md)。

## 与同类开源项目的定位对比

AINP 与 [Dify](https://github.com/langgenius/dify)、[n8n](https://github.com/n8n-io/n8n)、[NocoBase](https://github.com/nocobase/nocobase) 各有侧重，互不替代：

| 维度 | Dify | n8n | NocoBase | AINP |
| --- | --- | --- | --- | --- |
| 核心定位 | LLM 应用开发平台 | 通用工作流自动化 | 低代码业务数据建模 | AI 原生企业业务平台 |
| AI 的角色 | 应用本身（聊天机器人 / Agent / RAG 管线） | 自动化节点（AI 能力嵌入流程） | 插件化助手能力 | 一级参与者：面向业务能力理解与规划，经标准 Action 执行 |
| 业务建模 | 以 AI 应用为中心，业务系统靠外部集成 | 以集成与自动化为中心，无业务能力模型 | 数据表 / 表单 / 页面，AI 以插件叠加 | Capability / Action / Metadata 三注册表，业务与 AI 共享同一模型 |
| 治理边界 | 应用级权限与日志 | 执行级凭据与日志 | 面向数据与页面的角色权限 | 多租户、RBAC、审计、高风险审批内建于运行时，对 AI 同等生效 |
| 典型场景 | 构建独立 AI 应用 | 连接系统、自动化流程 | 快速组装表单类管理系统 | AI 在治理边界内直接操作企业业务系统 |

一句话概括：Dify 解决「如何构建 AI 应用」，n8n 解决「如何连接系统」，NocoBase 解决「如何快速搭业务系统」，AINP 解决「**如何让 AI 以一级公民身份在治理边界内参与业务**」——HTTP API、工作流、Agent Tool 与 MCP Tool 调用同一个 Action，AI 不绕过业务规则、权限与审计。

选型建议：需要独立 AI 应用或通用自动化，Dify / n8n 更直接；需要以表单和数据为中心快速组装管理系统，NocoBase 更轻量；需要 AI 深度参与业务操作并受企业级治理约束，选 AINP。

## 整体架构

```text
                  Browser
        ┌────────────┴────────────┐
        │                         │
     Vue 3 SPA              AI Workspace
        │                         │
        └──────── API / SSE ──────┘
                  │
┌─────────────────────────────────────────────┐
│          AI Native Platform (Go)            │
├─────────────────────────────────────────────┤
│ Capability / Action / Metadata Registry     │
├─────────────────────────────────────────────┤
│ HTTP API │ MCP │ Workflow │ Agent Runtime   │
│ Scheduler│ Queue │ Notification │ Audit     │
│ Knowledge│ Memory │ Sandbox │ Config Center │
├─────────────────────────────────────────────┤
│ System │ Tenant │ Permission │ Operations   │
│ 行业应用（医疗 / 餐饮 / 电商 等）            │
├─────────────────────────────────────────────┤
│ PostgreSQL + pgvector │ Redis │ Asynq       │
└─────────────────────────────────────────────┘
```

AI 执行链的核心约束：

- AI 只通过已注册的 Action 执行业务操作。
- Action 统一应用鉴权、租户隔离、校验、审计和事务规则。
- 复杂任务通过 Workflow 编排，而非由模型自由串联数据库操作。
- 高风险操作必须支持审批、人工确认和完整追踪。

运行架构详见 [Eino Runtime](docs/architecture/eino-runtime.md)。

## 快速开始

### Docker Compose 演示部署

环境要求：Docker 24+ 与 Docker Compose v2。

```bash
git clone https://github.com/yzxingtu2026/ainp.git
cd ainp

cp deploy/demo/.env.example deploy/demo/.env
# 编辑 deploy/demo/.env：
#   - 替换全部示例密钥（POSTGRES_PASSWORD / JWT_SECRET / CREDENTIAL_ENCRYPTION_KEY 等）
#   - AINP_IMAGE_TAG 固定为正式版本，如 v0.8.0
#   - PUBLIC_BASE_URL 填实际访问的 HTTPS 同源地址（不带尾部斜杠）

docker compose --env-file deploy/demo/.env -f deploy/demo/compose.yaml up -d

# 校验：status 为 ok 且 version 与部署 Tag 一致
curl -fsS "$PUBLIC_BASE_URL/healthz"
```

演示栈包含 API、通用 Worker、AI Worker、PostgreSQL（pgvector）与 Redis，Web 镜像内置同源反向代理。生产部署的 TLS 透传、MCP 路径、迁移与备份约定见 [容器部署基线](docs/deployment/containers.md)；原生二进制部署见 [二进制部署 SOP](docs/development/binary-deployment.md)。

### 本地开发

环境要求：Go 1.25+、Node.js 20.19+、pnpm 10.5+、PostgreSQL 17+（含 pgvector）、Redis。

```bash
# 后端 API
cd platform
cp configs/config.example.yaml configs/config.yaml   # 按本地环境修改数据库/Redis 等配置
go run ./cmd/ainp

# 独立 Worker（另开终端）
go run ./cmd/ainp-worker

# 前端（另开终端）
cd frontend
pnpm install
pnpm dev
```

后端目录与模块边界见 [backend-layout](docs/development/backend-layout.md)，前端技术栈约束见 [frontend-stack](docs/development/frontend-stack.md)。

## 技术栈

| 层 | 选型 |
| --- | --- |
| 后端 | Go · Gin · GORM · Eino · Asynq · gocron |
| 前端 | Vue 3 · TypeScript · Vite · Pinia · Naive UI · Soybean Admin · Monaco · Tiptap · ECharts |
| 数据 | PostgreSQL 17+（pgvector）· Redis |
| 协议 | 统一 API 信封 · OpenAPI · MCP（Streamable HTTP + OAuth 2.1）· SSE |

## 项目结构

```text
ainp/
├── platform/                 # Go module: github.com/yzxingtu2026/ainp/platform
│   ├── cmd/                  # ainp(API) / ainp-worker / ainp-migrate / ainp-archcheck
│   ├── framework/            # action, aiagentruntime, aiknowledge, aimemory,
│   │                         # workflow, mcpserver, sandboxrunner, tenant, audit...
│   ├── modules/              # system, operations, ai, workflow, demo
│   ├── configs/
│   ├── migrations/
│   └── tests/                # 公开 API 集成测试与真实模型测试契约
├── frontend/                 # Soybean Admin + Naive UI 管理端与 AI Workspace
├── deploy/                   # 演示 Compose 与部署基线
├── docker/                   # backend / web 镜像构建
├── docs/                     # 架构、开发与部署文档
└── scripts/                  # 发布与工程脚本
```

## 文档

- [开发规范索引](docs/development/README.md) — Action/元数据、多租户、审计、附件、Outbox、设置系统等公共约定
- [Eino 运行架构](docs/architecture/eino-runtime.md) · [中间件扩展](docs/guides/eino-middleware.md) · [升级指引](docs/guides/eino-upgrade.md)
- [容器部署基线](docs/deployment/containers.md) · [二进制部署 SOP](docs/development/binary-deployment.md)
- [测试环境契约](platform/tests/README.md) — 真实 LLM 测试环境变量与数据库夹具约定

## 路线图

- **已交付（v0.8.0）**：平台核心（三 Registry、多租户、RBAC、审计）、AI Workspace、Agent Runtime、Workflow Studio、知识库、多模态生成、自主记忆、MCP 开放接口、沙箱执行器、下游组装与发布链路。
- **行业落地**：已在元智星图及合作伙伴的多个系统中应用，涵盖医疗、餐饮、电商等领域，持续推动企业应用向智能组织转型。
- **规划中**：Plugin Marketplace、Organization/Department 层级、租户自定义域名、更多行业场景覆盖。

## 参与贡献

欢迎提交 Issue 与 Pull Request。

- `main` 为受保护分支，所有变更通过 PR 合入；提交前请确保后端与前端 CI 门禁通过。
- 后端测试统一放置在 `platform/tests`，通过公开 API 覆盖；真实模型测试按 [测试环境契约](platform/tests/README.md) 编写，环境变量缺失时优雅跳过。
- 新增或调整公共能力时，请同步更新 `docs/development/` 对应规范。
- 团队协作与 Agent 规则见 `.agents/rules/`。

## 许可证

本项目采用 **[AINP License](LICENSE)**：以社区最新的 [MIT + NO CLAUDE（MITNC-1.0）](https://github.com/the-shop/mitnc) 许可证为基底，附加非商业条款。要点：

- **学习免费**：个人学习、研究、实验、教育与非营利使用完全免费，可自由使用、修改与分发。
- **组织内部免费**：任何组织（含商业公司）内部业务使用、开发、测试与评估免费。
- **商业需授权**：对外销售、提供托管/SaaS 服务、嵌入商业产品分发等商业使用，需取得单独的商业授权（通过仓库 Issue 联系）。
- **禁止 Claude 使用**：完整保留 MITNC Section 2 —— Anthropic, PBC 及其关联方、Claude 系列模型与爬虫不得以任何方式使用本作品（含训练、评估、蒸馏），并含明确的 TDM 退出声明。
- 分发与衍生作品须保留上述条款（商业授权除外）。

> 说明：因含非商业与排除条款，本许可证属于 source-available 许可，并非 OSI 认证的开源许可证。本软件按「现状」提供，不附带任何担保。