# 原生二进制发布与阿里云 ECS 部署 SOP（v1）

关联：Issue #352。此协议适用于 AINP 及遵守公开 Host/配置/迁移契约的下游项目。

> **验收状态（2026-09-27）：Linux CI、OIDC/OSS、测试 ECS 外部 RDS/Tair 场景，以及 A → B → A → B 更新/兼容回滚正常路径已验证。** 具体证据和未验收项见第 10 节；不等同于生产、高可用、灾备或证书自动续期验收。不能直接把已有 Windows/Compose 生产环境交给 `init`。
> v1 是**单项目、单 ECS、有维护窗口**部署，不承诺零停机或任务无中断。不创建 ACR，不构建应用容器镜像，不部署运维面板。

## 1. 组成与边界

```text
PR CI → Linux/CJK 门禁（不在合入 main 后重复运行）
正式 SemVer Tag → 原生构建 → 私有 OSS 不可变发布包 → GitHub Release 元数据
管理员部署命令 → 阿里云 CLI → 固定版本 ECS 启动模板（仅首次）→ 云助手
  → 校验发布包 → systemd API + Worker + AI Worker / Nginx 静态 Web
```

- 三个可执行文件：`api`、`worker`、`migrate`。通用 Worker 与 AI Worker 共用同一个 `worker`，队列/并发不同。Web 是静态文件，没有 Node 常驻进程。
- 初始支持 Ubuntu **22.04 / amd64**、PostgreSQL **17 + pgvector**、兼容 Asynq 的 Redis（需认证与 Lua）。不是任意 Linux 通用包。
- MuPDF 1.28.2 必须保留完整 CJK 字库，复用已校验源码构建脚本；使用 `extlib,static`，不等于所有 glibc 依赖都静态链接。原生包仍可能较大，不能用格式转换承诺体积降到某个数值。源码下载默认先访问 mupdf.com，传输失败后改用 ArtifexSoftware 官方 GitHub Release；`MUPDF_URL` 和 `MUPDF_FALLBACK_URL` 可分别覆盖主、备用源，显式设置 `MUPDF_FALLBACK_URL=` 可禁用降级。两条路径均使用同一固定 SHA256 校验，校验失败不得继续构建；连接和总超时可通过 `MUPDF_CONNECT_TIMEOUT`、`MUPDF_MAX_TIME` 调整。
- 发布只传包，不自动更新生产。管理员显式执行 `--apply` 才会创建付费资源或改生产；默认仅打印计划；`--version` 会只读查询 GitHub，不调用阿里云 API，`--release` 计划完全离线。
- 基础设施容器可以保留：**不构建应用镜像不代表必须去掉 PostgreSQL/Redis 容器**。
- 本版不创建数据库、Redis、VPC、安全组、RAM/OIDC、OSS、域名记录或签发证书。这些是可复用的公司基础设施/启动模板前置条件，不在每次应用发布中重新创建。
- 不自动清理 ECS、磁盘、旧版本或备份；避免意外销毁。费用预算、保留周期与磁盘告警需平台管理员设置。


### 构建前运行时资产钩子（Issue #382）

项目仅在 `deploy/linux/build.json` 显式加入以下字段时启用。未声明时原生构建不会安装 DVC，也不会读取资产配置或要求凭据：

```json
"pre_build_hook": {"type": "runtime-assets", "config": "deploy/linux/runtime-assets.json"}
```

`runtime-assets.json` 属于项目文件，不在公共基线哈希清单中。示例结构如下，所有值均为占位，摘要与字节数需对应真实文件；`pointer` 必须只声明一个 DVC 输出（单文件或目录），`source` 是输出文件或目录下的明确文件；`destination` 必须位于 `web_apps` 某个 `source_dir/public/` 下（单 Web 可使用 `frontend_dir`）。以下目录指针结构对应下游 #412，大小与摘要取自该资产验收记录：

```json
{
  "schema": 1,
  "remote": "modelstore",
  "assets": [{
    "pointer": "assets/blender-ip/xiezai-3d/v0.1.4/exports.dvc",
    "source": "assets/blender-ip/xiezai-3d/v0.1.4/exports/xiezai-ip-v0.1.4-validation.glb",
    "destination": "apps/bigscreen/public/ip/xiezai-ip-v0.1.4-validation.glb",
    "size": 55262872,
    "sha256": "f68cfb32da90de98520e8a8cbf906ee4647314e2fb85ba21a447a4aff65f72419"
  }]
}
```

先在项目 `.dvc/config` 声明 `oss://` 远端，并提交资产 `.dvc` 指针；远端本身不含凭据。`release-binaries.yml` 和 `test-native-release.yml` 可将仓库 Secrets `AINP_ASSET_STORE_KEY_ID`、`AINP_ASSET_STORE_KEY_SECRET`、`AINP_ASSET_STORE_ENDPOINT` 分别传至 reusable workflow 的 `asset-store-key-id`、`asset-store-key-secret`、`asset-store-endpoint`。三者缺一则 fail-closed；给这个身份仅授予相应 DVC OSS 前缀的读取/列举权限，禁止写入、删除与跨项目读取。构建 Job 将三者映射到钩子进程；DVC 的输出被抑制，不生成 `.dvc/config.local`，脚本只打印非敏感摘要。DVC 只拉取配置中的明确指针，不使用无目标的 `dvc pull` 或目录递归拉取。

本地离线校验：先通过安全渠道准备与指针一致的 `source` 文件，再执行 `python3 scripts/deployment/fetch_runtime_assets.py --config deploy/linux/runtime-assets.json --offline`。联网本地构建从 shell 环境传入上述三个 `AINP_*` 变量，去掉 `--offline`；不要将凭据写进 JSON、Git 或 shell 调试日志。CI 在 `package.py` 前验证原文件与复制后的目标文件的正数大小和 SHA-256，任何失败都阻止打包；打包后仅清理声明的工作区源文件及 CI Job 的 DVC 缓存；目录输出中的其他文件不复制进发行包。若需本地清理，显式运行同命令并传 `--cleanup`。发布包的 `release.json` 逐文件校验 Web 资源，回滚必须选用上一完整发布包。

验收逐层进行：本地离线测试验证配置和字节；CI 验证真实 DVC 远端读取与发布包中的 Web 资源；测试 ECS 验证安装/回滚发布包；浏览器实际请求当前版本 GLB 并加载成功仍需单独验收。离线测试通过不代表云端身份、ECS 或浏览器通过。

## 2. 公司级一次性准备

### 2.1 三种权限分离

1. **CI 发布身份**：公网 GitHub 优先用 OIDC 换取短期 STS；纯内网 forge 可使用专用 RAM 子用户的静态 AK/SK。原生包 release 前缀只允许列举、`oss:PutObject` / `oss:GetObject`（重试核验），禁止删除；商户 APK 回滚前缀可额外允许 `oss:PutObjectAcl` 与 `oss:DeleteObject`。不要授予 ECS 或配置/数据库备份读取权限。
2. **管理员部署角色**：本地 Alibaba Cloud CLI profile 使用短期凭证/角色；按地域、项目标签约束 `ecs:RunInstances`、`ecs:DescribeInstances`、`ecs:RunCommand`、`ecs:DescribeInvocationResults`、`ecs:DescribeCloudAssistantStatus` 及指定实例角色的 `ram:PassRole`。RunCommand 是 root 执行权限，绝不能交给公开 PR。
3. **ECS 实例 RAM 角色**：仅读当前项目 release/config 对象，写/读（幂等核验用）自己的 backup 前缀；不允许上传/覆盖 release、删除备份或管理 ECS。通过 **IMDSv2** 获取短期凭证，不写长期 AK。

OIDC 信任策略必须约束公司 GitHub 组织、仓库及 `release` environment 的 subject/audience；GitHub `release` environment 设置允许正式 Tag、保护规则/审批。仅配置 action 输入不等于已经建立信任关系。

