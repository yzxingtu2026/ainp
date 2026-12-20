---
menu_id: ai.workflows
version: 1.1.0
locale: zh-CN
use_cases:
  - 查找租户工作流
  - 查看草稿与发布版本
  - 查询节点、动作、智能体、生成模型和连接器配置
  - 检查草稿中的局部节点与可引用输出
  - 创建与编辑工作流草稿
  - 绑定上游生成的图片和视频素材
  - 从一句话生成分镜、首帧和视频
permission_refs:
  - workflow.list
---
# 工作流

按编码查找租户工作流。列表与编辑页共用本帮助。修改已发布的图会另存为草稿，发布版本保留原画布。查看版本、发布和删除各需相应权限。在列表确认删除前先取消排队中或运行中的任务。运行历史会保留，工作流无法恢复。

## 从创建到保存

1. 仅新建时调用 `workflow.create`，例如 `{"code":"video_test","name":"一句话生成视频"}`，得到停用的空草稿。改造已有流程时直接检查原图。
2. 用 `workflow.inspect` 传 `{"code":"video_test","view":"outline"}`，记录 **revision**、节点 ID 和边。用返回的 ID 查看局部，例如 `{"code":"video_test","view":"node","node_ids":[{"scope":[],"node_id":"promo_video"}],"include":["config","bindings","neighbors","outputs","inputs"]}`。核对可引用输出、现有参数和素材数量。草稿与已发布输入结构分别返回。
3. 用 `workflow.catalog_search` 搜索，再用 `workflow.catalog_describe` 取配置和输出 Schema。先确认模型、权限和付费授权，再编排操作。
4. `workflow.apply` 需要 workflow.get 和 workflow.update。传 `code`、`revision` 和 1–64 条有序 `operations`，先设 `"dry_run":true`。预览不写入，检查变更摘要、`preflight.valid` 和警告。修正后重新预览。确认符合用户意图后只改为 `"dry_run":false` 正式保存，按工具要求处理确认。修订冲突时重新 inspect 并重算操作，不能只换修订号重试。
5. 用保存返回的新 revision 调 `workflow.validate`，例如 `{"code":"video_test","revision":2,"mode":"draft"}`。检查 `valid`、`errors`、`warnings` 和 `deferred`。草稿可有未连通警告。试运行或发布前可分别用 `run` 或 `publish` 模式预检。校验不会执行、发布或启用工作流。

### 发现配置与钻取

`workflow.catalog_search` 的 `query` 可填中文名称、用途或逻辑编码，`kinds` 可选 `node`、`action`、`agent`、`model`、`connector`。每页默认 20 项，最多 50 项。将 `next_cursor` 传入下一页的 `cursor`。查询、租户、主体、访问面或权限变化后重新搜索。

将结果的 `kind` 和同类 `id` 列表传给 `workflow.catalog_describe`，例如 `{"kind":"node","ids":["trigger.manual","agent","image.generate","video.generate","end"]}`。一次最多 8 项。节点配置看 `input_schema`，动作或连接器参数看 `action_input_schema`，输出看 `output_schema`。最小配置的 `example_status=validated` 表示通过节点配置校验，`unknown` 时须补齐业务值或核实能力。目录只读，不授予执行权限。

结构截断时只传一个 ID，如 `{"kind":"node","ids":["video.generate"],"schema_path":"/input_schema/properties/arguments/properties/references/items"}`。返回的 `schema` 是素材条目，原路径可继续追加 `/properties/path`。图片和智能体使用相同路径。支持从上述三个 Schema 根钻取，JSON Pointer 中 `~0` 表示波浪号，`~1` 表示斜杠。

## 选择绑定方式

`set_binding` 的 `node`、`field` 指定目标。**普通参数只填裸名**，如 `prompt` 或 `message`，不要带 `arguments.`。来源 `source` 中 `node` 与 `root` 二选一。前者填同作用域可达的上游 ID（循环体内限直接前驱），后者填 `input` 或循环中的 `item`、`index`、`vars`。省略 `source.field` 取整体，单字段用裸名，嵌套字段用以斜杠开头的相对 JSON Pointer，如 `/structured/video_prompt`。连线决定执行顺序，绑定决定取值，两者都要设置。

