---
menu_id: ai.workflows
version: 1.0.1
locale: zh-CN
use_cases:
  - 查找租户工作流
  - 查看草稿与发布版本
  - 查询节点、动作、智能体、生成模型和连接器配置
  - 检查草稿中的局部节点与可引用输出
permission_refs:
  - workflow.list
---
# 工作流

按编码查找当前租户的工作流。发布版本保留当时的画布图，之后的图修改保存到新草稿。查看版本、发布和删除分别需要对应的操作权限。可在列表页确认删除工作流。请先取消排队中或运行中的任务。删除会保留运行历史，工作流将无法访问或恢复。

## Copilot 配置发现

按用户意图调用 `workflow.catalog_search`，可用 `query` 搜索中文名称、用途或逻辑编码，并用 `kinds` 限定 `node`、`action`、`agent`、`model`、`connector`。每页最多 50 项，默认 20 项。用 `next_cursor` 请求下一页。游标绑定查询、租户、主体、访问面和权限变化，搜索条件改变后应重新搜索。

将搜索结果的 `kind` 与 `id` 交给 `workflow.catalog_describe`，一次最多 8 个同类资源。响应分别给出节点配置 Schema、动作或连接器参数 Schema、输出 Schema、最小配置及真实生成模型能力约束。`example_status` 为 `validated` 时，最小配置已通过节点配置校验；`unknown` 表示所需业务值或可用能力未知，不能猜测。描述候选不会授予动作权限、连接器访问权或付费生成授权。

通过 `workflow.inspect` 先查看概要，再按需读取局部配置、字段绑定、上游与下游和输出结构。例如先调用 `{"code":"orders","view":"outline"}`，再用返回的节点定位调用 `{"code":"orders","view":"node","node_ids":[{"scope":[],"node_id":"generate"}],"include":["config","bindings","neighbors","outputs","inputs"]}`。`scope` 是从根开始的循环节点 ID 路径，循环内 `node_id` 是该作用域的本地节点 ID。`$nodes/<id>`、`$input`、`$item`、`$index`、`$vars/<name>` 沿用工作流引擎的引用路径规则。草稿输入结构与已发布正式运行输入结构分开返回。

这些只读工具按当前主体的 Action 权限、租户资源和运行面重新过滤。真正执行仍由 Workflow Action、模型运行时和连接器服务按原权限及执行策略检查。


## 子结构钻取与校验诊断

目录结构被截断时，保留同一 `kind` 和单个 `id`，通过 `schema_path` 获取子结构。例如 `{"kind":"node","ids":["video.generate"],"schema_path":"/input_schema/properties/arguments/properties/references/items"}` 返回素材条目的完整 Schema。`image.generate` 和 `agent` 使用同一路径。返回的 `schema` 可继续通过原路径追加 `/properties/path` 等成员钻取。路径也支持 `/action_input_schema`、`/output_schema` 及 JSON Pointer 的 `~0`、`~1` 转义。

| 诊断或报错 | 修正方法 |
| --- | --- |
| model_capability / model_parameters | 根据参数名、当前模型别名及安全原因，查询模型目录后修改参数或选择支持该参数的模型。默认模型取当前租户设置。 |
| policy 且提到 waive_confirmation | 获得用户明确付费授权后，在对应节点开启允许付费生成。 |
| policy 且提到 workflow.execution_policy | 租户管理员在系统设置中检查 allow_write / allow_destructive。公开、高风险或不支持的动作须重新选择。 |
| permission | 由租户管理员在账号、角色管理中检查操作者和工作流创建者的权限，按诊断补齐权限码。 |
| model_configuration | 核对模型别名、默认模型、智能体版本、工具与知识库配置及访问权限。 |
| output_schema 不支持关键字 | 字段级仅允许 type、title、items、properties、required、additionalProperties，移除 description、maximum、minimum 等关键字。所有对象字段必填且 additionalProperties=false。 |
| agent mapping 拒绝 | references、message 可绑定非空来源。model_alias 仅 mode=custom 允许；固定别名放在 arguments.model_alias。报错会给出当前 mode。 |

`workflow.apply` 的 dry_run 与正式提交共用候选图预检。在批次、草稿修订、模型目录、租户默认设置和账号权限相同时，两种模式的静态准入结论一致。`preflight.deferred` 列出模型执行结果、动态参数、计费和外部连接等执行期条件。报错的 `operations` 下标从 0 开始，配置和绑定错误归属引入该字段的编辑操作。