OSS：私有桶、禁止公共 ACL、启用服务端加密；release 与配置/备份最好分桶。按项目分前缀。对象默认禁止覆盖；发布先上传包，最后上传 `reference.json` 完成标记。当前发布协议依赖 `x-oss-forbid-overwrite`；OSS 开启或暂停版本控制时该请求头不生效，不能用版本控制替代禁止覆盖。优先使用未开启过版本控制的发布桶；已有版本控制桶需另行验证服务端禁止覆盖策略，连接测试通过后再发布。备份桶的版本控制/保留策略单独配置。实例通过 target 的 `release_oss_endpoint` 指定同地域 HTTPS 内网 endpoint（只改访问端点，不改变桶、对象或校验和）；GitHub Runner 使用发布用公网 endpoint，Release reference 保留发布端点。

> 实例上的进程可接触实例身份，IMDSv2 不是 UID 隔离。业务进程/任意插件不应被视为不可信租户；需要更严格隔离时增加主机 IMDS 访问控制/专用身份代理，不把多个互不信任项目放在同一 ECS。

### 2.2 首次配置后的 OSS 连接测试

先运行 `Check OSS Release Access`，无需构建应用或创建正式 Tag。工作流复用 `release` environment 的 OSS 变量，并按仓库配置选择 OIDC 或静态 AK/SK，手动执行，PR CI 不访问云资源。

- 工作流文件必须先通过 PR 进入默认分支，GitHub 才开放 `workflow_dispatch`。合入前只能做离线测试，不能把它记录成真实云端通过。
- 在 `release` environment 设置允许 `main`（手动预检）及正式版本 Tag 的部署规则，并按团队权限配置审批；不要为方便测试向所有分支开放发布角色。
- Actions → **Check OSS Release Access** → **Run workflow** → 选择 `main`，project 填 `ainp`。下游使用与其 RAM 目录授权一致的项目名。
- 检查 OIDC 换证、Put/Get/Head、同内容重试与不同内容禁止覆盖。测试对象为 `releases/ainp/_checks/<随机ID>/probe.txt`（前缀/项目可配置），无发布 manifest/reference，无法作为部署包使用。
- 测试只留一份几十字节的对象，不申请删除权限。可由管理员定期清理 `_checks/`，不会触碰正式版本。
- STS 步骤失败时检查 issuer/audience/subject/角色信任；OSS 403 时检查角色策略与 Bucket 策略；覆盖保护失败时检查 Bucket 版本控制及服务端保护配置。失败不得继续正式发布。

```bash
gh workflow run check-oss.yml --ref main -f project=ainp
```

连接通过仅证明发布身份和 OSS 路径可用。应用构建、真实测试 ECS、数据库和 Worker、更新回滚仍需独立验收；本入口不会创建 ECS、发布正式 Tag 或放宽生产对 `-ci` 包的限制。

### 2.3 测试原生发包

合入默认分支后，使用 `Test Native Release` 手动验证完整的“Linux 构建 → 私有 OSS”链路。工作流只允许从项目配置的默认分支运行（AINP 为 `main`），版本固定为 `v0.0.0-ci`，先验证本地包的 manifest、归档、SHA256 和安全解包，再通过同一发布身份上传并逐对象读回验证四个文件。它不会创建 GitHub Release、ECS 或生产变更。

测试对象路径为 `releases/ainp/v0.0.0-ci/<commit>/`。重复运行同一提交必须命中不可变对象的同内容重试；不同内容或覆盖保护失败必须失败。`cloud.py` 仅允许 `-ci` 包进入明确标记为 `environment=test` 的测试环境；生产初始化、更新和回滚仍必须使用稳定版本。

Actions → **Test Native Release** → **Run workflow**，分支选择 `main`，版本保持默认 `v0.0.0-ci`。测试发包通过后才进入测试 ECS；通过不等于真实 ECS、数据库、Worker、Nginx/SSL 验收。

测试包使用 OSS 发布完成后的 `reference.json`。Actions 的 `test-native-release` 构建附件在发布前上传，其中的引用可能没有 `oss`、`key`，不能直接用于 `cloud.py`。按工作流 commit 从 `releases/ainp/v0.0.0-ci/<commit>/reference.json` 获取，分别保存 A/B；同为 `v0.0.0-ci` 时用 commit 和 SHA256 区分。每个发布引用下载一次后可以重复用于 plan、apply 和回滚，不必每次运行都重新下载。

### Web API 地址与构建约束

生产 Web 使用当前页面同源地址：`VITE_SERVICE_BASE_URL=/`、`VITE_OTHER_SERVICE_BASE_URL={"demo":"/"}`，由 Nginx 转发 API、附件、OAuth 和 SSE 请求。`frontend/.env.prod` 默认同源；原生 `package.py` 打包时还会显式覆盖构建机同名环境变量，与存量 Docker 构建保持一致。本地 `pnpm dev` 继续使用 `.env.test` 的 loopback 后端和开发代理。

这些 Vite 变量会编译进静态 JS；修改 ECS 环境变量、target/private 配置或重启服务不会改变已发布 Web 的请求地址。若旧包误编入 `127.0.0.1:8080`，必须从修复后的提交重新构建完整包，以新的 commit/reference 执行现有 ECS 的 `update`，不要重新 `init`，也不要覆盖原有不可变 OSS 包或单独替换 Web 破坏版本与校验和一致性。测试环境可继续使用 `v0.0.0-ci`（新 commit 路径），无需创建正式版本 Tag。

### 2.4 ECS 启动模板

使用**数字版本**，禁止 `Latest`/`Default`。模板应固定并评审：

- Ubuntu 22.04 amd64 系统镜像、按量规格、磁盘类型/容量/删除策略、VPC/交换机/安全组。
- 仅开放公网 80/443，SSH 按管理员来源限制或不开放；API 仅监听 127.0.0.1；数据库/Redis 不能暴露公网。
- 公网 IP/EIP、出口/NAT/带宽计费策略由模板/平台预先规划。控制器不自动申请 EIP 或修改 DNS。
- 云助手 Agent 已装且可连通；实例 RAM 角色正确；控制器创建时强制 PostPaid、IMDSv2 required。已有 ECS 必须使用 PostPaid，或在绑定 `instance_id` 的 target 中显式设置 `"allow_prepaid": true` 接受 PrePaid；两者都须使用正确角色。
- 可访问 Ubuntu/PGDG apt、PyPI、OSS 与元数据服务。首次装 Nginx、Python venv、PG17 client 等；依赖准备成功后复用，不在每次更新重复 apt 安装。bootstrap 在首次 apt 操作前，仅将 Ubuntu 官方 `archive.ubuntu.com`/`security.ubuntu.com` 源切换到阿里云 ECS VPC 内网镜像 `http://mirrors.cloud.aliyuncs.com/ubuntu`；不会改写 PGDG 或其他第三方源。
- 配置需要的数据库 CA 证书已存在且服务用户可读。ECS 启动模板不应该硬编码数据库密码、JWT 或管理员密码。
- 如果使用本机 PG/Redis 容器：模板/独立基础设施脚本启动固定版本、持久化目录与认证，端口发布到 **127.0.0.1**；Docker 引擎/数据库生命周期不由应用脚本维护。数据库容器需随开机启动且应用服务启动前可用。

一个目标文件绑定一个项目/环境/实例。已有实例须有 `ainp-project=<项目>`、`ainp-environment=<环境>` 标签。指定 `instance_id` 可跳过购买；若实例是包年包月（PrePaid），还须删除 `launch_template`、设置 `"allow_prepaid": true`，未声明时保持 fail-closed。控制器在实际执行 update、rollback 和 status 时复核 `ExpiredTime` 与 `OperationLocks`：已到期、到期时间缺失/无效、欠费等操作锁都会阻止部署；有效实例会输出 UTC 到期时间供维护窗口确认。未知 `InstanceChargeType` 一律拒绝。这不是把任意现有业务环境自动迁移进来。

## 3. 仓库 CI / 发布配置

GitHub environment **release** / Gitea 仓库级 variables 配置变量：

| 变量 | 含义 |
|---|---|
| `OSS_BUCKET` | 私有发布桶 |
| `OSS_ENDPOINT` | CI 可达的 HTTPS OSS endpoint |
| `OSS_PREFIX` | 例如 `releases`，不以 `/` 开头 |
| `ALIBABA_CLOUD_OIDC_PROVIDER_ARN` | 公司 RAM OIDC provider |
| `ALIBABA_CLOUD_RELEASE_ROLE_ARN` | 受限 CI 发布角色 |