| mode | 适用场景与写法 |
| --- | --- |
| mapping（默认） | 将来源值整体传给参数，保留类型。适用于 action、connector.call、script、agent、image.generate、video.generate 等支持 mapping 的节点。下例把 idea 绑定为 `mapping.message="$input/idea"`，优先于同名 arguments。 |
| template | 仅 action、connector.call、agent、image.generate、video.generate。把参数写成单一模板并清掉同名 mapping。下例的图片 prompt 会写成 `${$nodes/director/structured/image_prompt}`。要拼接文字，用 set_input 设置完整字符串，如 `"绘制首帧：${$nodes/director/structured/image_prompt}"`。 |
| media | 仅 agent、image.generate、video.generate。编辑 `arguments.references` 的单个素材槽，设置时清掉整组 references 的 mapping。**field 是从 0 开始的纯数字字符串**。已有下标替换，等于当前长度追加，不可跳号。删除用同模式 remove_binding 和已有下标，后面的槽会前移。 |

下例用 `"field":"0"` 绑定视频首帧，保存为 `{"path":"$nodes/draw/media","role":"first_frame"}`。动态槽运行时解析素材，无需预填 attachment_id。固定附件才填 `attachment_id`、`revision`、`media_type`，两种写法互斥。首帧优先取生图节点的 media 对象，保留附件版本。

仅视频节点设置 `role`。首帧用 `first_frame`，尾帧用 `last_frame`，参考图用 `reference_image`。从 `kind=model` 的图像和视频生成模型中核对 `constraints` 的参数、模式、角色组合和数量。首尾帧按序放置，模型规定由首帧决定比例时移除 ratio。视频结果可经 end 输出，视频的首帧槽接收图片。

### agent 的消息与结构化分镜

- `mode=custom` 时用 `arguments.model_alias` 指定已获授权的语言模型别名，确认它支持所需结构化输出。可从编辑器语言模型选项核实，不能从图像或视频模型目录猜测。固定指令写入 `system_prompt`，变量通过 `message` 传递。`mode=reference` 指定已发布的 `agent_code` 和 `agent_version`，继承其模型。
- mapping 只允许非空的 `message`、`references` 来源，以及仅 custom 可用的 `model_alias` 来源。动态别名须整体绑定。引用模式也不能在 arguments 覆盖模型。
- 仅 `output_mode="structured"` 可设 `output_schema`。根必须是非空 object。各层只接受 `type`、`title`、`items`、`properties`、`required`、`additionalProperties`。禁止 description、maximum、minimum 等其他关键字。每个对象的 properties 非空，required 恰好列出全部属性且不重复，additionalProperties 必须为 false。
- type 只可选 string、integer、number、boolean、array、object。数组须用 items 声明元素结构。title 如填写须为非空字符串。下游从 `structured` 读取字段，不要把整段 text 当作分镜对象。

## 完整示例：一句话生成视频

假设新建空草稿的 revision 为 1，租户有语言、图片、视频别名 `chat`、`image-a`、`video-default`，视频支持单首帧。按实际目录和 inspect 结果替换。**只有用户明确授权付费生成后**，才能在两个生成节点设置 `config.waive_confirmation=true`。以下是一次完整的 workflow.apply 预览请求。

```json
{
  "code": "video_test",
  "revision": 1,
  "dry_run": true,
  "operations": [
    {"op":"add_node","alias":"start","type":"trigger.manual"},
    {"op":"set_input","node":"start","value":{
      "type":"object","properties":{"idea":{"type":"string","title":"一句话创意"}},"required":["idea"]
    }},
    {"op":"add_node","alias":"director","type":"agent","config":{
      "mode":"custom","arguments":{"model_alias":"chat"},
      "system_prompt":"把用户创意写成一个镜头的分镜脚本。image_prompt 描述首帧主体、构图与光线，video_prompt 描述从该画面开始的动作、运镜与结尾。",
      "output_mode":"structured",
      "output_schema":{
        "type":"object",
        "properties":{
          "image_prompt":{"type":"string","title":"首帧画面"},
          "video_prompt":{"type":"string","title":"镜头脚本"}
        },
        "required":["image_prompt","video_prompt"],"additionalProperties":false
      }
    }},
    {"op":"set_binding","node":"director","mode":"mapping","field":"message","source":{"root":"input","field":"idea"}},
    {"op":"add_node","alias":"draw","type":"image.generate","config":{
      "waive_confirmation":true,"arguments":{"model_alias":"image-a"}
    }},
    {"op":"set_binding","node":"draw","mode":"template","field":"prompt","source":{"node":"director","field":"/structured/image_prompt"}},
    {"op":"add_node","alias":"promo_video","type":"video.generate","config":{
      "waive_confirmation":true,"arguments":{"model_alias":"video-default"}
    }},
    {"op":"set_binding","node":"promo_video","field":"prompt","source":{"node":"director","field":"/structured/video_prompt"}},
    {"op":"set_binding","node":"promo_video","mode":"media","field":"0","source":{"node":"draw","field":"media"},"role":"first_frame"},
    {"op":"add_node","alias":"finish","type":"end"},
    {"op":"set_output","node":"finish","field":"clip","source":{"node":"promo_video","field":"media"}},
    {"op":"connect","path":["start","director","draw","promo_video","finish"]}
  ]
}
```

