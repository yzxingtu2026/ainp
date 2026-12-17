---
menu_id: ai.workflows
version: 1.0.0
locale: zh-CN
use_cases:
  - 查找租户工作流
  - 查看草稿与发布版本
  - 查询节点、动作、智能体、生成模型和连接器配置
  - 检查草稿中的局部节点与可引用输出
permission_refs:
  - workflow.list
  - workflow.node_catalog
  - workflow.get
---
# 工作流

按编码查找当前租户的工作流。发布版本保留当时的画布图，之后的图修改保存到新草稿。查看版本、发布和删除分别需要对应的操作权限。可在列表页确认删除工作流。请先取消排队中或运行中的任务。删除会保留运行历史，工作流将无法访问或恢复。

## Copilot 配置发现

按用户意图调用 `workflow.catalog_search`，可用 `query` 搜索中文名称、用途或逻辑编码，并用 `kinds` 限定 `node`、`action`、`agent`、`model`、`connector`。每页最多 50 项，默认 20 项。用 `next_cursor` 请求下一页。游标绑定查询、租户、主体、访问面和权限变化，搜索条件改变后应重新搜索。

将搜索结果的 `kind` 与 `id` 交给 `workflow.catalog_describe`，一次最多 8 个同类资源。响应分别给出节点配置 Schema、动作或连接器参数 Schema、输出 Schema、最小配置及真实生成模型能力约束。`example_status` 为 `validated` 时，最小配置已通过节点配置校验；`unknown` 表示所需业务值或可用能力未知，不能猜测。描述候选不会授予动作权限、连接器访问权或付费生成授权。

通过 `workflow.inspect` 先查看概要，再按需读取局部配置、字段绑定、上游与下游和输出结构。例如先调用 `{"code":"orders","view":"outline"}`，再用返回的节点定位调用 `{"code":"orders","view":"node","node_ids":[{"scope":[],"node_id":"generate"}],"include":["config","bindings","neighbors","outputs","inputs"]}`。`scope` 是从根开始的循环节点 ID 路径，循环内 `node_id` 是该作用域的本地节点 ID。`$nodes/<id>`、`$input`、`$item`、`$index`、`$vars/<name>` 沿用工作流引擎的引用路径规则。草稿输入结构与已发布正式运行输入结构分开返回。

这些只读工具按当前主体的 Action 权限、租户资源和运行面重新过滤。真正执行仍由 Workflow Action、模型运行时和连接器服务按原权限及执行策略检查。