发布凭证支持两种互斥路径：

- **OIDC（GitHub 推荐）**：不配置下述静态 Secrets，同时完整配置 `ALIBABA_CLOUD_OIDC_PROVIDER_ARN` 与 `ALIBABA_CLOUD_RELEASE_ROLE_ARN`。工作流保持现有 OIDC 换取临时凭证的行为。
- **静态 AK/SK（Gitea）**：复用 yzxingtu 组织级 Secrets `XINGTU_ALIBABA_CLOUD_DEPLOY_ACCESS_KEY_ID` 与 `XINGTU_ALIBABA_CLOUD_DEPLOY_ACCESS_KEY_SECRET`，组织内仓库自动继承，无需仓库级配置。两者必须成对存在；工作流将优先使用静态凭证，不要求 OIDC 变量或 issuer 可从公网访问。任何一种静态 Secret 单独存在都会立即失败，错误信息只报告缺失字段，不输出凭证值。ainp 经所有者决定（2026-12-08）不另建发布身份，而是在组织部署凭证上附加自定义 policy `ainp-release-oss`，仅授 `yzxingtu/releases/ainp/*` 的 Put/Get（不含 Delete，保持不可变），经 Check OSS Release Access 探针验证；下游新建发布身份仍按下述发布专用原则收窄。

新建发布身份必须是发布专用 RAM 子用户，不与管理员或 ECS 身份共用；ainp 按上述所有者决定例外（部署凭证附加收窄 policy，不新建身份）。aguo 发布身份同时承担原生包和商户 APK 发布：原生包写入 `yzxingtu` bucket 的 `releases/aguo-ai-dining/*`，商户 APK 写入 `aguo` bucket 的 `androidapk/*`。以下 policy 按两个前缀分别授权；原生包不允许删除，商户 APK 因发布回滚需要额外允许设置对象 ACL 和删除。其他项目应替换 bucket/前缀并按实际发布操作收窄，禁止跨项目前缀权限：

```json
{
  "Version": "1",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": ["oss:ListObjects"],
      "Resource": ["acs:oss:*:*:yzxingtu"],
      "Condition": {
        "StringLike": {
          "oss:Prefix": ["releases/aguo-ai-dining/*"]
        }
      }
    },
    {
      "Effect": "Allow",
      "Action": ["oss:GetObject", "oss:PutObject"],
      "Resource": ["acs:oss:*:*:yzxingtu/releases/aguo-ai-dining/*"]
    },
    {
      "Effect": "Allow",
      "Action": ["oss:ListObjects"],
      "Resource": ["acs:oss:*:*:aguo"],
      "Condition": {
        "StringLike": {
          "oss:Prefix": ["androidapk/*"]
        }
      }
    },
    {
      "Effect": "Allow",
      "Action": [
        "oss:GetObject",
        "oss:PutObject",
        "oss:PutObjectAcl",
        "oss:DeleteObject"
      ],
      "Resource": ["acs:oss:*:*:aguo/androidapk/*"]
    }
  ]
}
```

静态凭证属于长期凭证：在 forge Secrets 中保存，不写入变量、配置文件或日志；建立固定轮换周期并记录责任人。轮换时先创建新 AK/SK、更新两个 Secrets，再运行 `Check OSS Release Access` 和 `Test Native Release` 验证读写与不可变重试，确认通过后立即禁用并删除旧 AK/SK。若验证失败，恢复旧 Secrets 并保持旧凭证有效直至问题定位完成。

发布说明固定使用不调用模型的 `commit-record` 提交记录版式，完全由 Git 提交事实生成；AI 分类摘要路径与 `RELEASE_NOTES_*` 变量/Secret 已整体移除。OIDC 联合身份仅 GitHub 可用，自建 Gitea 上的发布凭证复用组织级静态 AK/SK Secrets（`XINGTU_ALIBABA_CLOUD_DEPLOY_ACCESS_KEY_ID` / `XINGTU_ALIBABA_CLOUD_DEPLOY_ACCESS_KEY_SECRET`）。

- `.github/workflows/native-build.yml`：可复用构建（不持有云权限）。Go/Node/pnpm、固定 MuPDF，CJK 测试、CLI 启动 smoke、动态库检查、前端构建、SHA256 清单。
- `.github/workflows/ci.yml`：只监听 Pull Request，仅保留 backend/frontend 两个运行时门禁（并发优先留给自动编码/审查），纯文档/规则变更秒级空转成功保留检查名。repository-gates、原生构建与下游原生夹具见 `daily-verification.yml`（每日 07:00 + 手动）；发布工作流构建前跑契约单测兜底。独立 windows-timezone job 已移除：嵌入时区行为测试随 backend `go test` 在 Linux 执行（探针移除外部 zoneinfo），Windows 二进制嵌入由交叉编译符号检查验证。合入 `main` 不再重复运行完整构建；分支保护与 `required_checks` 须要求现行 PR checks 全名，不能仅删除旧 job 而不更新规则。
- `.github/workflows/release-binaries.yml`：根 Tag 与 `platform/` Tag 同提交，并通过 GitHub API 找到产生该 `main` 提交的已合并 PR，再校验该 PR head 的完整 CI 成功；私有 OSS 发布成功后发布 GitHub Release。已发布 Release 重跑跳过，不重新生成或覆盖包。支持 `workflow_dispatch` 手动输入版本号一键发布：配对 Tag 已存在时走重跑路径；不存在时先校验默认分支 HEAD 的已合并 PR 必需 CI 与 OSS 配置，再由工作流以固定 CI 身份（`ainp-release`）原子创建配对 annotated Tag 并继续构建/发布（构建/发布始终检出 Tag 对应提交，不移动 Tag；CI 推 Tag 若再触发 tag push 运行，由同版本并发组与已发布跳过兜底）。发布成功（或已发布跳过）后 `mirror` job（仅限平台仓库 `yzxingtu/ainp` / `yzxingtu2026/ainp`，防止下游受管工作流副本把自身 ref 推入 AINP 镜像）快进 main 分支、原子同步配对 Tag 并读回校验同提交，再镜像 Release 元数据（notes 与受管附件含 `deployment-baseline.json`）到 GitHub，已完整则校验跳过；保障下游经 github.com module path 消费新版本、importer 可从 GitHub Published Release 取得基线清单。ref 只补/快进不移动，同步失败可在同版本重跑时自愈。`deployment-baseline.json` 的生成与 validate 必需附件集合同时认 Gitea 规范名与 GitHub 镜像名。Gitea「重跑失败 jobs」不恢复未重跑 job 的 needs outputs：publish 的发布身份改从构建产物 reference.json 解析（validate 已门禁），mirror 版本取 `inputs.version || github.ref_name` 并自解析 Tag sha，两条路径均重跑安全。
- `.github/workflows/test-native-release.yml`：仅允许项目默认分支手动运行固定 `v0.0.0-ci`，验证完整包上传和 OSS 读回；不创建 Release/ECS。该包只能用于 `environment=test` 的真实 ECS 验收，不能用于生产部署。
- 不再有 GHCR 推送/SSH 自动演示部署。旧 Docker/Compose 文件仅为存量兼容，不属于新发布主路径。
- 发布入口二选一：仓库根目录 `python3 scripts/release.py vX.Y.Z`（需干净且同步项目默认分支），或在 Actions 页面对 Release Binaries to OSS 手动输入未使用的版本号一键发布（Gitea/GitHub 通用）。失败重跑对已推送的配对 Tag 手动触发工作流，不重推 Tag：GitHub 用 `python3 scripts/release.py vX.Y.Z --dispatch`，Gitea 在 UI 输入同一版本号。

发布包只有 `bin/*`、`web/*` 和 `release.json`；源码、私有配置、数据库密码、证书私钥、state、附件不得混入。`reference.json` 记录项目/版本/commit/平台/OSS key/包 SHA256，从**可信 CI Release**取得，不从用户提交或未经审核消息复制；SHA256 是完整性校验，不替代来源信任或签名。

## 4. 环境配置与数据库