输入如 `{"idea":"晨光下，一杯咖啡冒出热气，镜头慢慢拉远"}`。检查 director 的两个结构化字段分别进入 draw 和 promo_video，draw 的 media 进入视频首帧，finish 的 clip 返回视频素材。

### 改造已有 video_test

若 inspect 确认已有 `start → promo_video`，保留两节点，跳过对应 add_node。按实际 ID 调整示例。

1. 先 `{"op":"disconnect","from":"start","to":"promo_video"}`，再复用示例中的输入、分镜、图片和绑定操作。要保留原输入，先合并 input_schema 再 set_input。
2. 核对原视频节点的模型、付费授权、比例和素材，按需 update_node。替换已有首帧用其当前下标，保留其他素材须符合模型模式。
3. 已有结束节点和连线时保留其输出，仅用 `{"op":"connect","path":["start","director","draw","promo_video"]}` 补新链。没有结束节点时按示例添加并连接。以上操作合成一批预览，避免中途留下断开的引用。

## operations 速查

每项必填 `op`，可选 `scope` 为从根开始的循环容器 ID 数组，根为 `[]`。新增节点的 alias 就是 ID，本批唯一，同作用域后续操作可直接引用。

| op | 必填 | 可选 | 使用条件 |
| --- | --- | --- | --- |
| add_node | alias type | name description config | config 按节点 Schema 填写 |
| duplicate_node | node alias | name | 复制配置，另行连线 |
| update_node | node | name description patch | 至少改一项 |
| remove_node | node | — | 先 disconnect 所有入边和出边，移除其他引用，循环先清空子图 |
| connect | — | from to handle path | 用 from 和 to，可带 handle，或只给 path 串联 2–64 个节点 |
| disconnect | from to | handle | 分支端口用字符串 true 或 false |
| insert_between | from to alias type | handle name description config | 在已有边中插入新节点 |
| set_input | node value | field | 手动触发器省略 field 设置输入结构，普通参数填裸名并清除同名 mapping |
| set_output | node field source | — | end 的输出映射或 iteration 的循环体输出 |
| set_binding | node field source | mode role | role 仅用于视频 media |
| remove_binding | node field | mode | 对应原绑定模式，mapping 不会清掉保留的字面值 |
| set_branch | node | source patch | 至少一项，source 改用布尔条件并清除原规则 |
| set_iteration | node | source patch | 至少一项，source 设置迭代输入 |
| set_trigger | node | type patch | 至少一项，切换触发器类型会清空原配置 |
| set_metadata | — | name description | 仅根作用域，至少一项 |
| auto_layout | — | mode | new 仅放置新增节点（默认），all 整理全图 |

`patch` 用相对 config 的 JSON Pointer，如 `{"set":{"/arguments/model_alias":"video-default"},"unset":["/arguments/ratio"]}`。父对象和待删除字段须存在，路径不可重复或相互包含。数组整体替换，编辑循环子图用 scope。

## 常见报错

先看从 0 开始的 `operations[i]`、节点和字段。预览与保存共用草稿预检。同一批次、修订、模型目录、租户默认设置和权限下，静态准入结论一致。模型结果、动态参数、费用和外部连接等仍须在执行期确认，见 `preflight.deferred`。

| 诊断或报错 | 修正方法 |
| --- | --- |
| invalid references index | media 的 field 用 "0" 等索引字符串，不能填 references、references/0 或 arguments.references/0/attachment_id。核对当前长度和删除后的下标。 |
| unknown argument | 查看目标节点参数 Schema，去掉 arguments. 前缀。生图和视频用 prompt，智能体用 message。 |
| agent mapping 拒绝 | 核对诊断里的 mode 和允许的字段，引用模式删除 model_alias 覆盖。 |
| output_schema 不支持关键字 | 按上面的白名单递归清理，逐层检查 required 和 additionalProperties。 |
| model_capability / model_parameters | 按模型别名、参数和原因查能力，删除不支持的参数、修正值或更换模型。未指定生成模型时核对租户默认设置。 |
| model_configuration | 核对模型别名、默认模型、智能体版本、工具、知识库及访问权限。 |
| policy 提到 waive_confirmation | 先取得明确付费授权，再在对应生成节点开启允许付费生成。 |
| policy 提到 workflow.execution_policy | 租户管理员在系统设置检查 allow_write / allow_destructive。公开、高风险或不支持的动作须重新选择。 |
| permission | 由租户管理员在账号和角色管理中核对操作者与工作流创建者权限，按诊断检查权限码。 |
