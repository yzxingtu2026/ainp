# #329 模型供应商与部署协议验收

## 编译与定向测试

在 `platform/` 使用 go.mod 指定的工具链。数据库测试须将 `AINP_TEST_DATABASE_DSN` 指向隔离 PostgreSQL 17+ 测试库，使用关键字 DSN，安装 pgvector 并允许建独立 schema。缺少 DSN 时报告跳过。测试内的协议调用使用本地 HTTP 夹具和模拟适配器，不需要真实凭证。

```sh
go build ./...
go test -run '^$' ./...
go test -count=1 -v ./migrations ./tests -run 'Test(Provider|ChatDeploymentLimits|AIRegistrationTranslation|TenantDataAccess|ModulePackageArchitecture|Discovery|ImageEditRequires|OpenAIImage|OpenRouterImage|CapabilityIntersection|VideoDeployment|ModelCatalogAndEmbedding|ExposedActionOutputContracts|LoadFS|ValidateApplied|BaselineThrough|HelpRegistry)'
```

在 `frontend/` 使用 Node 22 和仓库锁定的 pnpm。

```sh
pnpm install --frozen-lockfile
pnpm typecheck
pnpm exec vitest run tests/ai/{providers,provider-protocols,DiscoveryImportDialog,model-discovery}.test.ts src/views/ai/models/model-discovery.test.ts
pnpm exec tsx --test src/views/ai/models/model-context-budget.test.ts
pnpm baseline:verify && pnpm test:app-select-architecture && pnpm test:request-error-boundary && pnpm test:list-page-overflow
pnpm exec oxlint . && pnpm exec eslint .
pnpm build
```

## 隔离升级

1. 用旧版 `c4550fb2` 在隔离实例建立 0113 基线。检查配置和安装状态文件，确认不连接 dev 或生产数据库。创建单协议供应商、启用与停用部署和 Alias，至少包含共用地址的两个独立供应商。保存脱敏的供应商 ID、旧协议、部署 ID、Alias 解析和能力交集，不记录明文或密文。
2. 按[开发文档](../../docs/development/ai-model-providers.md#升级与回退)停写备份，在新版 `platform/` 执行 `go run ./cmd/ainp-migrate -config /path/to/isolated.yaml status`，用相同配置运行 `up`、`status`。记录版本、应用状态和升级前后行数。下列查询在管理员尚未编辑协议时均须返回 0。
3. 逐一比对旧快照，确认每个协议值与原值相同、旧列不存在、Alias 解析及调用保持一致。再次运行 `up` 不应重写。独立副本验证单协议回退和多协议拒绝回退。
4. 在具备真实模型配置的验收环境按 `platform/tests/README.md` 执行协议实测，完整回归使用 CI 约定的 PostgreSQL、Redis 与独立 Worker 环境，运行 `go test -timeout 15m ./...`。记录失败与跳过，勿输出密钥。

```sql
SELECT count(*) FROM ai_providers WHERE jsonb_array_length(protocols_json) <> 1;
SELECT count(*) FROM ai_model_deployments d
LEFT JOIN ai_providers p ON (p.tenant_id,p.id)=(d.tenant_id,d.provider_id)
WHERE d.protocol IS DISTINCT FROM (p.protocols_json ->> 0) OR p.id IS NULL;
SELECT count(*) FROM information_schema.columns
WHERE table_schema=current_schema() AND table_name='ai_providers' AND column_name='protocol';
```

## 浏览器与权限

1. 用有管理权限的租户账号创建选择 openai、openai_compatible、ark_video 的供应商。确认空选择不能提交，列表显示三个标签，编辑回填，凭证不回显。修改协议并刷新，未更换的凭证仍有效。
2. 手工创建聊天、向量、图像和视频部署。前三者默认 compatible，视频选 ark_video。覆盖图像为 openai，编辑其他字段后协议保持。切换到 openrouter_image 后要求填写参数。两个视频协议同时可用时要求指定。
3. 供应商和模型目录两个入口均检查发现协议，只显示支持发现者。切换协议时旧候选和勾选清空，翻页使用同一协议。检查导入覆盖、手工补录、跨页队列以及 Alias 绑定与切换。
4. 移除仍被引用的协议须显示所有相关模型代码，含停用部署。启用行无删除入口。停用后先取消确认，再确认并检查非空目录拒绝。清空无其他引用的测试目录后删除成功，列表刷新，审计记录关联供应商 ID。无删除权限账号不可见且直接调用应被拒绝，跨租户 ID 不可操作。
5. 保存脱敏截图、版本和结果。记录浏览器、数据库、真实端点及完整回归的实际执行情况，跳过不得记为通过。