复制 `deploy/linux/target.example.json` 为已忽略的 `target.local.json`；复制 `private.example.json` 到安全位置，仅填真实配置后上传**私有配置桶**。用 SHA256 固定配置对象。目标文件仅有资源标识与哈希，没有 AK/数据库密码；也不建议公开。

- `JWT_SECRET`：至少 32 字符随机秘密。
- `CREDENTIAL_ENCRYPTION_KEY`：**32 随机字节的标准 Base64 编码**（例如 `openssl rand -base64 32`）。不能随应用升级更换，否则既有加密凭证无法解密。
- 外部 PG：`database_mode=external`。示例默认用于专用网络 RDS，显式设置 `sslmode=disable`，无需 CA；部署者负责确认使用内网地址及 VPC/安全组隔离。公网或需要 TLS 的连接使用 `sslmode=verify-full sslrootcert=<已安装的 CA 文件>`。预检只接受这两种明确选择，不自动降级 TLS；应用与 pg_dump 复用同一 DSN。
- 本机容器 PG：`database_mode=local-container`，DSN 用 `host=127.0.0.1 port=<映射端口> ... sslmode=disable`。**不能沿用 Compose 内的 `host=postgres`**。同网络另一 ECS 上的容器 PG 使用 external 模式，并按上述网络边界显式选择 SSL 模式。
- 两种模式都不自动删除/创建数据库，必须先准备空数据库（首次）或已安装的同项目数据库（更新），并提供 migrations/pgvector 必要权限。预检 PG17、vector 可用、Redis 认证/Lua。
- `vector` 必须在 **DATABASE_DSN 指向的目标数据库**中已安装；RDS 支持/提供插件不等于该库已安装。由有权限的数据库管理员在该库执行 `CREATE EXTENSION IF NOT EXISTS vector WITH SCHEMA public;`，再查询 `pg_extension` 确认 `vector` 的 schema 为 `public`。重建数据库后需要重新安装，不能沿用旧库的安装结论。当前自动预检只查 `pg_available_extensions`，不能替代安装和权限检查；应用账号无创建扩展权限时，遗漏此准备会在 setup 中返回 HTTP 500 并留下部分基础表。
- 新 ECS 的内网 IP 会变化。部署前验证启动模板的 VPC/vSwitch 与 RDS/Tair 连通，以及数据库访问控制是否覆盖新实例；按实例实际支持的关联安全组或受限专用网段配置，不依赖已销毁 ECS 的单个 IP。TCP 端口可达后仍需验证应用凭证、数据库和 Redis 队列能力。
- 私有配置顶层 `redis_db` 为可选非负整数，省略时为 **0**，例如 `"redis_db": 1`。不要写入 `env.REDIS_DB` 或在 `REDIS_ADDR` 后附 `/1`；地址仍为 `host:port`。同一个值用于主机 Redis 预检、API/两个 Worker 共用的 `app.json` 及首次 setup 请求；安装 state 保存选定 DB，重启继续读取同一配置。
- 多个独立应用/环境共用 Redis 实例时，各自分配不同逻辑 DB。AINP 默认队列没有项目命名空间，同地址、同 DB、同队列的 Worker 会竞争消费任务；不同 project/域名/PostgreSQL 库不能提供队列隔离。逻辑 DB 仅隔离键空间，不隔离内存、性能、故障或管理权限；生产按需求使用独立实例。
- DB 编号是否可用以目标服务为准，不假设所有实例都有 16 个 DB。Redis Cluster 仅支持 DB 0，其他托管规格需确认 SELECT/Lua/Asynq 能力；预检连接指定 DB，服务拒绝该 DB 时明确失败，不回退到 0。
- 在**首次部署前**选定 `redis_db`，将完整 private JSON 上传私有配置桶并更新 target 的 key/SHA256。回滚继续使用主机现有 private 配置。更新会从 target 指定的 OSS 对象下载并校验私有配置，目前只允许 `AGUO_DEPLOYMENT_TENANT_ID` 改变；不会自动换 DB 或迁移队列。已安装应用改 DB 需独立维护方案：停 API/两个 Worker、审计旧队列及重试/定时任务、协调 app 配置与安装 state 并验证恢复，不能仅修改本地 JSON 后运行 update。
- `backup_oss` / `backup_prefix` 是迁移前 PG custom-format 逻辑备份目的地。备份上传并校验后才迁移。
- 私有配置首次写入 `/etc/<project>/private.json`，root-only；服务仅能读取受限 runtime/app 配置。更新按 target 的 OSS key/SHA256 下载校验，仅允许为 aguо 项目设置或修改租户 ID 与 WebSocket Origin 白名单；回滚复用主机配置，不旋转凭证。

生产配置是 JSON **数据**，不 `source`、不拼 shell。生成的 `app.json` 是 YAML 可接受的 JSON 子集；launcher 用 `execve` 注入精确环境，避免密码中 `$`、`%`、换行被 shell/systemd 解释。

## 5. 一键操作

前置：安装 Python 3.10+、支持 RunCommand ClientToken/TerminationMode 参数的阿里云 CLI 并配置相应 profile；从已审核的当前框架基线工作目录运行。按正式版本部署还需安装 GitHub CLI，并以具备仓库读取权限的账号执行 `gh auth login --hostname github.com`。

```bash
# 在仓库根目录：默认只看计划，不创建/更新资源
python3 scripts/deployment/cloud.py init \
  --target deploy/linux/target.local.json --version vX.Y.Z

# 首次购买按量 ECS 并安装（加 --apply 才执行）
python3 scripts/deployment/cloud.py init \
  --target deploy/linux/target.local.json --version vX.Y.Z --apply

# 更新同一目标，先不加 --apply 看计划，然后在维护窗口执行
python3 scripts/deployment/cloud.py update \
  --target deploy/linux/target.local.json --version vX.Y.Z --apply

# 回滚到该主机实际成功运行过的旧包：先评审数据库向后兼容，再显式确认
python3 scripts/deployment/cloud.py rollback \
  --target deploy/linux/target.local.json --version vOLD \
  --confirm-schema-compatible --apply

# 查询已下发的命令；不重新下发，也不要求 --apply
python3 scripts/deployment/cloud.py status --target deploy/linux/target.local.json
```

`--version vX.Y.Z` 自动读取对应 **Published、非 Draft、非 prerelease** 的 GitHub Release 附件 `reference.json`，验证 project/version/platform、包 SHA256 格式、OSS 路径与 Tag commit 一致；大包仍由 ECS 从 OSS 下载并校验。默认仓库读取 `deploy/linux/project.json`，并核对实际 Git remote；显式 `--repository OWNER/REPO` 必须与项目配置一致，不会回退查询 AINP。

执行 `--apply` 时自动将验证后的引用保存在 `.deploy-state/releases/OWNER/REPO/vX.Y.Z/reference.json`，与环境账本一起备份。每次按版本运行仍会重新读取 GitHub；同版本引用与本地留存不一致时拒绝执行，不能删除留存来绕过检查。plan 会校验已有留存，但不写文件。GitHub 暂不可用时可显式改用已审核、留存的引用：`--release <reference.json路径>`；两个入口互斥。旧容器时代 Release 如果没有原生包引用，不能用版本号生成一个不存在的原生包。

测试包 `v0.0.0-ci` 的版本号不能唯一确定 commit，继续使用 `--release <发布后的reference.json路径>`；`--version` 不接受 CI 版本或 `latest`。团队操作记录应同时保留 version、commit、SHA256，计划会显示这三项。

`.deploy-state/<project>-<environment>.json` 是控制端操作账本，含 ClientToken、InstanceId、InvokeId、目标绑定哈希，必须持久保存/限制权限/备份。团队使用**一个受控部署工作站/执行器及共享串行审批**，不要各自删账本执行 init。不同工作站的本地锁不构成跨工作站互斥，主机锁负责远程部署互斥，但不能阻止从丢失账本的工作站另买实例。

创建请求发出前落盘 ClientToken；云助手请求前记 `dispatching`，传入独立 ClientToken 并使用 ProcessTree 超时终止模式，拿到 InvokeId 后记 `running`。不保存可再次执行的云助手命令。不确定请求结果时拒绝自动重试，避免重复购买或同时更新。资源已创建但尚未下发命令时，重跑可继续同一实例；已开始 init 失败不能盲目重初始化。

部署日志：`bootstrap.sh`、`apt.sh`、`reporting.py` 与主机 Python 文件打包上传至不可变 OSS 对象；云助手命令只承载从 RAM Role 获取凭据、校验并下载对象的短引导器，仍受 16 KiB/API 编码上限约束。安装依赖、OSS 下载、PG/Redis 预检、迁移、初始化和健康检查输出 `AINP_PROGRESS` 时间戳记录；长步骤每 15 秒输出心跳，完成/失败立即刷新。Python 使用无缓冲模式，`cloud.py` 每 5 秒读取云助手 `Output`，只增量打印完整、安全的进度记录并去重，控制台显示仍受云助手上报/刷新周期影响。apt 锁重试保持最多 600 秒，bootstrap 子命令原始 stdout/stderr 写入 `/var/log/ainp-bootstrap.log`（0600），主机迁移等原始失败输出仍在 `/var/log/ainp-deployment-errors.log`，不为实时日志暴露 DSN、请求体或密码。

修改本地 `private.*.json` 不会更新 OSS 或现有 ECS：需另行上传新的不可变私有配置对象并更新目标中的 key/SHA256。aguо 项目可在 `env` 添加 `AGUO_DEPLOYMENT_TENANT_ID`（租户 UUID）；用全新 OSS key 上传完整 JSON，计算上传文件原始字节的 SHA256，保持 target 其余字段不变。运行 `cloud.py update --target ... --version ...` 先检查计划，再用相同参数加 `--apply`。主机先校验 OSS 校验和和完整配置，且只接受租户 ID 与 `AGUO_WEBSOCKET_ALLOWED_ORIGINS` 变化；成功后将旧私有配置保存在主机 root-only 的 `private.previous.json`。旧账本只保存 target 哈希时，必须在修改旧 target 文件前使用当前 target 的 `status --apply` 或一次受控状态迁移记录资源绑定；不要清空账本或放宽资源校验。已落盘 `/etc/<project>/private.json` 的失败 init 必须先核对主机状态后恢复；不要删除本地账本或以修改哈希绕过恢复保护。此流程不能与 apt 阶段（尚未写入私有配置）的安全重试混淆。

### 5.0.1 大屏 WebSocket Origin 白名单（aguo-ai-dining）

`env.AGUO_WEBSOCKET_ALLOWED_ORIGINS` 是 aguо 项目专用的显式浏览器 Origin 白名单，逗号分隔。示例见 `deploy/baseline/examples/private-aguo-websocket.json`：

```json
"AGUO_WEBSOCKET_ALLOWED_ORIGINS": "https://aguo-test.yzxingtu.com"
```

- 填写页面的完整 Origin：`http://` 或 `https://` + host + 实际非默认端口（如 `https://screen.example.com:8443`），不是 `ws://` / `wss://` 地址。**不带末尾斜杠、路径、query、fragment 或账号密码**；国际化域名使用浏览器序列化后的 ASCII/punycode。浏览器省略默认端口时，配置也应省略。
- 多个入口示例：`https://aguo-test.yzxingtu.com,https://admin.example.com`；保留所有实际需要的既有 Origin。拒绝 `*`、通配域名、`null`、空列表/空项、控制字符、非法 host/端口。未配置时保持后端现有拒绝浏览器 Origin 的行为，不自动信任部署域名。
- 主机预检验证后，将值原样写入 `runtime.json.env`；launcher 经 `execve` 传给 API，不依赖部署终端或 systemd 继承环境，不引入 shell 插值。
- 存量 ECS 必须走上一节的不可变 OSS 配置 key/SHA256 + 已有账本 + `cloud.py update` 的 plan/apply 流程。受控更新仅放行租户 ID 与白名单，不放行数据库、JWT、Redis、TLS、域名等配置变更；回滚保留已生效的白名单。禁止重新 init 或创建新账本绕过绑定。
- 部署后在主机仅核对该变量的进程实际值（不要输出整个环境或私有 JSON），并核对 Nginx Upgrade 转发。事件路径带正确 Origin、无 grant 应进入业务鉴权而非 Origin 403；错误 Origin 应仍被拒绝且不消耗 grant。大屏有效会话分别申请一次性 grant，事件与语音路径须返回 101 / `ainp.ws.v1`，断开后申请新 grant 复测，再验收 REST、静态入口和音频收发。
- 离线配置/launcher/事务测试不等于真实授权握手验收；公共工具修复须随正式 AINP Release 的部署 manifest 发布，下游按固定版本 plan/apply/verify 同步，不能手改受管文件或伪造 lock。

阿里云 CLI 调用失败时，控制器只从 JSON 响应中输出经过长度限制和单行化处理的 `error_code`、HTTP 状态、`message`、`RequestId`。命令参数、完整 stdout/stderr、恢复命令和未知字段不会回显；非 JSON、空响应、超大响应、CLI 缺失或超时仍使用通用错误。云助手命令失败时输出状态、退出码、错误码及最多 4000 字符的日志尾部；日志会移除控制序列并脱敏常见 password/secret/token/authorization 和 URL 密码，但仍应仅在受控部署终端查看。任何失败都必须结合已持久化状态与云审计核对后再重试。

### 5.1 正式首发：发布包与创建环境分开执行

前提：部署修复已通过 PR 合入 `main`，必需 CI 通过；本地工作树干净。以下 `vX.Y.Z`、`vOLD`、`vNEW` 是占位符，执行前换成真实、未使用的稳定 SemVer（例如 `v1.0.0`，不表示该版本目前可用）。不要为每次测试创建正式 Tag。

```bash
git switch main
git pull --ff-only origin main
python3 scripts/release.py vX.Y.Z
```

脚本预检同步 main、对应已合并 PR 的 CI、发布配置和 Tag 唯一性，确认后推送同 commit 的 `vX.Y.Z` 与 `platform/vX.Y.Z` annotated Tag。此命令会真实发版，**没有 dry-run 参数**；`--yes` 仅跳过交互确认。不要直接手建单个 Tag，不要使用 Test Native Release 作为正式发版。

等待 **Release Binaries to OSS** 工作流成功且 GitHub Release 已 Published，再执行下面的 `--version` 部署命令。脚本会自动取得发布后附加的 `reference.json`（包含 `oss`/`key`），无需手动从 OSS 或 GitHub 下载到 Downloads 目录。正式发布成功不会自动部署任何环境。

需要独立存档元数据时，仍可选用 `gh release download vX.Y.Z --repo yzxingtu2026/ainp --pattern reference.json --pattern release.json --pattern SHA256SUMS --dir <存档目录>`；这不再是每次部署的前置步骤。

准备生产环境：

1. 按第 2–4 节准备专用数据库（空业务库 + 已安装 `public.vector`）、Redis、网络访问控制、数字版本 ECS 模板、RAM、私有 OSS、证书和 DNS。将实际证书/数据库凭证填入本地私有配置，上传新的不可变私有 OSS 对象，并填写其 key/SHA256。
2. 从 `deploy/linux/{target,private}.example.json` 创建本地 `target.production.local.json`、`private.production.local.json`，设置 `environment=production` 和生产资源，不能直接复用测试库、队列、密钥或账本。这些 `*.local.json` 文件已由仓库 `.gitignore` 排除，仍需限制本地读取权限；首次执行前核对所有占位值。
3. 对全新生产环境使用 `init`；如果是在已经成功安装的测试 ECS 上替换 CI 包为正式包，应在原 target/账本下使用 `update`，不要再初始化，也不要直接修改已绑定 target 的 environment。正式生产环境建议独立创建。

```bash
python3 scripts/deployment/cloud.py init \
  --target deploy/linux/target.production.local.json \
  --version vX.Y.Z
# 核对计划后显式创建/部署
python3 scripts/deployment/cloud.py init \
  --target deploy/linux/target.production.local.json \
  --version vX.Y.Z --apply
```

脚本不会创建 DNS 记录；公网 IP 变化时需将域名正确指向新 ECS，或使用已规划的固定入口。完成后保存 `.deploy-state/ainp-production.json`，核对公网首页、installed、API/Web 身份和真实业务功能。主机 HTTPS 检查使用 loopback 地址指定域名，不能单独证明公网 DNS 正确。


### Cloud Assistant bootstrap 大小限制

`--apply` 会将部署脚本压缩为版本化 OSS 对象（`releases/<project>/<version>/<commit>/bootstrap/<operation-id>-<sha256>.bundle.bz2`），上传并读回校验 SHA256，然后将约 3 KiB 的加载命令发送给 Cloud Assistant。加载命令使用 ECS 实例 RAM 角色和 IMDSv2 读取私有对象，再校验 SHA256 并执行；不在命令中嵌入访问密钥或预签名链接。此操作要求执行 `cloud.py` 的本地阿里云 CLI profile 对发布桶具有该前缀的上传和读取权限，实例 RAM 角色对相同前缀有读取权限。

默认 plan 仍只读取 GitHub 发布引用，不写 OSS、不调用 ECS。`--apply` 若在 OSS 上传或读回阶段失败，不会发送 Cloud Assistant 命令；检查 OSS 访问和账本后再重试。每次操作使用新的不可预测 operation ID 和独立对象 key，已创建的版本对象留存供审计。

### 5.2 正式更新

新代码经 PR/CI 合入 `main` 后，用上述流程发布新的稳定版本，等待 Release Published。保留旧引用和主机旧包；审核迁移兼容性，在维护窗口使用同一 target、同一账本：

```bash
python3 scripts/deployment/cloud.py update \
  --target deploy/linux/target.production.local.json \
  --version vNEW
python3 scripts/deployment/cloud.py update \
  --target deploy/linux/target.production.local.json \
  --version vNEW --apply
```

核对维护/停服务 → 数据库备份 → 前向迁移 → 切包 → 服务与 HTTPS 检查成功。检查 API/Web 为新 version/commit，登录、更新前数据、附件、AI 调用和后台任务正常。更新复用主机私有配置；修改本地配置文件不等于远程配置已更新。

### 5.3 正式回滚

选择**该主机曾成功运行过**的旧稳定包；先审查新迁移是否允许旧代码读取/写入现有 schema。兼容才使用下列命令，不兼容则前向修复或专项数据库恢复：

```bash
python3 scripts/deployment/cloud.py rollback \
  --target deploy/linux/target.production.local.json \
  --version vOLD \
  --confirm-schema-compatible
python3 scripts/deployment/cloud.py rollback \
  --target deploy/linux/target.production.local.json \
  --version vOLD \
  --confirm-schema-compatible --apply
```

回滚同样停服务并备份，仅切换应用包，不执行 up/down migration，也不自动恢复备份。核对 API/Web 回到旧身份，新版本期间产生的数据仍可用；必要时再次更新新包完成往返测试。正式生产 target 禁止回滚到 `-ci` 包。

### 5.4 状态与失败处理

```bash
python3 scripts/deployment/cloud.py status --target deploy/linux/target.production.local.json
```

`status` 查询账本关联的云助手命令，不是实时应用健康监控。`--version` 的 plan 仅只读查询 GitHub，`--release` 的 plan 完全离线，两者都不调用阿里云 API，也不能证明网络/主机就绪；其通用模板提示不代表 update/rollback 会新建 ECS，执行时必须绑定已有实例。

失败、超时或结果未知时保留账本、InvokeId 和主机状态，按第 7 节审计；不能删账本、伪造 healthy 或直接重试 setup。已处于 `failed-maintenance` 的更新需先确认是否执行了备份/迁移、是否切包：仅在证据确认迁移未开始且旧包未切换时，才可按审核后的恢复步骤启动旧服务、核对 installed/身份/HTTPS，再同步主机和本地账本。后续正常 update 可以继续，恢复不属于自动重试能力。

部署脚本由当前本地工作树压缩下发，与 OSS 应用包分离。仅修复部署脚本无需重建已有应用包；应使用已审核的修复代码，正式操作默认从已合入并同步的 main 执行。

## 6. 主机执行顺序与失败语义

主机目录：

```text
/opt/<project>/releases/<version>-<sha前16位>/    root-owned，可执行文件与静态 Web
/opt/<project>/current                         原子替换软链接
/opt/<project>/deployment.json                 当前/前一个/历史版本与备份事实
/etc/<project>/{private,runtime,app}.json        root/服务组最小权限
/etc/<project>/tls/{fullchain,privkey}.pem       与应用发布独立
/var/lib/<project>/{state,objects,logs}/         服务用户可写持久数据
```

首次：
1. 校验目标配置、OSS SHA256、全部成员 SHA256、平台/版本/commit；安全解包禁止链接、设备、路径穿越、重复成员、超限与清单外文件。
2. 预检空 PG/pgvector、Redis；创建专用非 root 用户及三个 systemd units，API 仅监听 loopback。
3. Nginx 进入 HTTPS 503 维护页，启动 API，仅从本机调用 setup initialize，创建租户/管理员/当前 schema/baseline。**不会直接伪造 `installed: true`**。
4. 重启 API、确认 state installed、healthz 版本/commit、Worker 进程稳定且来自目标 release；开放 Nginx。
5. 从本机经域名 SNI/系统 CA 验证 HTTPS API 与 Web `build.json`，成功后开启服务开机启动。真实公网 DNS/安全组可达性另行验收。

更新：校验/预检 → 维护页 → 关闭开机启动并停止所有应用进程（给 Worker 90 秒退出）→ `pg_dump17` + 私有 OSS 备份 → 非 root migration runner forward-only → 切软链 → 启动/验收 → 开放流量/恢复开机启动。

更新/回滚停止服务后，以精确 glob（例如 `[a]inp-api.service`）对本项目三个服务执行 `systemctl reset-failed`：已从 systemd 内存卸载的服务安全跳过，仍加载的服务重置失败状态与重启计数。不得不带服务参数全局重置，也不得忽略命令错误；实际重置失败仍保留维护状态并中止备份/迁移。该修复不绕过已有失败部署的恢复检查，`failed-maintenance` 现场仍需审计后恢复。

回滚：同样停止应用并备份，**不执行 down/up migration**，切换到已知成功的旧包；必须人工确认旧代码兼容现有 schema。存储附件、state、JWT/key、证书不回退。框架无法自动证明任意业务迁移可回滚，`--confirm-schema-compatible` 不是自动校验证明。

- 迁移/健康检查失败：保留维护页、停止应用、不自动恢复旧代码或数据库，保留备份 key 与状态。否则旧 Worker 可能运行在不兼容 schema 上造成二次损害。
- 断电/进程被杀时可能只留下 `deploying`，需检查真实主机状态；脚本不能将 SIGKILL 的现场解释为已回滚。
- Worker 的自动门禁是 Redis 能力、systemd 稳定性与 `/proc/PID/exe` 路径，不是“已完成真实任务”的证明。验收要实际执行通用任务、AI 任务、SSE、MCP/OAuth 和附件上传。
- 临时维护是计划内行为；已有执行中的长任务按框架重试/幂等处理，不承诺不重试或不丢失业务外部副作用。

HTTPS 验收在 Nginx reload 后对瞬时错误进行有限重试（最多 5 次重试，1 秒间隔，重试窗口 30 秒），避免旧维护页进程短暂返回 503 导致误判；证书校验、API/Web 版本与 commit 校验仍必须通过。

## 7. 故障与恢复

1. **控制台请求超时**：看本地账本，拿 InvokeId 到云助手查看；`status` 只轮询。`creating`/`dispatching` 无返回 ID 时必须根据 ECS/ActionTrail 审计与项目标签人工核对；确认准确 InstanceId/InvokeId 后才允许修复账本。禁止直接删除账本重试。
2. **首次 init 的 apt/dpkg 锁失败**：bootstrap 对 apt/dpkg 锁失败最多等待 600 秒，只重试锁错误；超时返回 `AINP_APT_LOCK_TIMEOUT`，不删除 lock 文件、不终止 `unattended-upgrades`。如果本地账本为 `status=failed` 且已经保存 `instance_id`/`invoke_id`，确认系统更新已结束后，用**同一 target、同一 release reference（包括 release SHA256）**再次执行原 `init --apply`。控制器会先校验本地 target SHA256、发布包身份、配置 SHA256，然后重新 Describe ECS，强制校验项目/环境标签和 `PostPaid`，只在原实例上重新派发 Cloud Assistant，不会再次 `RunInstances`；历史尝试保存在 `attempts` 中。若账本为 `creating`/`dispatching` 或缺少实例/调用 ID，先查 ECS/ActionTrail，禁止删除 `.deploy-state` 或盲目重试。
3. **迁移失败**：查 `/opt/<project>/deployment.json`、root-only `/var/log/ainp-deployment-errors.log`、对应服务 journal，评估迁移事务及备份。可兼容则显式回滚；不可兼容则制作前向修复包或按专项恢复方案恢复数据库。不要自动 drop 数据库。
4. **首次 setup 失败**：可能已有部分表/管理员/state，先审计，不能自动再建租户/覆盖 state。确定是一次性测试库才人工重建并重新 provision；已有数据必须走专项恢复。
5. **备份验证**：定期在隔离 PG17 上运行 `pg_restore --list` 和完整恢复演练。脚本只验证 dump 命令/非空/OSS 上传，不能替代恢复测试。
6. **整机故障**：应用包可重建，不等于完整灾备。`state`、附件目录及本机 PG/Redis 数据盘另用 ECS 快照/应用备份；远端数据库使用其备份/PITR。不要只备份二进制或 PG 而忽略附件。
7. **磁盘/日志**：发布包保留不自动删；定期审计容量，保留当前及回滚候选，维护备份与日志生命周期。应用有日志轮转，部署失败诊断日志含潜在敏感信息，root-only，管理员另设 logrotate/保留策略。

## 8. HTTPS 与证书生命周期

初次私有配置带已签发 fullchain/private key；只在 init 写入固定 TLS 路径。更新/回滚不覆盖证书文件，拒绝回退 HTTP。签发前需要域名授权等步骤，不能由发布脚本凭空完成。

**自动续期/部署不是本脚本自行实现的能力。** 公司按所购证书产品，在阿里云数字证书管理服务中配置 ECS/Nginx 自动部署任务/续期任务及权限（产品资格/费用/地域以账号控制台实际能力为准）。固定覆盖上面的两个文件后执行 `nginx -t && systemctl reload nginx`；要求失败不替换有效证书，先在测试 ECS 验证该任务的原子性/回退方式。配置证书临期与任务失败告警。

证书平台如果不能满足原子部署，要单独实现先下载到临时目录、验证 key/cert/有效期/域名、原子切换、nginx 校验与失败恢复的 adapter；**未接好续期任务前不能宣称 SSL 已实现自动管理**。这不阻塞应用二进制发布基线，但阻塞“无人值守 HTTPS”验收。

## 9. 下游接入与基线更新

同步 `.github/workflows/{native-build,release-binaries}.yml`、`scripts/deployment/`、相关测试和本文约定。不要复制后改出四套互不兼容的脚本。

允许的项目差异放入 `deploy/linux/build.json`：project、Go module 目录、API/Worker/migrate 入口、buildinfo package、frontend 目录、CJK 测试 package。`native-build` 还支持 `go-version-file` / `go-sum-file` inputs。不同目录结构同时修改调用端对应 input；不能只改 JSON 而让 setup-go 读错 go.mod。

下游必须满足：
- Go 程序支持 `-config`；migration runner 支持 `up`，首次初始化走公开 Host setup hooks，业务 schema 必须由 hooks 纳入。
- API / Worker 注入同一 version/commit/build_time，`/healthz` 信封与内嵌资源契约保持一致。
- Worker 支持 `WORKER_QUEUES` / `WORKER_CONCURRENCY`，应用与迁移入口来自同一业务 composition。
- 前端构建为 dist 静态资源；保留精确 OAuth/MCP 路由，不使用宽泛 `/oauth/` 代理覆盖 SPA 授权页面。
- 正式 Tag 协议如果下游不发布 `platform/` 子模块 Tag，应替换 release validate 的配对规则及 `scripts/release.py` 的仓库身份/remote/Tag 逻辑；不得误向 ainp 发 Tag。原生构建/部署契约不要求下游伪造 platform Tag。
- 按版本部署时显式传 `--repository <下游OWNER/REPO>`，下游正式 Release 必须附带同协议的发布后 `reference.json`。
- 各环境私有配置不随基线传播。数据库密码/备份/域名/端口/租户管理员各项目独立。

基线更新后每个下游先跑 CI + 临时环境验收；**不是拉最新框架就立刻自动更新生产**。

## 10. 验收清单（交付前逐项记录结果）

- [x] Ubuntu 原生 MuPDF/CJK 三项测试、三个可执行程序加载、Web 构建与产物清单（实现基线 CI run `35998721922` 通过；后续提交继续以各自 CI 为准）。
- [x] OIDC 最小权限上传私有 OSS、重复发布相同内容成功/不同内容拒绝、无生产自动部署（OSS preflight run 36222217392）。
- [ ] Test Native Release 完整 Linux 包上传、逐对象读回和重复运行验收。
- [ ] 固定模板新建一台 ECS，云助手在线、安全组正确、初始化后无公开 setup。
- [ ] external PG 与 loopback local-container PG 分别安装并验证；失败预检无业务变更。
- [ ] 通用 Worker 与 AI Worker 各完成真实任务；OAuth、MCP、SSE、附件正常。
- [x] 外部 RDS/Tair 测试环境更新正常路径：停进程/备份/迁移顺序、API/Web/Worker 身份检查通过（2026-09-27）。
- [ ] 包篡改、备份失败、迁移失败、健康失败时 fail-closed；不中断其他项目、不降级证书。
- [x] 已知 schema 兼容包的 A → B → A → B 往返测试通过，回滚不执行迁移；用户确认期间访问与功能正常（2026-09-27）。
- [ ] 断电/超时/重试不重复买 ECS/重复初始化的故障专项演练。
- [ ] 自动证书续期部署 + 临期告警成功；公网 DNS/HTTPS 正常。
- [ ] DB restore、state/附件/数据盘恢复演练；容量与按量资源预算告警已配置。

### 2026-09-27 实测记录与范围

- A：commit `84bfc0ff7e0c7096a0ab119f0267a39eb083094e`，包 SHA256 `8a00312e709e8c376b23b0ed4efde146327d15cbd2ec4a0f594a052989b63824`。
- B：commit `869747b29a96941ecb6851fcec7bb55336c33717`，包 SHA256 `7739c5d0432e20ce40bdfbe44e86af900ff8ab6a0616311ab49a4f336a637b7a`。两包均为 `v0.0.0-ci`。
- 测试首装曾因重建数据库后未安装 vector 失败，安装插件并审计恢复后服务/功能通过；不能把恢复通过记作该次首装无干预成功。
- 首次更新因停服后 `systemctl reset-failed` 精确名称遇到未加载服务失败；审计确认备份/迁移未开始、旧包未切换，恢复 A 后以修复脚本重新更新成功。
- 用户提供的日志：B → A 回滚北京时间 11:57:23–11:58:03，云助手 `t-hz06yampyozn8xs` 成功；A → B 再更新 11:59:18–12:00:03，云助手 `t-hz06yamw3btrncw` 成功。回滚有备份且无迁移阶段，再更新有备份与迁移阶段；用户确认访问/功能正常。
- 本轮 A/B 差异为前端和文档，无后端 schema 变更，只证明兼容回滚正常路径；真实 schema 变更/不兼容回滚、故障注入、数据库恢复、证书续期和多实例高可用未在本轮验收。上方组合验收项未全部有证据时仍保留未勾选。

## 下游部署基线

公共部署工具、统一项目配置、来源 manifest/lock、三方同步和 CI 漂移校验遵循 [下游部署基线同步](deployment-baseline.md)。`cloud.py --version` 默认使用 `deploy/linux/project.json` 的项目仓库，显式 `--repository` 必须与配置一致；AINP 双 Tag 与下游应用单 Tag 使用同一公共入口。

## 多 Web 应用发布（Issue #374 / #376）

原生 release 支持在同一包内声明多个独立的静态 Web 应用。现有只配置 `frontend_dir` 的项目继续按 `admin` 根应用构建；新项目可使用 `web_apps`：

```json
{
  "schema": 1,
  "project": "ainp",
  "go_dir": "platform",
  "commands": {"api": "./cmd/ainp", "worker": "./cmd/ainp-worker", "migrate": "./cmd/ainp-migrate"},
  "buildinfo_package": "github.com/yzxingtu2026/ainp/platform/framework/buildinfo",
  "cjk_test_package": "./tests",
  "node_version": "20.19.0",
  "pnpm_version": "10.5.0",
  "admin_application": "./src/composition/application.ts",
  "admin_modules": ["core", "system", "operations", "ai", "demo"],
  "go_private": [],
  "web_apps": [
    {"name": "admin", "source_dir": "frontend", "mount": "/", "build_command": ["pnpm", "build"], "health_path": "/build.json"},
    {"name": "screen", "source_dir": "apps/bigscreen", "mount": "/bigscreen/", "build_command": ["pnpm", "build"], "health_path": "/bigscreen/build.json"}
  ]
}
```

`project.build_config()`（Actions 预检与 baseline verify）和打包入口共用同一 Web 校验协议。`web_apps` 存在时必须为非空数组，可以省略 `frontend_dir`；同时提供两者时按 `web_apps` 构建，仍校验 `frontend_dir` 的路径安全。没有 `web_apps` 时必须提供 `frontend_dir`，保持旧 `admin` 根应用、`pnpm build` 和 `/build.json` 默认行为。

每项必须提供唯一的 `name`（小写字母起始，可含数字和连字符）和 `source_dir`（仓库内已存在的目录）。路径拒绝绝对路径、`.`/`..`、空路径段及通过符号链接逃逸仓库。`mount` 默认 `/`，非根挂载必须有首尾 `/`，应用列表必须包含根挂载，禁止重复挂载或 `.`/`..` 路径段。`build_command` 默认 `["pnpm", "build"]`，必须为非空字符串参数数组；`build_env` 默认 `{}`，键必须为合法环境变量名，值必须为字符串；命令参数和环境变量值均拒绝 NUL。`health_path` 默认 `<mount>build.json`，必须在挂载内且无空段或 `.`/`..`；根应用固定 `/build.json`。应用配置拒绝未知字段。

完整下游 fixture 见 `deploy/baseline/examples/build-web-apps.json`；该 fixture、公共校验实现、规范和回归测试随 deployment baseline manifest 一起发布。下游应同步包含修复的已发布版本，再修改自身拥有的 build 配置。

每个应用可额外提供 `build_env` 字符串键值。构建器会为每个应用执行锁文件安装和配置的 build command，并将产物隔离到 `web/` 与 `web/<mount>/`；每个应用的 `build.json` 都包含同一 release 的 version、commit、build time。release manifest 同时记录应用名称、挂载路径、健康检查路径和产物目录，文件校验仍由统一的 release manifest 覆盖。

当前公共部署基线实际支持的是**同域名、路径挂载**模式：根应用使用 `/`，其他应用使用以 `/` 开头并以 `/` 结尾的路径，例如 `/bigscreen/`。Nginx 为每个子路径生成独立的 SPA fallback，并为无尾斜杠入口生成重定向；`/api`、AI 流式接口、MCP 和 OAuth 精确路由仍统一反代到 API。多域名字段尚未纳入受管配置，不应通过复制脚本或手工修改 Nginx 实现。

原生 Host 的 `conf.d` 在 HTTP 层用 `$http_upgrade` 映射连接头：仅 `/api/` 与 `/api/v1/ai/` 代理 location 转发 WebSocket `Upgrade`，有升级请求时设置 `Connection: upgrade`，普通 REST/SSE 不发送该连接头。原有 Host、Origin、X-Forwarded-Proto 与 HTTPS 证书边界不变；`/mcp`、OAuth 精确路由仍按原协议处理。升级后的长连接由业务 API 负责校验握手凭据与授权，代理不会代替业务鉴权。

发布含该修复的正式 Tag、下游按部署基线升级并在测试环境部署后，必须从 HTTPS 同源入口实际验证业务 WebSocket：用有效握手 grant 发起 `/api/v1/bigscreen/events`（或实际业务路径），确认 HTTP 101、双向收发、断开后重新申请 grant 并重连；再验证普通 API、AI SSE、Admin 与大屏静态入口以及更新/回滚。配置单测及本地 Nginx HTTPS 代理回显测试不能代替业务授权与测试环境验收。

### 多版本静态 Web 与终端灰度（Issue #379）

正式包内各 Web 应用构建时强制使用不可变静态基路径：根应用 `/__web/<完整 Tag>/`，子应用 `/__web/<完整 Tag>/<mount>/`。入口示例分别为 `/__web/v0.4.7/` 和 `/__web/v0.4.7/bigscreen/`；HTML 引用的动态 chunk、CSS 和静态资源必须使用同版本基路径，API 仍走同源 `/api/`。Nginx 从已校验且曾部署成功的 `releases/<版本>-<摘要>/web` 只读提供上述 URL；根 `/` 和 `/bigscreen/` 继续指向 `current` 的最新入口，整包回滚只切换 `current`，不移动旧版入口。未部署版本返回 404，不回退 SPA HTML。此契约不为设备赋予独立 API/数据库版本：设备选择旧版前，业务方必须确认 API 和 schema 兼容性。

设备灰度由下游的门店/设备配置决定：先发布整包，再由设备仅在空闲且无点菜会话时导航到所选版本的入口；进行中会话维持原页面。下游保存每台设备**已生效 Web 版本、门店、切版时间与在线状态**，并记录服务器目标版本；`deployment.json.web_apps` 只描述服务器当前已验证 release，不能推断设备切版成功。版本入口不绕过 API 的授权/租户边界，浏览器仍用 HTTPS 同源访问。前端必须将静态资源 base 与浏览器路由 base 分开：打包器强制 `VITE_BASE_URL=/__web/<Tag>/<mount>/`（用于 Vite chunk/CSS），同时注入 `VITE_APP_MOUNT=/<mount>/`（根应用为 `/`）。普通 `/`、`/bigscreen/` 及其 history 子路由继续用 mount 作为路由 base；版本入口使用同版本 base 与 hash 路由（例如 `/__web/v0.4.7/bigscreen/#/orders`），刷新后仍读取该版 HTML，且资源缺失必须返回 404。AINP Admin 已按这套约定处理；下游独立 Web 需按上述变量实现等效路由选择，并确保动态 import、CSS、public 资源全部使用版本化 URL。版本入口不自动提示切换到 current，新版本由设备空闲决策触发；灰度验收至少覆盖上述版本入口与 chunk。

私有配置可设置 `web_keep_releases`（2..50，默认 5）与 `web_pinned_versions`（完整 Tag 数组，最多 50 项，默认空）。成功更新后保留最新 N 次部署记录、当前版本、所有仍由设备使用或处于灰度/回滚窗口的固定版本，并清理更早且未固定的 release 与对应版本链接。**清理前**下游须根据设备生效版本与明确的回滚窗口更新固定列表；需要长期保留的版本不得仅依赖默认窗口。刚从旧受管基线升级时，旧 HTML 的 `/assets/` 与 `/bigscreen/assets/` 引用只通过 `legacy-web` 保留首次旧版资源，持续由该版固定到所有旧设备刷新；新版资源优先从当前包加载。多个旧式无版本 HTML 不能同时按同一路径独立灰度，应先将设备升级到版本化入口。存量 release 内容须保持不可变；一旦清理不再是该主机的回滚候选。

离线回归验证真实 Nginx HTTPS 下新旧 HTML、动态 chunk、单 Web、多 Web 与整包回滚；测试环境还须结合业务设备实际空闲切版、WebSocket 握手授权、Admin/大屏联合发布、固定列表更新及回滚完成验收。发布正式 Tag 后由下游通过受管 baseline 同步，不得直接修改 `host.py`。

部署完成后，主机依次校验 API `/healthz` 和每个 `health_path`，并将已生效的 Web 应用版本、commit、build time 写入 `deployment.json`。Web 校验失败会保持维护页和失败状态；应用与静态产物都位于同一个 immutable release 目录，ECS 的原子 `current` 切换、历史保留和回滚模型不变。
